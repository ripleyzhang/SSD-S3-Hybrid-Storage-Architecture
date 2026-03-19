package fuse

import (
	"context"
	"syscall"
	"github.com/hanwen/go-fuse/v2/fuse"
)

type MyFileSystem struct {
	fuse.RawFileSystem
	Root *vfs.Node
	InoMap map[uint64]*vfs.Node 
}

func (fs *MyFileSystem) GetAttr(cancel <-chan struct{}, in *fuse.GetAttrIn, out *fuse.AttrOut) fuse.Status {
	node, ok := fs.InoMap[in.NodeId]
	if !ok {
		return fuse.ENOENT 
	}

	out.Attr.Ino = node.Inode
	out.Attr.Size = node.Size
	out.Attr.Mtime = uint64(node.Mtime.Unix())
	
	if node.IsDir {
		out.Attr.Mode = syscall.S_IFDIR | 0755
	} else {
		out.Attr.Mode = syscall.S_IFREG | 0644
	}
	
	return fuse.OK
}

func (fs *MyFileSystem) ReadDir(cancel <-chan struct{}, in *fuse.ReadIn, out *fuse.DirEntryList) fuse.Status {
	node, ok := fs.InoMap[in.NodeId]
	if !ok || !node.IsDir {
		return fuse.ENOTDIR
	}

	out.AddDirEntry(fuse.DirEntry{Name: ".", Mode: syscall.S_IFDIR, Ino: node.Inode})

	for name, child := range node.Children {
		mode := uint32(syscall.S_IFREG)
		if child.IsDir {
			mode = syscall.S_IFDIR
		}
		
		if !out.AddDirEntry(fuse.DirEntry{Name: name, Mode: mode, Ino: child.Inode}) {
			break
		}
	}

	return fuse.OK
}
