package metadata

import "sync"

type Entry struct {
	Inode    uint64
	FileName string
	FullPath string
	IsDir    bool
	Parent   *Entry

	Entries map[string]*Entry // for directories
	Chunks  map[int]*Chunk    // for files
	Size    int64

	Mu sync.RWMutex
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
		Inode:    inode,
		FileName: name,
		FullPath: fullPath,
		IsDir:    false,
		Parent:   parent,
		Chunks:   make(map[int]*Chunk),
	}
}
