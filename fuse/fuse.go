package fuse

import (
	"context"
	"fmt"
	"io"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	"gitlab.oit.duke.edu/cy240/ece566-project/cache"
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
	cache  *cache.Manager
}

// Build metadata tree and map into FUSE inode tree.
// OnAdd is called when this InodeEmbedder is initialized.
// TODO: dynamically lookup inode
func (root *S3Root) OnAdd(ctx context.Context) {
	// fetch all objects from S3
	objects, err := root.client.ListObjects(ctx, "")
	if err != nil {
		fmt.Printf("ERROR: OnAdd ListObjects failed: %v\n", err)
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

var _ fs.NodeSetattrer = (*S3Node)(nil)

// Set attribute, do truncate for write operations
func (n *S3Node) Setattr(ctx context.Context, f fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	if n.file == nil {
		return syscall.EIO
	}

	if size, ok := in.GetSize(); ok {
		newSize := int64(size)

		n.file.Mu.Lock()
		if newSize == 0 {
			n.file.Chunks = make(map[int]*metadata.Chunk)
		} else if newSize < n.file.Size {
			lastIndex := int((newSize - 1) / metadata.ChunkSize)
			for idx := range n.file.Chunks {
				if idx > lastIndex {
					delete(n.file.Chunks, idx)
				}
			}
		}
		n.file.Size = newSize
		n.file.Mu.Unlock()
	}
	return n.Getattr(ctx, f, out)
}

// Getattr returns the attributes of a file or directory.
func (n *S3Node) Getattr(ctx context.Context, f fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	if n.file == nil {
		fmt.Printf("ERROR: Getattr called with nil metadata entry\n")
		return syscall.EIO
	}
	// for now, return mode, size and inode
	if n.file.IsDir {
		out.Mode = syscall.S_IFDIR | 0755
	} else {
		out.Mode = syscall.S_IFREG | 0644
		out.Size = uint64(n.file.Size)
	}
	out.Ino = n.file.Inode
	t := uint64(time.Now().Unix())
	out.Atime = t
	out.Mtime = t
	out.Ctime = t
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

	if !n.file.IsDir {
		fmt.Printf("ERROR: Readdir called on non-directory %q\n", n.file.FileName)
		return nil, syscall.ENOTDIR
	}
	parentIno := n.file.Inode
	// when n.file.Parent == nil, .. point to itself
	if n.file.Parent != nil {
		parentIno = n.file.Parent.Inode
	} else {
		fmt.Printf("WARN: Readdir on node %q has nil parent; using self inode for '..'\n", n.file.FileName)
	}
	entries = append(entries, fuse.DirEntry{
		Name: "..",
		Mode: syscall.S_IFDIR,
		Ino:  parentIno,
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

// Open file
func (n *S3Node) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	if n.file.IsDir {
		fmt.Printf("ERROR: Open called with nil metadata entry\n")
		return nil, 0, syscall.EISDIR
	}
	return nil, fuse.FOPEN_KEEP_CACHE, 0
}

// Read file from offset off. Read from SSD
func (n *S3Node) Read(ctx context.Context, fh fs.FileHandle, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	if n.file.IsDir {
		return nil, syscall.EISDIR
	}
	fileSize := n.file.Size
	if off >= fileSize {
		return fuse.ReadResultData([]byte{}), 0
	}
	root := n.Root().Operations().(*S3Root)

	totalRead := 0
	remaining := len(dest)
	currOff := off
	for remaining > 0 && currOff < fileSize {
		index := int(currOff / metadata.ChunkSize)
		innerOff := currOff % metadata.ChunkSize
		canReadInChunk := metadata.ChunkSize - innerOff

		toRead := int64(remaining)
		if toRead > canReadInChunk {
			toRead = canReadInChunk
		}
		if currOff+toRead > fileSize {
			toRead = fileSize - currOff
		}

		chunk, exists := n.file.Chunks[index]
		if !exists {
			for i := int64(0); i < toRead; i++ {
				dest[totalRead+int(i)] = 0
			}
		} else {
			tmpBuf := make([]byte, toRead)
			nRead, err := root.cache.ReadAt(ctx, chunk.S3Key, chunk.Size, tmpBuf, innerOff)
			if err != nil && err != io.EOF {
				return nil, syscall.EIO
			}
			copy(dest[totalRead:], tmpBuf[:nRead])
			if int64(nRead) < toRead {
				totalRead += nRead
				break
			}
		}
		totalRead += int(toRead)
		currOff += toRead
		remaining -= int(toRead)
	}
	return fuse.ReadResultData(dest[:totalRead]), 0
}

// Lookup specific file from the metadata tree
// Returns an Inode Embedder of the file to look up
func (n *S3Node) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if !n.file.IsDir {
		return nil, syscall.ENOTDIR
	}
	entry, exists := n.file.Entries[name]
	if !exists {
		return nil, syscall.ENOENT
	}
	out.Ino = entry.Inode
	out.Size = uint64(entry.Size)
	importTime := uint64(time.Now().Unix())
	out.Atime, out.Mtime, out.Ctime = importTime, importTime, importTime
	if entry.IsDir {
		out.Mode = syscall.S_IFDIR | 0755
	} else {
		out.Mode = syscall.S_IFREG | 0444
	}
	newNode := &S3Node{file: entry}
	stable := fs.StableAttr{
		Ino:  entry.Inode,
		Mode: out.Mode,
	}
	return n.NewInode(ctx, newNode, stable), 0
}

// Create a new file with the given name
// Returns an Inode Embedder of the new file node
func (n *S3Node) Create(ctx context.Context, name string, flags uint32, mode uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	rootOp := n.Root().Operations().(*S3Root)
	parentPath := n.file.FullPath
	path := parentPath + "/" + name
	if parentPath == "/" {
		path = "/" + name
	}
	newEntry, err := rootOp.tree.InsertFile(path)
	if err != nil {
		fmt.Printf("ERROR: Create InsertFile failed: path=%q err=%v\n", path, err)
		return nil, nil, 0, syscall.EEXIST
	}
	out.Ino = newEntry.Inode
	out.Mode = syscall.S_IFREG | mode
	t := uint64(time.Now().Unix())
	out.Atime, out.Mtime, out.Ctime = t, t, t
	newNode := &S3Node{file: newEntry}
	stable := fs.StableAttr{Ino: newEntry.Inode, Mode: out.Mode}
	return n.NewInode(ctx, newNode, stable), nil, 0, 0
}

// Create func of S3Root
func (r *S3Root) Create(ctx context.Context, name string, flags uint32, mode uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	path := "/" + name
	newEntry, err := r.tree.InsertFile(path)
	if err != nil {
		fmt.Printf("ERROR: Root Create InsertFile failed: path=%q err=%v\n", path, err)
		return nil, nil, 0, syscall.EEXIST
	}

	out.Ino = newEntry.Inode
	out.Mode = syscall.S_IFREG | mode
	t := uint64(time.Now().Unix())
	out.Atime, out.Mtime, out.Ctime = t, t, t

	newNode := &S3Node{file: newEntry}
	stable := fs.StableAttr{
		Ino:  newEntry.Inode,
		Mode: out.Mode,
	}
	return r.NewInode(ctx, newNode, stable), nil, 0, 0
}

// Delete a single file from regular file node
func (n *S3Node) Unlink(ctx context.Context, name string) syscall.Errno {
	entry, exists := n.file.Entries[name]
	if !exists {
		return syscall.ENOENT
	}
	rootNode := n.Root().Operations().(*S3Root)
	entry.Mu.Lock()
	for _, chunk := range entry.Chunks {
		_ = rootNode.client.DeleteObject(ctx, chunk.S3Key)
	}
	entry.Mu.Unlock()
	path := entry.FullPath
	if err := rootNode.tree.Delete(path); err != nil {
		return syscall.ENOENT
	}
	return 0
}

// Delete a single file from root node
func (r *S3Root) Unlink(ctx context.Context, name string) syscall.Errno {
	rootEntry, err := r.tree.GetFile("/")
	if err != nil {
		return syscall.ENOENT
	}
	rootEntry.Mu.Lock()
	entry, exists := rootEntry.Entries[name]
	rootEntry.Mu.Unlock()

	if !exists {
		return syscall.ENOENT
	}
	entry.Mu.Lock()
	for _, chunk := range entry.Chunks {
		err := r.client.DeleteObject(ctx, chunk.S3Key)
		if err != nil {
			fmt.Printf("WARN: Failed to delete S3 chunk %s: %v\n", chunk.S3Key, err)
		}
	}
	entry.Mu.Unlock()
	path := entry.FullPath
	if err := r.tree.Delete(path); err != nil {
		fmt.Printf("ERROR: Failed to delete %s from tree: %v\n", path, err)
		return syscall.ENOENT
	}
	return 0
}

// Remove a directory
func (n *S3Node) Rmdir(ctx context.Context, name string) syscall.Errno {
	path := "/" + n.Path(nil) + "/" + name
	rootNode := n.Root().Operations().(*S3Root)
	tree := rootNode.tree
	err := tree.Delete(path)
	if err != nil {
		fmt.Printf("ERROR: Rmdir failed: parent=%q child=%q path=%q err=%v\n", n.file.FileName, name, path, err)
		return syscall.ENOENT
	}
	return 0
}

// write data to file at offset off. Write to SSD
func (n *S3Node) Write(ctx context.Context, fh fs.FileHandle, data []byte, off int64) (uint32, syscall.Errno) {
	root := n.Root().Operations().(*S3Root)
	totalWritten := 0
	remaining := len(data)
	currOff := off
	for remaining > 0 {
		index := int(currOff / metadata.ChunkSize)
		innerOff := currOff % metadata.ChunkSize

		canWriteInChunk := int64(metadata.ChunkSize) - innerOff
		toWrite := int64(remaining)
		if toWrite > canWriteInChunk {
			toWrite = canWriteInChunk
		}

		var chunkSize int64
		n.file.Mu.Lock()
		chunk, exists := n.file.Chunks[index]
		if exists {
			chunkSize = chunk.Size
		} else {
			chunkSize = 0
		}
		n.file.Mu.Unlock()
		ts := time.Now().UnixNano()
		newS3Key := fmt.Sprintf("%s/%d/%d", n.file.FullPath, index, ts)
		nRead, err := root.cache.WriteAt(ctx, newS3Key, &chunkSize, data[totalWritten:totalWritten+int(toWrite)], innerOff)
		if err != nil {
			fmt.Printf("ERROR: WriteAt failed: key=%s err=%v\n", newS3Key, err)
			return uint32(totalWritten), syscall.EIO
		}
		root.tree.AddChunk(n.file.FullPath, index, newS3Key, chunkSize, ts)

		totalWritten += nRead
		currOff += int64(nRead)
		remaining -= nRead
	}
	n.file.Mu.Lock()
	if currOff > n.file.Size {
		n.file.Size = currOff
	}
	n.file.Mu.Unlock()
	return uint32(totalWritten), 0
}

// Mkdir on regular node
func (n *S3Node) Mkdir(ctx context.Context, name string, mode uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	path := "/" + n.Path(nil) + "/" + name
	rootNode := n.Root().Operations().(*S3Root)

	newEntry, err := rootNode.tree.InsertDir(path)
	if err != nil {
		fmt.Printf("ERROR: Mkdir InsertDir failed: path=%q err=%v\n", path, err)
		return nil, syscall.EEXIST
	}

	out.Ino = newEntry.Inode
	out.Mode = syscall.S_IFDIR | mode
	t := uint64(time.Now().Unix())
	out.Atime, out.Mtime, out.Ctime = t, t, t

	newNode := &S3Node{file: newEntry}
	stable := fs.StableAttr{Ino: newEntry.Inode, Mode: syscall.S_IFDIR}
	return n.NewInode(ctx, newNode, stable), 0
}

// Mkdir on root node
func (r *S3Root) Mkdir(ctx context.Context, name string, mode uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	path := "/" + name

	newEntry, err := r.tree.InsertDir(path)
	if err != nil {
		fmt.Printf("ERROR: Mkdir InsertDir failed: path=%q err=%v\n", path, err)
		return nil, syscall.EEXIST
	}

	out.Ino = newEntry.Inode
	out.Mode = syscall.S_IFDIR | mode
	t := uint64(time.Now().Unix())
	out.Atime, out.Mtime, out.Ctime = t, t, t

	newNode := &S3Node{file: newEntry}
	stable := fs.StableAttr{Ino: newEntry.Inode, Mode: syscall.S_IFDIR}
	return r.NewInode(ctx, newNode, stable), 0
}

func (n *S3Node) Flush(ctx context.Context, f fs.FileHandle) syscall.Errno {
	if n.file.IsDir {
		return syscall.EISDIR
	}
	root := n.Root().Operations().(*S3Root)

	n.file.Mu.Lock()
	chunksToFlush := make([]*metadata.Chunk, 0, len(n.file.Chunks))
	for _, c := range n.file.Chunks {
		chunksToFlush = append(chunksToFlush, c)
	}
	n.file.Mu.Unlock()

	for _, c := range chunksToFlush {
		if err := root.cache.FlushFile(ctx, c.S3Key, c.Size); err != nil {
			fmt.Printf("ERROR: FlushFile failed: key=%q\n", c.S3Key)
			return syscall.EIO
		}
	}
	return 0
}

var _ fs.NodeReleaser = (*S3Node)(nil)

// Perform local cleanup, and release resources.
func (n *S3Node) Release(ctx context.Context, f fs.FileHandle) syscall.Errno {
	if n.file == nil {
		fmt.Printf("ERROR: Release called with nil metadata entry\n")
		return syscall.EIO
	}
	if n.file.IsDir {
		return syscall.EISDIR
	}

	// No-op for now:
	// - Open/Create return nil file handle
	// - Read/Write operate through cache manager directly by key
	// - Flush is responsible for write-back
	return 0
}
