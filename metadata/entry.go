package metadata

import (
	"sync"
)

type Chunk struct {
	Index     int
	S3Key     string // the chunk's object key on S3
	Size      int64  // physical size of the chunk
	Timestamp int64
}

// A single file or directory in the metadata tree.
type Entry struct {
	Inode    uint64
	FileName string
	FullPath string
	IsDir    bool
	Size     int64             // apparent size of each file
	Chunks   map[int]*Chunk    // split a single file into chuncks
	Entries  map[string]*Entry // only set for directories
	Parent   *Entry
	Mu       sync.RWMutex
}

// creates a new chunk of file
// unused
// func newChunk(index int, s3Key string, size int64) *Chunk {
// 	return &Chunk{
// 		Index: index,
// 		S3Key: s3Key,
// 		Size:  size,
// 	}
// }

// Creates a new directory entry with the given inode and name.
func newDirectory(inode uint64, name string, parent *Entry) *Entry {
	var fullPath string
	if parent == nil {
		fullPath = "/" + name
	} else if parent.FullPath == "/" {
		fullPath = "/" + name
	} else {
		fullPath = parent.FullPath + "/" + name
	}
	return &Entry{
		Inode:    inode,
		FileName: name,
		FullPath: fullPath,
		IsDir:    true,
		Entries:  make(map[string]*Entry),
		Parent:   parent,
	}
}

// Creates a new file entry with the given inode, name, and S3 key.
func newFile(inode uint64, name string, parent *Entry) *Entry {
	var fullPath string
	if parent == nil {
		fullPath = "/" + name
	} else if parent.FullPath == "/" {
		fullPath = "/" + name
	} else {
		fullPath = parent.FullPath + "/" + name
	}
	return &Entry{
		Inode:    inode,
		FileName: name,
		IsDir:    false,
		FullPath: fullPath,
		Size:     0,
		Chunks:   make(map[int]*Chunk),
		Parent:   parent,
	}
}
