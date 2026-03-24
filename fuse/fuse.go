package fuse

import (
	"context"
	"syscall"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	"gitlab.oit.duke.edu/cy240/ece566-project/metadata"
	"gitlab.oit.duke.edu/cy240/ece566-project/storage"
)

// S3Node is a file(directory) represented in FUSE.
type S3Node struct {
	fs.Inode
	file *metadata.Entry // pointer to our metadata node
}

// S3Root is the root node of the filesystem.
// It holds references to the S3 client and metadata tree.
type S3Root struct {
	fs.Inode
	client *storage.S3Client
	tree   *metadata.MetaTree
}

// Build metadata tree and map into FUSE inode tree.
// OnAdd is called when this InodeEmbedder is initialized.
func (root *S3Root) OnAdd(ctx context.Context) {
	// fetch all objects from S3
	objects, err := root.client.ListObjects(ctx, "")
	if err != nil {
		return
	}
	root.tree.BuildTree(objects)
	rootFile, _ := root.tree.GetFile("/")
	BuildFuseTree(ctx, &root.Inode, rootFile)
}

// A helper: recursively adds all children of a metadata node to the FUSE inode tree.
func BuildFuseTree(ctx context.Context, inode *fs.Inode, dir *metadata.Entry) {
	for name, entry := range dir.Entries {
		if name == "." || name == ".." {
			continue
		}
		node := &S3Node{file: entry}
		var attr fs.StableAttr
		if entry.IsDir {
			attr = fs.StableAttr{
				Mode: syscall.S_IFDIR,
				Ino:  entry.Inode,
			}
		} else {
			attr = fs.StableAttr{
				Mode: syscall.S_IFREG,
				Ino:  entry.Inode,
			}
		}
		ch := inode.NewPersistentInode(ctx, node, attr)
		inode.AddChild(name, ch, true)
		if entry.IsDir {
			BuildFuseTree(ctx, ch, entry)
		}
	}
}

// Getattr returns the attributes of a file or directory.
func (n *S3Node) Getattr(ctx context.Context, f fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	// for now, return mode, size and inode
	if n.file.IsDir {
		out.Mode = syscall.S_IFDIR | 0755
	} else {
		out.Mode = syscall.S_IFREG | 0444
		out.Size = uint64(n.file.Size)
	}
	out.Ino = n.file.Inode
	return 0
}

// Readdir returns contents in a directory.
func (n *S3Node) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	entries := []fuse.DirEntry{}
	// . and ..
	entries = append(entries, fuse.DirEntry{
		Name: ".",
		Mode: syscall.S_IFDIR,
		Ino:  n.file.Inode,
	})
	entries = append(entries, fuse.DirEntry{
		Name: "..",
		Mode: syscall.S_IFDIR,
		Ino:  n.file.Parent.Inode,
	})
	// all other files
	for name, entry := range n.file.Entries {
		var mode uint32
		if entry.IsDir {
			mode = syscall.S_IFDIR
		} else {
			mode = syscall.S_IFREG
		}
		entries = append(entries, fuse.DirEntry{
			Name: name,
			Mode: mode,
			Ino:  entry.Inode,
		})
	}
	return fs.NewListDirStream(entries), 0
}

func (n *S3Node) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	// TODO: implement fuse open
	return nil, fuse.FOPEN_KEEP_CACHE, 0
}

func (n *S3Node) Read(ctx context.Context, fh fs.FileHandle, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	// TODO: implement fuse read
	// For now return empty content
	return fuse.ReadResultData([]byte{}), 0
}
