package cache

<<<<<<< HEAD
import (
	"encoding/json"
	"log"
	"os"
)

type PersistedBlockMeta struct {
	FileKey        string `json:"file_key"`              // block belong to which object
	BlockIndex     int64  `json:"block_index"`           // which cache block of object
	Size           int64  `json:"size"`                  // valid data size
	Dirty          bool   `json:"dirty"`                 // if flush to S3
	LastAccessUnix int64  `json:"last_access_unix_nano"` // recent access time
=======
type PersistedBlockMeta struct {
	FileKey        string `json:"file_key"`
	BlockIndex     int64  `json:"block_index"`
	Size           int64  `json:"size"`
	Dirty          bool   `json:"dirty"`
	LastAccessUnix int64  `json:"last_access_unix_nano"`
>>>>>>> cd11fa6 (Add sidecar in consistency branch)
}

func entryToPersistedMeta(e *Entry) PersistedBlockMeta {
	return PersistedBlockMeta{
		FileKey:        e.Key.FileKey,
		BlockIndex:     e.Key.BlockIndex,
		Size:           e.Size,
		Dirty:          e.Dirty,
		LastAccessUnix: e.LastAccessUnix,
	}
}

func writeSidecar(cacheDir string, e *Entry) error {
	meta := entryToPersistedMeta(e)

	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(blockMetaPath(cacheDir, e.Key), data, 0o644)
}

func readSidecar(path string) (*PersistedBlockMeta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var meta PersistedBlockMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, err
	}

	return &meta, nil
}

func persistedMetaToEntry(cacheDir string, meta *PersistedBlockMeta) *Entry {
	key := BlockKey{
		FileKey:    meta.FileKey,
		BlockIndex: meta.BlockIndex,
	}

	return &Entry{
		Key:            key,
		SSDPath:        blockFilePath(cacheDir, key),
		Size:           meta.Size,
		Dirty:          meta.Dirty,
		LastAccessUnix: meta.LastAccessUnix,
	}
}

func deleteSidecar(cacheDir string, key BlockKey) error {
	err := os.Remove(blockMetaPath(cacheDir, key))
	if os.IsNotExist(err) {
		return nil
	}
	return err
<<<<<<< HEAD
}

// writeSidecar
func (m *Manager) persistEntry(e *Entry) {
	if e == nil {
		return
	}

	e.mu.RLock()
	meta := PersistedBlockMeta{
		FileKey:        e.Key.FileKey,
		BlockIndex:     e.Key.BlockIndex,
		Size:           e.Size,
		Dirty:          e.Dirty,
		LastAccessUnix: e.LastAccessUnix,
	}
	e.mu.RUnlock()

	log.Printf("persist sidecar key=%v dirty=%v size=%d lastAccess=%d",
	e.Key, meta.Dirty, meta.Size, meta.LastAccessUnix)
	
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		log.Printf("failed to marshal sidecar for %v: %v", e.Key, err)
		return
	}

	if err := os.WriteFile(blockMetaPath(m.cacheDir, e.Key), data, 0o644); err != nil {
		log.Printf("failed to persist sidecar for %v: %v", e.Key, err)
	}
}
=======
}
>>>>>>> cd11fa6 (Add sidecar in consistency branch)
