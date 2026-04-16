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
    blockSize int64
    cacheDir  string
    client    ObjectStore

    mu                 sync.Mutex
    entries            map[BlockKey]*Entry
    fileBlocks         map[string]map[int64]*Entry
    fileSizes          map[string]int64
    lru                *list.List
    cacheBytes         int64
    maxCacheBytes      int64
    highWatermarkBytes int64
}

const (
    DefaultMaxCacheBytes int64 = 256 * 1024 * 1024
    DefaultHighWatermarkRatio float64 = 0.80
)

func NewManager(blockSize int64, cacheDir string, client ObjectStore, maxCacheBytes int64) (*Manager, error) {
    if err := ensureCacheDir(cacheDir); err != nil {
        return nil, err
    }
    if maxCacheBytes <= 0 {
        maxCacheBytes = DefaultMaxCacheBytes
    }
    highWatermarkBytes := int64(float64(maxCacheBytes) * DefaultHighWatermarkRatio)
    if highWatermarkBytes <= 0 {
        highWatermarkBytes = maxCacheBytes
    }
    return &Manager{
        blockSize:           blockSize,
        cacheDir:            cacheDir,
        client:              client,
        entries:             make(map[BlockKey]*Entry),
        fileBlocks:          make(map[string]map[int64]*Entry),
        fileSizes:           make(map[string]int64),
        lru:                 list.New(),
        maxCacheBytes:       maxCacheBytes,
        highWatermarkBytes:  highWatermarkBytes,
    }, nil
}

func (m *Manager) blockRange(blockIndex int64, fileSize int64) (start int64, end int64) {
    start = blockIndex * m.blockSize
    end = start + m.blockSize
    if end > fileSize {
        end = fileSize
    }
    return
}

func (m *Manager) getEntry(key BlockKey) (*Entry, bool) {
    m.mu.Lock()
    defer m.mu.Unlock()
    e, ok := m.entries[key]
    if ok {
        m.touchEntryLocked(e)
    }
    return e, ok
}

func (m *Manager) putEntry(e *Entry, fileSize int64) {
    m.mu.Lock()
    defer m.mu.Unlock()
    m.entries[e.Key] = e
    if _, ok := m.fileBlocks[e.Key.FileKey]; !ok {
        m.fileBlocks[e.Key.FileKey] = make(map[int64]*Entry)
    }
    m.fileBlocks[e.Key.FileKey][e.Key.BlockIndex] = e
    e.lruElem = m.lru.PushFront(e)
    m.cacheBytes += e.Size
    if fileSize > m.fileSizes[e.Key.FileKey] {
        m.fileSizes[e.Key.FileKey] = fileSize
    }
}

func (m *Manager) touchEntryLocked(e *Entry) {
    if e != nil && e.lruElem != nil {
        m.lru.MoveToFront(e.lruElem)
    }
}

func (m *Manager) updateEntrySize(e *Entry, newSize int64) {
    m.mu.Lock()
    defer m.mu.Unlock()
    oldSize := e.Size
    e.Size = newSize
    m.cacheBytes += newSize - oldSize
    m.touchEntryLocked(e)
}

func (m *Manager) rememberFileSize(fileKey string, fileSize int64) {
    m.mu.Lock()
    defer m.mu.Unlock()
    if fileSize > m.fileSizes[fileKey] {
        m.fileSizes[fileKey] = fileSize
    }
}

func (m *Manager) currentFileSize(fileKey string) int64 {
    m.mu.Lock()
    defer m.mu.Unlock()
    return m.fileSizes[fileKey]
}

func (m *Manager) Stats() (cacheBytes int64, maxCacheBytes int64, blocks int) {
    m.mu.Lock()
    defer m.mu.Unlock()
    return m.cacheBytes, m.maxCacheBytes, len(m.entries)
}

func (m *Manager) HighWatermarkBytes() int64 {
    m.mu.Lock()
    defer m.mu.Unlock()
    return m.highWatermarkBytes
}

func (m *Manager) GetBlock(ctx context.Context, fileKey string, blockIndex int64, fileSize int64) (*Entry, error) {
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
    e := &Entry{Key: key, SSDPath: path, Size: int64(len(data)), Dirty: false}
    m.putEntry(e, fileSize)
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
    m.rememberFileSize(fileKey, fileSize)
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
    if err := m.evictIfNeeded(ctx); err != nil {
        return total, err
    }
    if total == 0 {
        return 0, io.EOF
    }
    return total, nil
}

func (m *Manager) WriteAt(ctx context.Context, fileKey string, fileSize *int64, data []byte, off int64) (int, error) {
    total := 0
    remain := len(data)
    m.rememberFileSize(fileKey, *fileSize)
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
        newSize := prevSize
        if err == nil {
            entry.Dirty = true
            if candidate := blockOff + int64(n); candidate > newSize {
                newSize = candidate
            }
        }
        entry.mu.Unlock()
        if err != nil {
            return total, err
        }
        if newSize > prevSize {
            m.updateEntrySize(entry, newSize)
        }
        total += n
        off += int64(n)
        remain -= n
    }
    if off > *fileSize {
        *fileSize = off
    }
    m.rememberFileSize(fileKey, *fileSize)
    if err := m.evictIfNeeded(ctx); err != nil {
        return total, err
    }
    return total, nil
}

func (m *Manager) EvictFile(fileKey string) {
    m.mu.Lock()
    defer m.mu.Unlock()
    blocks, ok := m.fileBlocks[fileKey]
    if !ok {
        return
    }
    for _, entry := range blocks {
        m.removeEntryLocked(entry)
    }
    delete(m.fileSizes, fileKey)
}

func (m *Manager) removeEntryLocked(entry *Entry) {
    if entry == nil {
        return
    }
    if err := os.Remove(entry.SSDPath); err != nil && !os.IsNotExist(err) {
        log.Printf("failed to remove cache file %s: %v", entry.SSDPath, err)
    }
    delete(m.entries, entry.Key)
    if blocks, ok := m.fileBlocks[entry.Key.FileKey]; ok {
        delete(blocks, entry.Key.BlockIndex)
        if len(blocks) == 0 {
            delete(m.fileBlocks, entry.Key.FileKey)
        }
    }
    if entry.lruElem != nil {
        m.lru.Remove(entry.lruElem)
        entry.lruElem = nil
    }
    m.cacheBytes -= entry.Size
    if m.cacheBytes < 0 {
        m.cacheBytes = 0
    }
}

func (m *Manager) evictIfNeeded(ctx context.Context) error {
    for {
        m.mu.Lock()
        needEvict := m.cacheBytes > m.highWatermarkBytes
        m.mu.Unlock()
        if !needEvict {
            return nil
        }
        if err := m.evictOne(ctx); err != nil {
            return err
        }
    }
}

func (m *Manager) evictOne(ctx context.Context) error {
    var cleanCandidate *Entry
    var dirtyCandidate *Entry
    m.mu.Lock()
    for elem := m.lru.Back(); elem != nil; elem = elem.Prev() {
        entry := elem.Value.(*Entry)
        entry.mu.RLock()
        dirty := entry.Dirty
        entry.mu.RUnlock()
        if !dirty {
            cleanCandidate = entry
            break
        }
        if dirtyCandidate == nil {
            dirtyCandidate = entry
        }
    }
    m.mu.Unlock()
    if cleanCandidate != nil {
        m.mu.Lock()
        if _, ok := m.entries[cleanCandidate.Key]; ok {
            fmt.Printf("EVICT: %s block=%d dirty=false\n", cleanCandidate.Key.FileKey, cleanCandidate.Key.BlockIndex)
            m.removeEntryLocked(cleanCandidate)
        }
        m.mu.Unlock()
        return nil
    }
    if dirtyCandidate == nil {
        return nil
    }
    fileKey := dirtyCandidate.Key.FileKey
    fileSize := m.currentFileSize(fileKey)
    if err := m.FlushFile(ctx, fileKey, fileSize); err != nil {
        return err
    }
    m.mu.Lock()
    if _, ok := m.entries[dirtyCandidate.Key]; ok {
        fmt.Printf("EVICT: %s block=%d dirty=true\n", dirtyCandidate.Key.FileKey, dirtyCandidate.Key.BlockIndex)
        m.removeEntryLocked(dirtyCandidate)
    }
    m.mu.Unlock()
    return nil
}
