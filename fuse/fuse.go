package fuse

import (
	"sync"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fuse"
	"github.com/juicedata/go-fuse/v2/fuse"
	"gitlab.oit.duke.edu/cy240/ece566-project/metadata"
)

type fileSystem struct {
	fuse.RawFileSystem
	tree  *metadata.MetaTree
	nodes map[uint64]*metadata.File
	mu    sync.RWMutex
}

func (fs *fileSystem) GetAttr(cancel <-chan struct{}, in *fuse.GetAttrIn, out *fuse.AttrOut) fuse.Status {
	file, err := fs.meta.GetFileByInode(in.NodeId)
	if err != nil {
		return fuse.Status(syscall.ENOENT)
	}

	out.Attr.Ino = file.Inode
	out.Attr.Size = uint64(file.Size)

	if file.IsDir {
		out.Attr.Mode = syscall.S_IFDIR | 0755
	} else {
		out.Attr.Mode = syscall.S_IFREG | 0644
	}

	out.SetTimeout(time.Second)
	return fuse.OK
}

func (fs *fileSystem) Open(cancel <-chan struct{}, in *fuse.OpenIn, out *fuse.OpenOut) fuse.Status {
	return fuse.OK
}

func (fs *fileSystem) Read(cancel <-chan struct{}, in *fuse.ReadIn, out *fuse.ReadOut) fuse.Status {
	return fuse.OK
}

func (fs *fileSystem) Readdir(cancel <-chan struct{}, in *fuse.ReaddirIn, out *fuse.ReaddirOut) fuse.Status {
	return fuse.OK
}
