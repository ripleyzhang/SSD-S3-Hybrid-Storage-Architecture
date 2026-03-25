package metadata

// A single file or directory in the metadata tree.
type Entry struct {
	Inode    uint64
	FileName string
	IsDir    bool
	Size     int64
	Key      string
	Entries  map[string]*Entry // only set for directories
	Parent   *Entry
}

// Creates a new directory entry with the given inode and name.
func newDirectory(inode uint64, name string, parent *Entry) *Entry {
	return &Entry{
		Inode:    inode,
		FileName: name,
		IsDir:    true,
		Entries:  make(map[string]*Entry),
		Parent:   parent,
	}
}

// Creates a new file entry with the given inode, name, and S3 key.
func newFile(inode uint64, name, s3Key string, size int64, parent *Entry) *Entry {
	return &Entry{
		Inode:    inode,
		FileName: name,
		IsDir:    false,
		Size:     size,
		Key:      s3Key,
		Parent:   parent,
	}
}
