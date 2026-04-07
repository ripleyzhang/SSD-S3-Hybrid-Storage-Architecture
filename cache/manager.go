package cache

import (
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

	mu         sync.Mutex
	entries    map[BlockKey]*Entry // RAM note which blocks has been cached
	fileBlocks map[string]map[int64]*Entry
}

// client *storage.S3Client // real S3 client
func NewManager(blockSize int64, cacheDir string, client ObjectStore) (*Manager, error) {
	if err := ensureCacheDir(cacheDir); err != nil {
		return nil, err
	}

	return &Manager{
		blockSize:  blockSize,
		cacheDir:   cacheDir,
		client:     client,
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

// insert new entry
func (m *Manager) putEntry(e *Entry) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.entries[e.Key] = e
	if _, ok := m.fileBlocks[e.Key.FileKey]; !ok {
		m.fileBlocks[e.Key.FileKey] = make(map[int64]*Entry)
	}
	m.fileBlocks[e.Key.FileKey][e.Key.BlockIndex] = e
}

func (m *Manager) GetBlock(ctx context.Context, fileKey string, blockIndex int64, fileSize int64) (*Entry, error) {
	key := BlockKey{
		FileKey:    fileKey,
		BlockIndex: blockIndex,
	}

	// 1) hit
	if e, ok := m.getEntry(key); ok {
		fmt.Printf("CACHE HIT: %s block=%d\n", fileKey, blockIndex)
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

		entry.mu.Lock()
		n, err := writeBlockRange(entry.SSDPath, data[total:total+canWrite], blockOff)
		if err == nil {
			entry.Dirty = true
			newBlockSize := blockOff + int64(n)
			if newBlockSize > entry.Size {
				entry.Size = newBlockSize
			}
		}
		entry.mu.Unlock()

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
	for _, entry := range blocks {
		if err := os.Remove(entry.SSDPath); err != nil {
			log.Printf("failed to remove cache file %s: %v", entry.SSDPath, err)
		}
		delete(m.entries, entry.Key)
	}
	delete(m.fileBlocks, fileKey)
}
