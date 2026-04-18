package cache

import (
	"container/list"
	"container/list"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"sync"
	"time"
)

type ObjectStore interface {
	ReadInRange(ctx context.Context, key string, start, end int64) ([]byte, error)
	PutObject(ctx context.Context, key string, data []byte) error
}

type flushRequest struct {
	ctx        context.Context
	objectKey  string
	objectSize int64
}

type Manager struct {
	blockSize int64
	cacheDir  string
	client    ObjectStore
	blockSize int64
	cacheDir  string
	client    ObjectStore

	mu            sync.Mutex
	entries       map[BlockKey]*Entry
	fileBlocks    map[string]map[int64]*Entry
	lru           *list.List
	capacityBytes int64
	lowWatermark  int64
	currentSize   int64
	pendingFlush  map[string]int64
	flushCh       chan flushRequest
	stopCh        chan struct{}
	workerWg      sync.WaitGroup
	flushWg       sync.WaitGroup
}

func NewManager(blockSize int64, cacheDir string, client ObjectStore, capacity int64) (*Manager, error) {
	if err := ensureCacheDir(cacheDir); err != nil {
		return nil, err
	}
	if blockSize <= 0 {
		blockSize = DefaultBlockSize
	}
	if capacity <= 0 {
		capacity = 256 * 1024 * 1024
	}

	m := &Manager{
		blockSize:     blockSize,
		cacheDir:      cacheDir,
		client:        client,
		entries:       make(map[BlockKey]*Entry),
		fileBlocks:    make(map[string]map[int64]*Entry),
		lru:           list.New(),
		capacityBytes: capacity,
		lowWatermark:  capacity * 8 / 10,
		pendingFlush:  make(map[string]int64),
		flushCh:       make(chan flushRequest, 128),
		stopCh:        make(chan struct{}),
	}
	m.workerWg.Add(1)
	go m.flushWorker()
	return m, nil
}

func (m *Manager) Close() {
	close(m.stopCh)
	m.workerWg.Wait()
}

func (m *Manager) WaitForBackgroundWork() {
	m.flushWg.Wait()
}

func (m *Manager) CacheUsageBytes() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.currentSize
}

func (m *Manager) blockRange(blockIndex int64, fileSize int64) (start int64, end int64) {
	start = blockIndex * m.blockSize
	end = start + m.blockSize
	if end > fileSize {
		end = fileSize
	}
	return
}

func (m *Manager) touchEntryLocked(e *Entry) {
	if e == nil {
		return
	}
	if e.lruElem != nil {
		m.lru.MoveToFront(e.lruElem)
	} else {
		e.lruElem = m.lru.PushFront(e)
	}

	e.mu.Lock()
	e.LastAccessUnix = time.Now().UnixNano()
	e.mu.Unlock()
}

func (m *Manager) getEntry(key BlockKey) (*Entry, bool) {
	m.mu.Lock()
	// defer m.mu.Unlock()
	e, ok := m.entries[key]
	if ok {
		m.touchEntryLocked(e)
	}
	m.mu.Unlock()
	if ok {
		m.persistEntry(e)
	}
	return e, ok
}

func (m *Manager) putEntry(e *Entry) {
	m.mu.Lock()
	// defer m.mu.Unlock()
	m.entries[e.Key] = e
	if _, ok := m.fileBlocks[e.Key.FileKey]; !ok {
		m.fileBlocks[e.Key.FileKey] = make(map[int64]*Entry)
	}
	m.fileBlocks[e.Key.FileKey][e.Key.BlockIndex] = e
	m.touchEntryLocked(e)
	m.currentSize += e.Size
	m.mu.Unlock()

	m.persistEntry(e)
}

func (m *Manager) noteEntryResize(e *Entry, newSize int64) {
	m.mu.Lock()
	if newSize <= e.Size {
		m.mu.Unlock()
		return
	}
	m.currentSize += newSize - e.Size
	e.mu.Lock()
	e.Size = newSize
	e.mu.Unlock()
	m.touchEntryLocked(e)
	m.mu.Unlock()

	m.persistEntry(e)
}

func (m *Manager) removeEntryLocked(e *Entry) {
	if e == nil {
		return
	}

	if err := deleteSidecar(m.cacheDir, e.Key); err != nil {
		log.Printf("failed to remove sidecar for %v: %v", e.Key, err)
	}

	if e.lruElem != nil {
		m.lru.Remove(e.lruElem)
		e.lruElem = nil
	}
	delete(m.entries, e.Key)
	if blocks, ok := m.fileBlocks[e.Key.FileKey]; ok {
		delete(blocks, e.Key.BlockIndex)
		if len(blocks) == 0 {
			delete(m.fileBlocks, e.Key.FileKey)
		}
	}
	m.currentSize -= e.Size
	if m.currentSize < 0 {
		m.currentSize = 0
	}
}

func (m *Manager) pickVictimLocked(cleanOnly bool, protectedKey *BlockKey) *Entry {
	for elem := m.lru.Back(); elem != nil; elem = elem.Prev() {
		entry, _ := elem.Value.(*Entry)
		if entry == nil {
			continue
		}
		if protectedKey != nil && entry.Key == *protectedKey {
			continue
		}
		entry.mu.RLock()
		dirty := entry.Dirty
		entry.mu.RUnlock()
		if cleanOnly && dirty {
			continue
		}
		return entry
	}
	return nil
}

func (m *Manager) objectSizeLocked(objectKey string) int64 {
	var objectSize int64
	if blocks, ok := m.fileBlocks[objectKey]; ok {
		for idx, entry := range blocks {
			end := idx*m.blockSize + entry.Size
			if end > objectSize {
				objectSize = end
			}
		}
	}
	return objectSize
}

func (m *Manager) ensureCapacity(ctx context.Context, protectedKey *BlockKey) error {
	for {
		m.mu.Lock()
		if m.currentSize <= m.capacityBytes {
			m.mu.Unlock()
			return nil
		}

		victim := m.pickVictimLocked(true, protectedKey)
		if victim != nil {
			path := victim.SSDPath
			m.removeEntryLocked(victim)
			m.mu.Unlock()
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				log.Printf("failed to remove cache file %s: %v", path, err)
			}
			continue
		}

		victim = m.pickVictimLocked(false, protectedKey)
		if victim == nil {
			m.mu.Unlock()
			return nil
		}
		objectKey := victim.Key.FileKey
		objectSize := m.objectSizeLocked(objectKey)
		m.mu.Unlock()

		if err := m.FlushObject(ctx, objectKey, objectSize); err != nil {
			return err
		}

		m.mu.Lock()
		refreshed, ok := m.entries[victim.Key]
		if !ok {
			m.mu.Unlock()
			continue
		}
		path := refreshed.SSDPath
		m.removeEntryLocked(refreshed)
		m.mu.Unlock()
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			log.Printf("failed to remove cache file %s: %v", path, err)
		}

		m.mu.Lock()
		if m.currentSize <= m.lowWatermark {
			m.mu.Unlock()
			return nil
		}
		m.mu.Unlock()
	}
}

func (m *Manager) flushWorker() {
	defer m.workerWg.Done()
	for {
		select {
		case req := <-m.flushCh:
			_ = m.FlushObject(req.ctx, req.objectKey, req.objectSize)
			m.mu.Lock()
			delete(m.pendingFlush, req.objectKey)
			m.mu.Unlock()
			m.flushWg.Done()
		case <-m.stopCh:
			return
		}
	}
}

func (m *Manager) GetBlock(ctx context.Context, fileKey string, blockIndex int64, fileSize int64) (*Entry, error) {
	key := BlockKey{FileKey: fileKey, BlockIndex: blockIndex}
	key := BlockKey{FileKey: fileKey, BlockIndex: blockIndex}
	if e, ok := m.getEntry(key); ok {
		fmt.Printf("CACHE HIT: %s block=%d\n", fileKey, blockIndex)
		return e, nil
	}
	fmt.Printf("CACHE MISS: %s block=%d\n", fileKey, blockIndex)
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
	Key:            key,
	SSDPath:        path,
	Size:           int64(len(data)),
	Dirty:          false,
	LastAccessUnix: time.Now().UnixNano(),
	}
	m.putEntry(e)
	if err := m.ensureCapacity(ctx, &e.Key); err != nil {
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

// dirty then modify sidecar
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
		entry.mu.Lock()
		prevSize := entry.Size
		n, err := writeBlockRange(entry.SSDPath, data[total:total+canWrite], blockOff)
		newBlockSize := prevSize
		if err == nil {
			entry.Dirty = true
			entry.LastAccessUnix = time.Now().UnixNano()
			if candidate := blockOff + int64(n); candidate > newBlockSize {
				newBlockSize = candidate
			}
		}
		entry.mu.Unlock()

		if err == nil {
			m.persistEntry(entry)
		}
		if err != nil {
			return total, err
		}

		if newBlockSize > prevSize {
			m.noteEntryResize(entry, newBlockSize)
		}

		total += n
		off += int64(n)
		remain -= n
	}

	if off > *fileSize {
		*fileSize = off
	}

	if err := m.ensureCapacity(ctx, nil); err != nil {
    	return total, err
	}

	return total, nil
}

func (m *Manager) HasDirtyObject(objectKey string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	blocks, ok := m.fileBlocks[objectKey]
	if !ok {
		return false
	}
	for _, entry := range blocks {
		entry.mu.RLock()
		dirty := entry.Dirty
		entry.mu.RUnlock()
		if dirty {
			return true
		}
	}
	return false
}

func (m *Manager) DirtyBlockCount(objectKey string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	if blocks, ok := m.fileBlocks[objectKey]; ok {
		for _, entry := range blocks {
			entry.mu.RLock()
			if entry.Dirty {
				count++
			}
			entry.mu.RUnlock()
		}
	}
	return count
}

func (m *Manager) ScheduleFlushObject(ctx context.Context, objectKey string, objectSize int64) error {
	if !m.HasDirtyObject(objectKey) {
		return nil
	}
	m.mu.Lock()
	if size, ok := m.pendingFlush[objectKey]; ok {
		if objectSize > size {
			m.pendingFlush[objectKey] = objectSize
		}
		m.mu.Unlock()
		return nil
	}
	m.pendingFlush[objectKey] = objectSize
	m.flushWg.Add(1)
	m.mu.Unlock()
	select {
	case m.flushCh <- flushRequest{ctx: ctx, objectKey: objectKey, objectSize: objectSize}:
		return nil
	case <-ctx.Done():
		m.mu.Lock()
		delete(m.pendingFlush, objectKey)
		m.mu.Unlock()
		m.flushWg.Done()
		return ctx.Err()
	}
}

func (m *Manager) EvictObject(objectKey string) {
	m.mu.Lock()
	paths := make([]string, 0)
	if blocks, ok := m.fileBlocks[objectKey]; ok {
		for _, entry := range blocks {
			paths = append(paths, entry.SSDPath)
			m.removeEntryLocked(entry)
		}
	}
	m.mu.Unlock()
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			log.Printf("failed to remove cache file %s: %v", path, err)
		}
	}
}

func (m *Manager) EvictFile(objectKey string) {
	m.EvictObject(objectKey)
}
