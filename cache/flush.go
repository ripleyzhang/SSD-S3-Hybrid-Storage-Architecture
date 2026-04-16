package cache

import (
    "context"
    "sort"
)

func (m *Manager) FlushFile(ctx context.Context, fileKey string, fileSize int64) error {
    if fileSize == 0 {
        if err := m.client.PutObject(ctx, fileKey, []byte{}); err != nil {
            return err
        }
        m.rememberFileSize(fileKey, 0)
        return nil
    }
    full := make([]byte, fileSize)
    lastBlock := (fileSize - 1) / m.blockSize
    for blockIndex := int64(0); blockIndex <= lastBlock; blockIndex++ {
        entry, err := m.GetBlock(ctx, fileKey, blockIndex, fileSize)
        if err != nil {
            return err
        }
        start, end := m.blockRange(blockIndex, fileSize)
        blockLen := end - start
        tmp := make([]byte, blockLen)
        entry.mu.RLock()
        n, err := readBlockRange(entry.SSDPath, tmp, 0)
        entry.mu.RUnlock()
        if err != nil && err.Error() != "EOF" {
            return err
        }
        copy(full[start:end], tmp[:n])
    }
    if err := m.client.PutObject(ctx, fileKey, full); err != nil {
        return err
    }
    m.rememberFileSize(fileKey, fileSize)
    m.mu.Lock()
    defer m.mu.Unlock()
    if blocks, ok := m.fileBlocks[fileKey]; ok {
        indices := make([]int64, 0, len(blocks))
        for idx := range blocks {
            indices = append(indices, idx)
        }
        sort.Slice(indices, func(i, j int) bool { return indices[i] < indices[j] })
        for _, idx := range indices {
            blocks[idx].mu.Lock()
            blocks[idx].Dirty = false
            blocks[idx].mu.Unlock()
        }
    }
    return nil
}
