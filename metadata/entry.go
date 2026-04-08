package metadata

import (
	"fmt"
	"sync"
	"time"
)

type Chunk struct {
	Index     int
	Version   uint64 // version number of this chunk
	ChunkID   string // Unique ID for snapshot / refcount / GC
	S3Key     string // the chunk's object key on S3
	Size      int64  // physical size of the chunk
	Timestamp int64
	RefCount  int // count of being referenced by live file + snapshots
}

// A single file or directory in the metadata tree.
type Entry struct {
	Inode          uint64
	FileName       string
	FullPath       string
	IsDir          bool
	Size           int64                // apparent size of each file
	Chunks         map[int]*Chunk       // split a single file into chuncks
	CurrentVersion uint64               // current version number of the file
	Snapshots      map[string]*Snapshot // All Snapshots the file has
	Entries        map[string]*Entry    // only set for directories
	Parent         *Entry
	Mu             sync.RWMutex
}

type Snapshot struct {
	ID            string
	FileVersion   uint64
	Size          int64
	Chunks        map[int]*Chunk
	CreatedAtUnix int64
}

type Chunk struct {
	Index     int
	S3Key     string
	Size      int64
	Timestamp int64
}

func newDirectory(inode uint64, name string, parent *Entry) *Entry {
	fullPath := name
	if parent != nil && parent.FullPath != "" {
		if parent.FullPath == "/" {
			fullPath = "/" + name
		} else {
			fullPath = parent.FullPath + "/" + name
		}
	}
	if name == "" {
		fullPath = "/"
	}

	return &Entry{
		Inode:    inode,
		FileName: name,
		FullPath: fullPath,
		IsDir:    true,
		Parent:   parent,
		Entries:  make(map[string]*Entry),
	}
}

func newFile(inode uint64, name string, parent *Entry) *Entry {
	fullPath := name
	if parent != nil {
		if parent.FullPath == "/" {
			fullPath = "/" + name
		} else {
			fullPath = parent.FullPath + "/" + name
		}
	}

	return &Entry{
		Inode:          inode,
		FileName:       name,
		IsDir:          false,
		FullPath:       fullPath,
		Size:           0,
		Chunks:         make(map[int]*Chunk),
		CurrentVersion: 1,
		Snapshots:      make(map[string]*Snapshot),
		Parent:         parent,
	}
}

// create snapshot
func (e *Entry) CreateSnapshot(snapshotID string) error {
	e.Mu.Lock()
	defer e.Mu.Unlock()

	if e.IsDir {
		return fmt.Errorf("cannot create snapshot for directory: %s", e.FullPath)
	}

	if _, exists := e.Snapshots[snapshotID]; exists {
		return fmt.Errorf("snapshot %q already exists for file %s", snapshotID, e.FullPath)
	}

	snapChunks := cloneChunkMap(e.Chunks)

	for _, chunk := range snapChunks {
		chunk.RefCount++
	}

	e.Snapshots[snapshotID] = &Snapshot{
		ID:            snapshotID,
		FileVersion:   e.CurrentVersion,
		Size:          e.Size,
		Chunks:        snapChunks,
		CreatedAtUnix: time.Now().Unix(),
	}
	return nil
}

// Lookup Snapshot
func (e *Entry) GetSnapshot(snapshotID string) (*Snapshot, error) {
	e.Mu.RLock()
	defer e.Mu.RUnlock()

	if e.IsDir {
		return nil, fmt.Errorf("directory does not have snapshots: %s", e.FullPath)
	}

	snap, ok := e.Snapshots[snapshotID]
	if !ok {
		return nil, fmt.Errorf("snapshot %q not found for file %s", snapshotID, e.FullPath)
	}
	return snap, nil
}

func (e *Entry) DeleteSnapshot(snapshotID string) error {
	e.Mu.Lock()
	defer e.Mu.Unlock()

	if e.IsDir {
		return fmt.Errorf("directory does not have snapshots: %s", e.FullPath)
	}

	snap, ok := e.Snapshots[snapshotID]
	if !ok {
		return fmt.Errorf("snapshot %q not found for file %s", snapshotID, e.FullPath)
	}

	for _, chunk := range snap.Chunks {
		chunk.RefCount--
	}

	delete(e.Snapshots, snapshotID)
	return nil
}

// create snapshot
func (e *Entry) CreateSnapshot(snapshotID string) error {
	e.Mu.Lock()
	defer e.Mu.Unlock()

	if e.IsDir {
		return fmt.Errorf("cannot create snapshot for directory: %s", e.FullPath)
	}

	if _, exists := e.Snapshots[snapshotID]; exists {
		return fmt.Errorf("snapshot %q already exists for file %s", snapshotID, e.FullPath)
	}

	snapChunks := cloneChunkMap(e.Chunks)

	for _, chunk := range snapChunks {
		chunk.RefCount++
	}

	e.Snapshots[snapshotID] = &Snapshot{
		ID:            snapshotID,
		FileVersion:   e.CurrentVersion,
		Size:          e.Size,
		Chunks:        snapChunks,
		CreatedAtUnix: time.Now().Unix(),
	}
	return nil
}

// Lookup Snapshot
func (e *Entry) GetSnapshot(snapshotID string) (*Snapshot, error) {
	e.Mu.RLock()
	defer e.Mu.RUnlock()

	if e.IsDir {
		return nil, fmt.Errorf("directory does not have snapshots: %s", e.FullPath)
	}

	snap, ok := e.Snapshots[snapshotID]
	if !ok {
		return nil, fmt.Errorf("snapshot %q not found for file %s", snapshotID, e.FullPath)
	}
	return snap, nil
}

func (e *Entry) DeleteSnapshot(snapshotID string) error {
	e.Mu.Lock()
	defer e.Mu.Unlock()

	if e.IsDir {
		return fmt.Errorf("directory does not have snapshots: %s", e.FullPath)
	}

	snap, ok := e.Snapshots[snapshotID]
	if !ok {
		return fmt.Errorf("snapshot %q not found for file %s", snapshotID, e.FullPath)
	}

	for _, chunk := range snap.Chunks {
		chunk.RefCount--
	}

	delete(e.Snapshots, snapshotID)
	return nil
}
