package metadata

import (
	"fmt"
	"time"
)

func cloneChunkMap(src map[int]*Chunk) map[int]*Chunk {
	dst := make(map[int]*Chunk, len(src))
	for idx, chunk := range src {
		dst[idx] = chunk
	}
	return dst
}

func (e *Entry) PrepareWritableChunk(chunkIndex int) *Chunk {
	e.Mu.Lock()
	defer e.Mu.Unlock()

	oldChunk, exists := e.Chunks[chunkIndex]
	if !exists {
		return nil
	}

	if oldChunk.RefCount == 1 {
		return oldChunk
	}

	// COW
	newChunk := &Chunk{
		Index:     oldChunk.Index,
		Version:   oldChunk.Version + 1,
		ChunkID:   fmt.Sprintf("%s:%d:v%d", e.FullPath, oldChunk.Index, oldChunk.Version+1),
		S3Key:     oldChunk.S3Key,
		Size:      oldChunk.Size,
		Timestamp: time.Now().Unix(),
		RefCount:  1,
	}

	oldChunk.RefCount--

	e.Chunks[chunkIndex] = newChunk
	e.CurrentVersion++

	return newChunk
}

func (e *Entry) CreateOrGetWritableChunk(chunkIndex int) *Chunk {
	e.Mu.Lock()
	defer e.Mu.Unlock()

	if existing, ok := e.Chunks[chunkIndex]; ok {
		if existing.RefCount == 1 {
			return existing
		}

		newChunk := &Chunk{
			Index:     existing.Index,
			Version:   existing.Version + 1,
			ChunkID:   fmt.Sprintf("%s:%d:v%d", e.FullPath, existing.Index, existing.Version+1),
			S3Key:     existing.S3Key,
			Size:      existing.Size,
			Timestamp: time.Now().Unix(),
			RefCount:  1,
		}

		existing.RefCount--
		e.Chunks[chunkIndex] = newChunk
		e.CurrentVersion++
		return newChunk
	}

	newChunk := &Chunk{
		Index:     chunkIndex,
		Version:   1,
		ChunkID:   fmt.Sprintf("%s:%d:v1", e.FullPath, chunkIndex),
		S3Key:     "",
		Size:      0,
		Timestamp: time.Now().Unix(),
		RefCount:  1,
	}

	e.Chunks[chunkIndex] = newChunk
	e.CurrentVersion++
	return newChunk
}

func (tree *MetaTree) CreateSnapshot(path string, snapshotID string) error {
	entry, err := tree.GetFile(path)
	if err != nil {
		return err
	}
	return entry.CreateSnapshot(snapshotID)
}

func (tree *MetaTree) GetSnapshot(path string, snapshotID string) (*Snapshot, error) {
	entry, err := tree.GetFile(path)
	if err != nil {
		return nil, err
	}
	return entry.GetSnapshot(snapshotID)
}

func (tree *MetaTree) DeleteSnapshot(path string, snapshotID string) error {
	entry, err := tree.GetFile(path)
	if err != nil {
		return err
	}
	return entry.DeleteSnapshot(snapshotID)
}
