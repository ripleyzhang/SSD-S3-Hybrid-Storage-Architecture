package metadata

// A single file or directory in the metadata tree.
type File struct {
	Inode    uint64
	FileName string
	IsDir    bool
	Size     int64
	Key      string
	Files    map[string]*File // only set for directories
	Parent   *File
}

// Creates a new directory entry with the given inode and name.
func newDirectory(inode uint64, name string, parent *File) *File {
	return &File{
		Inode:    inode,
		FileName: name,
		IsDir:    true,
		Files:    make(map[string]*File),
		Parent:   parent,
	}
}

// Creates a new file entry with the given inode, name, and S3 key.
func newFile(inode uint64, name, s3Key string, size int64, parent *File) *File {
	return &File{
		Inode:    inode,
		FileName: name,
		IsDir:    false,
		Size:     size,
		Key:      s3Key,
		Parent:   parent,
	}
}
