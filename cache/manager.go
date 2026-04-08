package cache

import (
	"container/list"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"sync"
)

type ObjectStore interface {
	ReadInRange(ctx context.Context, key string, start, end int64) ([]byte, error)
	PutObject(ctx context.Context, key string, data []byte) error
}
type Manager struct {
	blockSize int64  // 4096
	cacheDir  string // SSD cache dir
	// client    *storage.S3Client // real S3 client
	client ObjectStore // for test

	// LRU eviction (SSD cache capacity).
	// If maxBytes <= 0, eviction is disabled.
	maxBytes int64
	curBytes int64
	lruList  *list.List                  // front=MRU, back=LRU
	lruIndex map[BlockKey]*list.Element  // key -> *list.Element (Value is BlockKey)
	fileSize map[string]int64            // best-effort size for each fileKey (S3 object key)

	mu         sync.Mutex
	entries    map[BlockKey]*Entry // RAM note which blocks has been cached
	fileBlocks map[string]map[int64]*Entry
}

// client *storage.S3Client // real S3 client
func NewManager(blockSize int64, cacheDir string, client ObjectStore, maxBytes int64) (*Manager, error) {
	if err := ensureCacheDir(cacheDir); err != nil {
		return nil, err
	}

	return &Manager{
		blockSize:  blockSize,
		cacheDir:   cacheDir,
		client:     client,
		maxBytes:   maxBytes,
		lruList:    list.New(),
		lruIndex:   make(map[BlockKey]*list.Element),
		fileSize:   make(map[string]int64),
		entries:    make(map[BlockKey]*Entry),
		fileBlocks: make(map[string]map[int64]*Entry),
	}, nil
}

// calculate block S3 range
func (m *Manager) blockRange(blockIndex int64, fileSize int64) (start int64, end int64) {
	start = blockIndex * m.blockSize
	end = start + m.blockSize
	if end > fileSize {
		end = fileSize
	}
	return
}

// seek in RAM map to see if the block exists
func (m *Manager) getEntry(key BlockKey) (*Entry, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.entries[key]
	return e, ok
}

func (m *Manager) touchLRU(key BlockKey) {
	if el, ok := m.lruIndex[key]; ok {
		m.lruList.MoveToFront(el)
		return
	}
	m.lruIndex[key] = m.lruList.PushFront(key)
}

// insert new entry
func (m *Manager) putEntry(e *Entry) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.entries[e.Key] = e
	if _, ok := m.fileBlocks[e.Key.FileKey]; !ok {
		m.fileBlocks[e.Key.FileKey] = make(map[int64]*Entry)
	}
	m.fileBlocks[e.Key.FileKey][e.Key.BlockIndex] = e

	// LRU bookkeeping: a newly inserted entry is most recently used.
	m.touchLRU(e.Key)
	m.curBytes += e.Size
}

func (m *Manager) removeEntryLocked(key BlockKey) {
	e, ok := m.entries[key]
	if !ok {
		return
	}

	// Remove from SSD (best effort)
	if err := os.Remove(e.SSDPath); err != nil {
		log.Printf("failed to remove cache file %s: %v", e.SSDPath, err)
	}

	// Remove from RAM indices
	delete(m.entries, key)
	if blocks, ok := m.fileBlocks[key.FileKey]; ok {
		delete(blocks, key.BlockIndex)
		if len(blocks) == 0 {
			delete(m.fileBlocks, key.FileKey)
		}
	}

	// Remove from LRU structures
	if el, ok := m.lruIndex[key]; ok {
		m.lruList.Remove(el)
		delete(m.lruIndex, key)
	}

	// Update size accounting (best effort)
	m.curBytes -= e.Size
	if m.curBytes < 0 {
		m.curBytes = 0
	}
}

func (m *Manager) fileSizeUnlocked(fileKey string) int64 {
	if sz, ok := m.fileSize[fileKey]; ok && sz >= 0 {
		return sz
	}
	return 0
}

func (m *Manager) updateFileSize(fileKey string, size int64) {
	if size < 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if prev, ok := m.fileSize[fileKey]; !ok || size > prev {
		m.fileSize[fileKey] = size
	}
}

func (m *Manager) evictIfNeeded(ctx context.Context) error {
	if m.maxBytes <= 0 {
		return nil
	}

	flushed := make(map[string]bool)

	for {
		m.mu.Lock()
		over := m.curBytes - m.maxBytes
		if over <= 0 {
			m.mu.Unlock()
			return nil
		}

		el := m.lruList.Back()
		if el == nil {
			// Nothing to evict (shouldn't happen), stop.
			m.mu.Unlock()
			return nil
		}
		key := el.Value.(BlockKey)
		entry := m.entries[key]
		fileKey := key.FileKey
		fileSize := m.fileSizeUnlocked(fileKey)
		m.mu.Unlock()

		isDirty := entry != nil && entry.Dirty
		fmt.Printf("CACHE EVICT: %s block=%d dirty=%v (cur=%d max=%d)\n", fileKey, key.BlockIndex, isDirty, m.curBytes, m.maxBytes)

		// If dirty, write-back before eviction (at fileKey granularity).
		if isDirty && !flushed[fileKey] {
			// fileSize can be 0 if unknown; FlushFile handles 0 by PutObject empty.
			// Best-effort: if fileSize is unknown, approximate from this block.
			if fileSize == 0 {
				approx := key.BlockIndex*m.blockSize + entry.Size
				if approx > 0 {
					fileSize = approx
				}
			}
			fmt.Printf("CACHE EVICT FLUSH: %s size=%d\n", fileKey, fileSize)
			if err := m.FlushFile(ctx, fileKey, fileSize); err != nil {
				return err
			}
			flushed[fileKey] = true
		}

		// Remove one LRU block.
		m.mu.Lock()
		m.removeEntryLocked(key)
		m.mu.Unlock()
	}
}

func (m *Manager) GetBlock(ctx context.Context, fileKey string, blockIndex int64, fileSize int64) (*Entry, error) {
	m.updateFileSize(fileKey, fileSize)

	key := BlockKey{
		FileKey:    fileKey,
		BlockIndex: blockIndex,
	}

	// 1) hit
	if e, ok := m.getEntry(key); ok {
		fmt.Printf("CACHE HIT: %s block=%d\n", fileKey, blockIndex)
		m.mu.Lock()
		m.touchLRU(key)
		m.mu.Unlock()
		return e, nil
	}

	fmt.Printf("CACHE MISS: %s block=%d\n", fileKey, blockIndex)
	// 2) miss -> load from S3
	start, end := m.blockRange(blockIndex, fileSize)
	var data []byte
	var err error

	if start >= fileSize {
		data = []byte{}
	} else {
		data, err = m.client.ReadInRange(ctx, fileKey, start, end)
		if err != nil {
			return nil, err
		}
	}

	path := blockFilePath(m.cacheDir, key)
	if err := writeWholeBlock(path, data); err != nil {
		return nil, err
	}

	e := &Entry{
		Key:     key,
		SSDPath: path,
		Size:    int64(len(data)),
		Dirty:   false,
	}

	m.putEntry(e)
	if err := m.evictIfNeeded(ctx); err != nil {
		return nil, err
	}
	return e, nil
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func (m *Manager) ReadAt(ctx context.Context, fileKey string, fileSize int64, buf []byte, off int64) (int, error) {
	if off >= fileSize {
		return 0, io.EOF
	}

	total := 0
	remain := int64(len(buf))

	for remain > 0 && off < fileSize {
		blockIndex := off / m.blockSize
		blockOff := off % m.blockSize

		entry, err := m.GetBlock(ctx, fileKey, blockIndex, fileSize)
		if err != nil {
			return total, err
		}

		start, end := m.blockRange(blockIndex, fileSize)
		blockLen := end - start
		canRead := minInt64(blockLen-blockOff, remain)

		tmp := make([]byte, canRead)

		entry.mu.RLock()
		n, err := readBlockRange(entry.SSDPath, tmp, blockOff)
		entry.mu.RUnlock()

		if err != nil && err != io.EOF {
			return total, err
		}

		copy(buf[total:], tmp[:n])

		total += n
		off += int64(n)
		remain -= int64(n)

		if n == 0 {
			break
		}
	}

	if total == 0 {
		return 0, io.EOF
	}
	return total, nil
}

func (m *Manager) WriteAt(ctx context.Context, fileKey string, fileSize *int64, data []byte, off int64) (int, error) {
	total := 0
	remain := len(data)

	for remain > 0 {
		blockIndex := off / m.blockSize
		blockOff := off % m.blockSize

		entry, err := m.GetBlock(ctx, fileKey, blockIndex, *fileSize)
		if err != nil {
			return total, err
		}

		canWrite := int(minInt64(m.blockSize-blockOff, int64(remain)))

		var delta int64
		entry.mu.Lock()
		n, err := writeBlockRange(entry.SSDPath, data[total:total+canWrite], blockOff)
		if err == nil {
			entry.Dirty = true
			newBlockSize := blockOff + int64(n)
			if newBlockSize > entry.Size {
				delta = newBlockSize - entry.Size
				entry.Size = newBlockSize
			}
		}
		entry.mu.Unlock()
		if delta > 0 {
			m.mu.Lock()
			m.curBytes += delta
			m.mu.Unlock()
			if err := m.evictIfNeeded(ctx); err != nil {
				return total, err
			}
		}

		if err != nil {
			return total, err
		}

		total += n
		off += int64(n)
		remain -= n
	}

	if off > *fileSize {
		*fileSize = off
	}
	m.updateFileSize(fileKey, *fileSize)
	return total, nil
}

// EvictFile removes all cached blocks for the given fileKey from memory and SSD.
func (m *Manager) EvictFile(fileKey string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	blocks, ok := m.fileBlocks[fileKey]
	if !ok {
		return
	}
	// Can't delete from a map while ranging over it; collect keys first.
	keys := make([]BlockKey, 0, len(blocks))
	for _, entry := range blocks {
		keys = append(keys, entry.Key)
	}
	for _, key := range keys {
		m.removeEntryLocked(key)
	}
}
