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

var _ fs.NodeSetattrer = (*S3Node)(nil)
var _ fs.NodeGetattrer = (*S3Node)(nil)
var _ fs.NodeReaddirer = (*S3Node)(nil)
var _ fs.NodeOpener = (*S3Node)(nil)
var _ fs.NodeReader = (*S3Node)(nil)
var _ fs.NodeWriter = (*S3Node)(nil)
var _ fs.NodeLookuper = (*S3Node)(nil)
var _ fs.NodeCreater = (*S3Node)(nil)
var _ fs.NodeUnlinker = (*S3Node)(nil)
var _ fs.NodeRmdirer = (*S3Node)(nil)
var _ fs.NodeMkdirer = (*S3Node)(nil)
var _ fs.NodeFlusher = (*S3Node)(nil)
var _ fs.NodeReleaser = (*S3Node)(nil)
var _ fs.NodeCreater = (*S3Root)(nil)
var _ fs.NodeUnlinker = (*S3Root)(nil)
var _ fs.NodeMkdirer = (*S3Root)(nil)

// chunkS3Key returns the S3 key for a given chunk.
// Format: {fullPath}/{chunkIndex}
// PutObject will overwrite the same key on each flush, no GC needed.
func chunkS3Key(fullPath string, index int) string {
	key := fullPath
	if len(key) > 0 && key[0] == '/' {
		key = key[1:]
	}
	return fmt.Sprintf("%s/%d", key, index)
}

// Build metadata tree and map into FUSE inode tree.
// OnAdd is called when this InodeEmbedder is initialized.
func (root *S3Root) OnAdd(ctx context.Context) {
	objects, err := root.client.ListObjects(ctx, "")
	if err != nil {
		fmt.Printf("ERROR: OnAdd ListObjects failed: %v\n", err)
		return
	}
	root.tree.BuildTree(objects)
	rootFile, _ := root.tree.GetFile("/")
	BuildFuseTree(ctx, &root.Inode, rootFile)
}

// BuildFuseTree recursively adds all children of a metadata node to the FUSE inode tree.
func BuildFuseTree(ctx context.Context, inode *fs.Inode, dir *metadata.Entry) {
	for name, entry := range dir.Entries {
		if name == "." || name == ".." {
			continue
		}
		node := &S3Node{file: entry}
		var attr fs.StableAttr
		if entry.IsDir {
			attr = fs.StableAttr{Mode: syscall.S_IFDIR, Ino: entry.Inode}
		} else {
			attr = fs.StableAttr{Mode: syscall.S_IFREG, Ino: entry.Inode}
		}
		ch := inode.NewPersistentInode(ctx, node, attr)
		inode.AddChild(name, ch, true)
		if entry.IsDir {
			BuildFuseTree(ctx, ch, entry)
		}
	}
}

// Setattr handles attribute changes including truncate.
func (n *S3Node) Setattr(ctx context.Context, f fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	if n.file == nil {
		return syscall.EIO
	}

	if size, ok := in.GetSize(); ok {
		newSize := int64(size)
		root := n.Root().Operations().(*S3Root)

		n.file.Mu.Lock()

		if newSize == 0 {
			// Evict all chunks from cache and clear metadata
			for _, chunk := range n.file.Chunks {
				root.cache.EvictObject(chunk.S3Key)
			}
			n.file.Chunks = make(map[int]*metadata.Chunk)

		} else if newSize < n.file.Size {
			// Remove chunks that are entirely beyond newSize
			lastIndex := int((newSize - 1) / metadata.ChunkSize)
			for idx, chunk := range n.file.Chunks {
				if idx > lastIndex {
					root.cache.EvictObject(chunk.S3Key)
					delete(n.file.Chunks, idx)
				}
			}
			// Trim the size of the last chunk that straddles the boundary
			if lastChunk, exists := n.file.Chunks[lastIndex]; exists {
				chunkStart := int64(lastIndex) * metadata.ChunkSize
				lastChunk.Size = newSize - chunkStart
			}

		}
		// newSize > n.file.Size: sparse extension, just update Size.
		// Reads of the gap will return zeros (handled in Read).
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

// Readdir returns the contents of a directory.
func (n *S3Node) Readdir(ctx context.Context) (fs.DirStream, syscall.Errno) {
	if !n.file.IsDir {
		fmt.Printf("ERROR: Readdir called on non-directory %q\n", n.file.FileName)
		return nil, syscall.ENOTDIR
	}

	entries := []fuse.DirEntry{}
	entries = append(entries, fuse.DirEntry{Name: ".", Mode: syscall.S_IFDIR, Ino: n.file.Inode})

	parentIno := n.file.Inode
	if n.file.Parent != nil {
		parentIno = n.file.Parent.Inode
	} else {
		fmt.Printf("WARN: Readdir on node %q has nil parent; using self inode for '..'\n", n.file.FileName)
	}
	entries = append(entries, fuse.DirEntry{Name: "..", Mode: syscall.S_IFDIR, Ino: parentIno})

	for name, entry := range n.file.Entries {
		var mode uint32
		if entry.IsDir {
			mode = syscall.S_IFDIR
		} else {
			mode = syscall.S_IFREG
		}
		entries = append(entries, fuse.DirEntry{Name: name, Mode: mode, Ino: entry.Inode})
	}
	return fs.NewListDirStream(entries), 0
}

// Open a file.
func (n *S3Node) Open(ctx context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	if n.file.IsDir {
		return nil, 0, syscall.EISDIR
	}
	return nil, fuse.FOPEN_KEEP_CACHE, 0
}

// Read reads data from a file starting at offset off.
// Unwritten regions (sparse holes) return zeros.
func (n *S3Node) Read(ctx context.Context, fh fs.FileHandle, dest []byte, off int64) (fuse.ReadResult, syscall.Errno) {
	if n.file.IsDir {
		return nil, syscall.EISDIR
	}

	n.file.Mu.RLock()
	fileSize := n.file.Size
	n.file.Mu.RUnlock()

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

		n.file.Mu.RLock()
		chunk, exists := n.file.Chunks[index]
		n.file.Mu.RUnlock()

		if !exists {
			// Sparse hole: return zeros
			for i := int64(0); i < toRead; i++ {
				dest[totalRead+int(i)] = 0
			}
			totalRead += int(toRead)
			currOff += toRead
			remaining -= int(toRead)
			continue
		}

		tmpBuf := make([]byte, toRead)
		nRead, err := root.cache.ReadAt(ctx, chunk.S3Key, chunk.Size, tmpBuf, innerOff)
		if err != nil && err != io.EOF {
			fmt.Printf("ERROR: Read ReadAt failed: key=%q err=%v\n", chunk.S3Key, err)
			return nil, syscall.EIO
		}
		copy(dest[totalRead:], tmpBuf[:nRead])
		totalRead += nRead
		currOff += int64(nRead)
		remaining -= nRead

		if nRead == 0 {
			break
		}
	}
	return fuse.ReadResultData(dest[:totalRead]), 0
}

// Lookup looks up a file by name in a directory.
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
	t := uint64(time.Now().Unix())
	out.Atime, out.Mtime, out.Ctime = t, t, t
	if entry.IsDir {
		out.Mode = syscall.S_IFDIR | 0755
	} else {
		out.Mode = syscall.S_IFREG | 0644
	}
	newNode := &S3Node{file: entry}
	stable := fs.StableAttr{Ino: entry.Inode, Mode: out.Mode}
	return n.NewInode(ctx, newNode, stable), 0
}

// Create creates a new file under a regular directory node.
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

// Create creates a new file under the root node.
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
	stable := fs.StableAttr{Ino: newEntry.Inode, Mode: out.Mode}
	return r.NewInode(ctx, newNode, stable), nil, 0, 0
}

// Unlink deletes a file from a regular directory node.
func (n *S3Node) Unlink(ctx context.Context, name string) syscall.Errno {
	entry, exists := n.file.Entries[name]
	if !exists {
		return syscall.ENOENT
	}
	rootNode := n.Root().Operations().(*S3Root)

	entry.Mu.Lock()
	for _, chunk := range entry.Chunks {
		rootNode.cache.EvictFile(chunk.S3Key)
		if err := rootNode.client.DeleteObject(ctx, chunk.S3Key); err != nil {
			fmt.Printf("WARN: Unlink DeleteObject failed: key=%q err=%v\n", chunk.S3Key, err)
		}
	}
	entry.Mu.Unlock()

	if err := rootNode.tree.Delete(entry.FullPath); err != nil {
		fmt.Printf("ERROR: Unlink Delete failed: path=%q err=%v\n", entry.FullPath, err)
		return syscall.ENOENT
	}
	return 0
}

// Unlink deletes a file from the root node.
func (r *S3Root) Unlink(ctx context.Context, name string) syscall.Errno {
	rootEntry, err := r.tree.GetFile("/")
	if err != nil {
		return syscall.ENOENT
	}

	rootEntry.Mu.RLock()
	entry, exists := rootEntry.Entries[name]
	rootEntry.Mu.RUnlock()
	if !exists {
		return syscall.ENOENT
	}

	entry.Mu.Lock()
	for _, chunk := range entry.Chunks {
		r.cache.EvictFile(chunk.S3Key)
		if err := r.client.DeleteObject(ctx, chunk.S3Key); err != nil {
			fmt.Printf("WARN: Root Unlink DeleteObject failed: key=%q err=%v\n", chunk.S3Key, err)
		}
	}
	entry.Mu.Unlock()

	if err := r.tree.Delete(entry.FullPath); err != nil {
		fmt.Printf("ERROR: Root Unlink Delete failed: path=%q err=%v\n", entry.FullPath, err)
		return syscall.ENOENT
	}
	return 0
}

// Rmdir removes a directory.
func (n *S3Node) Rmdir(ctx context.Context, name string) syscall.Errno {
	entry, exists := n.file.Entries[name]
	if !exists {
		return syscall.ENOENT
	}
	if !entry.IsDir {
		return syscall.ENOTDIR
	}
	rootNode := n.Root().Operations().(*S3Root)
	if err := rootNode.tree.Delete(entry.FullPath); err != nil {
		fmt.Printf("ERROR: Rmdir failed: path=%q err=%v\n", entry.FullPath, err)
		return syscall.ENOTEMPTY
	}
	return 0
}

// Write writes data to a file at offset off, splitting into chunks.
// Each chunk is written to the cache (SSD) first; Flush pushes to S3.
// S3 key format: {fullPath}/{chunkIndex}  (fixed key, PutObject overwrites)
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

		// Resolve the logical chunk to a writable chunk.
		// If this chunk is shared by a snapshot, this call performs COW.
		writableChunk := n.file.CreateOrGetWritableChunk(index)
		if writableChunk == nil {
			fmt.Printf("ERROR: Write failed to allocate writable chunk: path=%q index=%d\n", n.file.FullPath, index)
			return uint32(totalWritten), syscall.EIO
		}

		// Ensure the writable chunk has a versioned physical object key.
		// Do NOT use the old fixed "{fullPath}/{chunkIndex}" key anymore.
		if writableChunk.S3Key == "" {
			writableChunk.S3Key = metadata.MakeChunkObjectKey(
				n.file.FullPath,
				index,
				writableChunk.Version,
			)
		}

		chunkSize := writableChunk.Size
		ts := time.Now().UnixNano()

		// Write into SSD cache under this chunk's own object key.
		nWritten, err := root.cache.WriteAt(
			ctx,
			writableChunk.S3Key,
			&chunkSize,
			data[totalWritten:totalWritten+int(toWrite)],
			innerOff,
		)
		if err != nil {
			fmt.Printf("ERROR: Write WriteAt failed: key=%q err=%v\n", writableChunk.S3Key, err)
			return uint32(totalWritten), syscall.EIO
		}

		// Update the chunk metadata in place.
		// Avoid root.tree.AddChunk(...), because that would replace the chunk
		// object and lose the COW/versioning semantics.
		n.file.Mu.Lock()
		writableChunk.Size = chunkSize
		writableChunk.Timestamp = ts
		n.file.Mu.Unlock()

		totalWritten += nWritten
		currOff += int64(nWritten)
		remaining -= nWritten
	}

	// Update apparent file size.
	n.file.Mu.Lock()
	if currOff > n.file.Size {
		n.file.Size = currOff
	}
	n.file.Mu.Unlock()

	return uint32(totalWritten), 0
}

// Mkdir creates a new directory under a regular node.
func (n *S3Node) Mkdir(ctx context.Context, name string, mode uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	parentPath := n.file.FullPath
	path := parentPath + "/" + name
	if parentPath == "/" {
		path = "/" + name
	}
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

// Mkdir creates a new directory under the root node.
func (r *S3Root) Mkdir(ctx context.Context, name string, mode uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	path := "/" + name
	newEntry, err := r.tree.InsertDir(path)
	if err != nil {
		fmt.Printf("ERROR: Root Mkdir InsertDir failed: path=%q err=%v\n", path, err)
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


// // Flush is called on each close(). Flushes all dirty chunks to S3.
// func (n *S3Node) Flush(ctx context.Context, f fs.FileHandle) syscall.Errno {
// 	if n.file.IsDir {
// 		return 0
// 	}
// 	root := n.Root().Operations().(*S3Root)

// 	n.file.Mu.RLock()
// 	chunksToFlush := make([]*metadata.Chunk, 0, len(n.file.Chunks))
// 	for _, c := range n.file.Chunks {
// 		chunksToFlush = append(chunksToFlush, c)
// 	}
// 	n.file.Mu.RUnlock()

// 	for _, c := range chunksToFlush {
// 		if err := root.cache.FlushFile(ctx, c.S3Key, c.Size); err != nil {
// 			fmt.Printf("ERROR: Flush FlushFile failed: key=%q err=%v\n", c.S3Key, err)
// 			return syscall.EIO
// 		}
// 	}
// 	return 0
// }

func (n *S3Node) Flush(ctx context.Context, f fs.FileHandle) syscall.Errno {
	if err := n.flushDirtyChunks(ctx); err != nil {
		fmt.Printf("ERROR: Flush failed: %v\n", err)
		return syscall.EIO
	}
	return 0
}

// Release is called when the last file descriptor is closed.
func (n *S3Node) Release(ctx context.Context, f fs.FileHandle) syscall.Errno {
	if err := n.flushDirtyChunks(ctx); err != nil {
		fmt.Printf("ERROR: Release flush failed: %v\n", err)
		return syscall.EIO
	}
	return 0
}

func (n *S3Node) flushDirtyChunks(ctx context.Context) error {
	if n.file == nil || n.file.IsDir {
		return nil
	}

	root := n.Root().Operations().(*S3Root)

	n.file.Mu.RLock()
	chunks := make([]*metadata.Chunk, 0, len(n.file.Chunks))
	for _, ch := range n.file.Chunks {
		chunks = append(chunks, ch)
	}
	n.file.Mu.RUnlock()

	for _, ch := range chunks {
		if ch == nil {
			continue
		}

		if !root.cache.HasDirtyObject(ch.S3Key) {
			continue
		}

		if err := root.cache.ScheduleFlushObject(ctx, ch.S3Key, ch.Size); err != nil {
			return err
		}
	}
	return nil
}