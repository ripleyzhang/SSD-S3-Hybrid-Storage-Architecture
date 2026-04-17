package cache

import (
	"context"
	"io"
	"time"
)

func (m *Manager) computedObjectSize(objectKey string, fallback int64) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	objectSize := fallback
	if objectSize < 0 {
		objectSize = 0
	}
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

func (m *Manager) FlushObject(ctx context.Context, objectKey string, objectSize int64) error {
	if !m.HasDirtyObject(objectKey) {
		return nil
	}

	objectSize = m.computedObjectSize(objectKey, objectSize)
	if objectSize == 0 {
		if err := m.client.PutObject(ctx, objectKey, []byte{}); err != nil {
			return err
		}
		m.mu.Lock()
		var toPersist []*Entry
		if blocks, ok := m.fileBlocks[objectKey]; ok {
			for _, entry := range blocks {
				entry.mu.Lock()
				entry.Dirty = false
				entry.LastAccessUnix = time.Now().UnixNano()
				entry.mu.Unlock()
				toPersist = append(toPersist, entry)
			}
		}
		m.mu.Unlock()
		for _, entry := range toPersist {
			m.persistEntry(entry)
		}
		return nil
	}

	full := make([]byte, objectSize)
	lastBlock := (objectSize - 1) / m.blockSize
	for blockIndex := int64(0); blockIndex <= lastBlock; blockIndex++ {
		entry, err := m.GetBlock(ctx, objectKey, blockIndex, objectSize)
		if err != nil {
			return err
		}
		start, end := m.blockRange(blockIndex, objectSize)
		tmp := make([]byte, end-start)
		entry.mu.RLock()
		n, err := readBlockRange(entry.SSDPath, tmp, 0)
		entry.mu.RUnlock()
		if err != nil && err != io.EOF {
			return err
		}
		copy(full[start:end], tmp[:n])
	}

	if err := m.client.PutObject(ctx, objectKey, full); err != nil {
		return err
	}

	m.mu.Lock()
	var toPersist []*Entry
	if blocks, ok := m.fileBlocks[objectKey]; ok {
		for _, entry := range blocks {
			entry.mu.Lock()
			entry.Dirty = false
			entry.LastAccessUnix = time.Now().UnixNano()
			entry.mu.Unlock()
			toPersist = append(toPersist, entry)
		}
	}
	m.mu.Unlock()

	for _, entry := range toPersist {
		m.persistEntry(entry)
	}
	return nil
}

func (m *Manager) FlushFile(ctx context.Context, objectKey string, objectSize int64) error {
	return m.FlushObject(ctx, objectKey, objectSize)
}
