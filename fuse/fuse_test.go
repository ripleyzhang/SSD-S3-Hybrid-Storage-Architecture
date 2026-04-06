package fuse

import (
	"context"
	"syscall"
	"testing"

	gofuse "github.com/hanwen/go-fuse/v2/fuse"

	"gitlab.oit.duke.edu/cy240/ece566-project/metadata"
)

// make a dir node
func makeDir(inode uint64, name string, parent *metadata.Entry) *metadata.Entry {
	return &metadata.Entry{
		Inode:    inode,
		FileName: name,
		IsDir:    true,
		Entries:  make(map[string]*metadata.Entry),
		Parent:   parent,
	}
}

// make a file node
func makeFile(inode uint64, name, key string, size int64, parent *metadata.Entry) *metadata.Entry {
	e := &metadata.Entry{
		Inode:    inode,
		FileName: name,
		IsDir:    false,
		Size:     size,
		Parent:   parent,
		Chunks:   make(map[int]*metadata.Chunk),
	}
	if key != "" {
		e.Chunks[0] = &metadata.Chunk{
			Index:     0,
			S3Key:     key,
			Size:      size,
			Timestamp: 0,
		}
	}
	return e
}

func collectDirEntries(t *testing.T, ds interface {
	HasNext() bool
	Next() (gofuse.DirEntry, syscall.Errno)
	Close()
}) map[string]gofuse.DirEntry {
	t.Helper()

	result := make(map[string]gofuse.DirEntry)
	for ds.HasNext() {
		entry, errno := ds.Next()
		if errno != 0 {
			t.Fatalf("unexpected errno while iterating dir stream: %v", errno)
		}
		result[entry.Name] = entry
	}
	ds.Close()
	return result
}

// Test that Getattr correctly populates the attributes when an S3Node is of a regular file
func TestGetattr_File(t *testing.T) {
	parent := makeDir(1, "", nil)
	file := makeFile(2, "a.txt", "a.txt", 123, parent)

	node := &S3Node{file: file}
	out := &gofuse.AttrOut{}

	errno := node.Getattr(context.Background(), nil, out)
	if errno != 0 {
		t.Fatalf("Getattr returned errno %v, want 0", errno)
	}

	// Inode correctness
	if got, want := out.Ino, uint64(2); got != want {
		t.Fatalf("out.Ino = %d, want %d", got, want)
	}
	// size correctness
	if got, want := out.Size, uint64(123); got != want {
		t.Fatalf("out.Size = %d, want %d", got, want)
	}
	// mode correctness
	if out.Mode != syscall.S_IFREG|0644 {
		t.Fatalf("out.Mode = %#o, want regular file mode %#o", out.Mode, syscall.S_IFREG|0644)
	}
	// time be set
	if out.Atime == 0 || out.Mtime == 0 || out.Ctime == 0 {
		t.Fatalf("timestamps should be set, got Atime=%d Mtime=%d Ctime=%d", out.Atime, out.Mtime, out.Ctime)
	}
}

func TestGetattr_Directory(t *testing.T) {
	root := makeDir(1, "", nil)
	dir := makeDir(3, "subdir", root)

	node := &S3Node{file: dir}
	out := &gofuse.AttrOut{}

	errno := node.Getattr(context.Background(), nil, out)
	if errno != 0 {
		t.Fatalf("Getattr returned errno %v, want 0", errno)
	}

	if got, want := out.Ino, uint64(3); got != want {
		t.Fatalf("out.Ino = %d, want %d", got, want)
	}
	if out.Mode != syscall.S_IFDIR|0755 {
		t.Fatalf("out.Mode = %#o, want directory mode %#o", out.Mode, syscall.S_IFDIR|0755)
	}

	if out.Size != 0 {
		t.Fatalf("out.Size = %d, want 0 for directory in current implementation", out.Size)
	}
}

// func TestSetattr_UpdatesSize(t *testing.T) {
// 	parent := makeDir(1, "", nil)
// 	file := makeFile(2, "b.txt", "b.txt", 10, parent)

// 	node := &S3Node{file: file}
// 	in := &gofuse.SetAttrIn{}
// 	in.Valid = gofuse.FATTR_SIZE
// 	in.Size = 999

// 	out := &gofuse.AttrOut{}
// 	errno := node.Setattr(context.Background(), nil, in, out)
// 	if errno != 0 {
// 		t.Fatalf("Setattr returned errno %v, want 0", errno)
// 	}

// 	// file has changed
// 	if got, want := file.Size, int64(999); got != want {
// 		t.Fatalf("file.Size = %d, want %d", got, want)
// 	}
// 	if got, want := out.Size, uint64(999); got != want {
// 		t.Fatalf("out.Size = %d, want %d", got, want)
// 	}
// 	// mode is regular file
// 	if out.Mode != syscall.S_IFREG|0644 {
// 		t.Fatalf("out.Mode = %#o, want %#o", out.Mode, syscall.S_IFREG|0644)
// 	}
// }

func TestOpen_FileAndDirectory(t *testing.T) {
	root := makeDir(1, "", nil)

	fileNode := &S3Node{
		file: makeFile(2, "c.txt", "c.txt", 5, root),
	}
	dirNode := &S3Node{
		file: makeDir(3, "dir", root),
	}

	_, flags, errno := fileNode.Open(context.Background(), 0)
	// file can be opened
	if errno != 0 {
		t.Fatalf("Open(file) errno = %v, want 0", errno)
	}
	if flags != gofuse.FOPEN_KEEP_CACHE {
		t.Fatalf("Open(file) flags = %d, want %d", flags, gofuse.FOPEN_KEEP_CACHE)
	}

	_, _, errno = dirNode.Open(context.Background(), 0)
	// can only open as a directory
	if errno != syscall.EISDIR {
		t.Fatalf("Open(dir) errno = %v, want %v", errno, syscall.EISDIR)
	}
}

// Test Readdir can retur . / .. / regular children in dir
func TestReaddir_ReturnsDotDotAndChildren(t *testing.T) {
	root := makeDir(1, "", nil)
	subdir := makeDir(2, "subdir", root)
	file := makeFile(3, "note.txt", "note.txt", 42, root)

	root.Entries["subdir"] = subdir
	root.Entries["note.txt"] = file

	node := &S3Node{file: root}

	ds, errno := node.Readdir(context.Background())
	if errno != 0 {
		t.Fatalf("Readdir returned errno %v, want 0", errno)
	}

	entries := collectDirEntries(t, ds)

	if _, ok := entries["."]; !ok {
		t.Fatalf("Readdir missing '.' entry")
	}
	if _, ok := entries[".."]; !ok {
		t.Fatalf("Readdir missing '..' entry")
	}
	if _, ok := entries["subdir"]; !ok {
		t.Fatalf("Readdir missing 'subdir' entry")
	}
	if _, ok := entries["note.txt"]; !ok {
		t.Fatalf("Readdir missing 'note.txt' entry")
	}

	if got := entries["."].Mode; got != syscall.S_IFDIR {
		t.Fatalf("'.' mode = %#o, want %#o", got, syscall.S_IFDIR)
	}
	if got := entries[".."].Mode; got != syscall.S_IFDIR {
		t.Fatalf("'..' mode = %#o, want %#o", got, syscall.S_IFDIR)
	}
	if got := entries["subdir"].Mode; got != syscall.S_IFDIR {
		t.Fatalf("'subdir' mode = %#o, want %#o", got, syscall.S_IFDIR)
	}
	if got := entries["note.txt"].Mode; got != syscall.S_IFREG {
		t.Fatalf("'note.txt' mode = %#o, want %#o", got, syscall.S_IFREG)
	}
}

// Test Readdir has correct inode for . and ..
func TestReaddir_SubdirectoryParentInode(t *testing.T) {
	root := makeDir(1, "", nil)
	subdir := makeDir(2, "subdir", root)
	child := makeFile(4, "inside.txt", "subdir/inside.txt", 8, subdir)

	subdir.Entries["inside.txt"] = child
	root.Entries["subdir"] = subdir

	node := &S3Node{file: subdir}

	ds, errno := node.Readdir(context.Background())
	if errno != 0 {
		t.Fatalf("Readdir returned errno %v, want 0", errno)
	}

	entries := collectDirEntries(t, ds)

	if got, want := entries["."].Ino, uint64(2); got != want {
		t.Fatalf("'.' inode = %d, want %d", got, want)
	}
	if got, want := entries[".."].Ino, uint64(1); got != want {
		t.Fatalf("'..' inode = %d, want %d", got, want)
	}
	if got, want := entries["inside.txt"].Ino, uint64(4); got != want {
		t.Fatalf("'inside.txt' inode = %d, want %d", got, want)
	}
}
