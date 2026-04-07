package fuse

import (
	"os"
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
		fmt.Printf("ERROR: Setattr called with nil metadata entry\n")
		return syscall.EIO
	} // To unit test TestSetattr_UpdatesSize

	if size, ok := in.GetSize(); ok {
		newSize := int64(size)
		rootNode := n.Root()
		if rootNode != nil {
			if root, ok := rootNode.Operations().(*S3Root); ok && root != nil && root.client != nil {
				if newSize == 0 {
					if err := root.client.PutObject(ctx, n.file.Key, []byte{}); err != nil {
						fmt.Printf("ERROR: Setattr truncate(0) PutObject failed: key=%q err=%v\n", n.file.Key, err)
						return syscall.EIO
					}
				} else if newSize < n.file.Size {
					// truncate
					data, err := root.client.ReadInRange(ctx, n.file.Key, 0, newSize)
					if err != nil {
						fmt.Printf("ERROR: Setattr truncate ReadInRange failed: key=%q err=%v\n", n.file.Key, err)
						return syscall.EIO
					}
					if err := root.client.PutObject(ctx, n.file.Key, data); err != nil {
						fmt.Printf("ERROR: Setattr truncate PutObject failed: key=%q err=%v\n", n.file.Key, err)
						return syscall.EIO
					}
				} else if newSize > n.file.Size {
					data, err := root.client.GetObject(ctx, n.file.Key)
					if err != nil {
						fmt.Printf("ERROR: Setattr extend GetObject failed: key=%q err=%v\n", n.file.Key, err)
						return syscall.EIO
					}
					buf := make([]byte, newSize)
					copy(buf, data)
					if err := root.client.PutObject(ctx, n.file.Key, buf); err != nil {
						fmt.Printf("ERROR: Setattr extend PutObject failed: key=%q err=%v\n", n.file.Key, err)
						return syscall.EIO
					}
				}
			}
		}
		n.file.Size = newSize
	}

	if atime, ok := in.GetATime(); ok {
		fmt.Printf("WARN: Setattr atime requested but not persisted: %v\n", atime)
	}
	if mtime, ok := in.GetMTime(); ok {
		fmt.Printf("WARN: Setattr mtime requested but not persisted: %v\n", mtime)
	}
	// if _, ok := in.GetMode(); ok {
	// }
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
	if off >= n.file.Size {
		return fuse.ReadResultData([]byte{}), 0
	}

	root, ok := n.Root().Operations().(*S3Root)
	if !ok || root == nil || root.cache == nil {
		fmt.Printf("ERROR: cache manager is not initialized for Read\n")
		return nil, syscall.EIO
	}

	buf := make([]byte, len(dest))
	nRead, err := root.cache.ReadAt(ctx, n.file.Key, n.file.Size, buf, off)
	if err != nil && err != io.EOF {
		fmt.Printf("ERROR: cache ReadAt failed: key=%q off=%d err=%v\n", n.file.Key, off, err)
		return nil, syscall.EIO
	}
	return fuse.ReadResultData(buf[:nRead]), 0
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
	rootNode := n.Root().Operations().(*S3Root)
	path := "/" + n.Path(nil) + "/" + name
	newKey := n.Path(nil) + "/" + name
	fmt.Printf("DEBUG: path=%q, newKey=%q\n", path, newKey)
	if err := rootNode.client.PutObject(ctx, newKey, []byte{}); err != nil {
		fmt.Printf("DEBUG: PutObject error: %v\n", err)
		return nil, nil, 0, syscall.EIO
	}
	newEntry, err := rootNode.tree.InsertFile(path, newKey, 0)
	if err != nil {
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
	newKey := name

	fmt.Fprintf(os.Stderr, "DEBUG: S3Root.Create path=%q key=%q flags=%#x mode=%#o\n", path, newKey, flags, mode)

	err := r.client.PutObject(ctx, newKey, []byte{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: S3Root.Create PutObject failed: bucket=%q key=%q err=%v\n", r.client.Bucket(), newKey, err)
		return nil, nil, 0, syscall.EIO
	}

	newEntry, err := r.tree.InsertFile(path, newKey, 0)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: S3Root.Create InsertFile failed: path=%q key=%q err=%v\n", path, newKey, err)
		if delErr := r.client.DeleteObject(ctx, newKey); delErr != nil {
			fmt.Fprintf(os.Stderr, "WARN: rollback delete failed for key=%q err=%v\n", newKey, delErr)
		}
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

	fmt.Fprintf(os.Stderr, "DEBUG: S3Root.Create success path=%q key=%q ino=%d\n", path, newKey, newEntry.Inode)
	return r.NewInode(ctx, newNode, stable), nil, 0, 0
}

// Delete a single file from regular file node
func (n *S3Node) Unlink(ctx context.Context, name string) syscall.Errno {
	entry, exists := n.file.Entries[name]
	if !exists {
		return syscall.ENOENT
	}
	rootNode := n.Root().Operations().(*S3Root)
	if err := rootNode.client.DeleteObject(ctx, entry.Key); err != nil {
		fmt.Printf("DEBUG: DeleteObject error: %v\n", err)
		return syscall.EIO
	}
	path := "/" + n.Path(nil) + "/" + name // Double / ?
	if err := rootNode.tree.Delete(path); err != nil {
		return syscall.ENOENT
	}
	return 0
}

// Delete a single file from root node
func (r *S3Root) Unlink(ctx context.Context, name string) syscall.Errno {
	rootEntry, _ := r.tree.GetFile("/")
	entry, exists := rootEntry.Entries[name]
	if !exists {
		return syscall.ENOENT
	}
	if err := r.client.DeleteObject(ctx, entry.Key); err != nil {
		fmt.Printf("DEBUG: DeleteObject error: %v\n", err)
		return syscall.EIO
	}
	if err := r.tree.Delete("/" + name); err != nil {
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
	if n.file.IsDir {
		return 0, syscall.EISDIR
	}

	root, ok := n.Root().Operations().(*S3Root)
	if !ok || root == nil || root.cache == nil {
		fmt.Printf("ERROR: cache manager is not initialized for Write\n")
		return 0, syscall.EIO
	}

	nWritten, err := root.cache.WriteAt(ctx, n.file.Key, &n.file.Size, data, off)
	if err != nil {
		fmt.Printf("ERROR: cache WriteAt failed: key=%q off=%d err=%v\n", n.file.Key, off, err)
		return 0, syscall.EIO
	}
	return uint32(nWritten), 0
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

	root, ok := n.Root().Operations().(*S3Root)
	if !ok || root == nil || root.cache == nil {
		fmt.Printf("ERROR: cache manager is not initialized for Flush\n")
		return syscall.EIO
	}

	if err := root.cache.FlushFile(ctx, n.file.Key, n.file.Size); err != nil {
		fmt.Printf("ERROR: FlushFile failed: key=%q err=%v\n", n.file.Key, err)
		return syscall.EIO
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

	root, ok := n.Root().Operations().(*S3Root)
	if !ok || root == nil || root.cache == nil {
		fmt.Printf("ERROR: cache manager is not initialized for Release\n")
		return syscall.EIO
	}

	if err := root.cache.FlushFile(ctx, n.file.Key, n.file.Size); err != nil {
		fmt.Printf("ERROR: Release flush failed: key=%q err=%v\n", n.file.Key, err)
		return syscall.EIO
	}

	// No-op for now:
	// - Open/Create return nil file handle
	// - Read/Write operate through cache manager directly by key
	// - Flush is responsible for write-back
	// - Release is responsible for cleaning up cache if needed
	return 0
}

// Fsync is called when fsync() is called on a file.
//  It should flush all dirty data to the underlying storage.
var _ fs.NodeFsyncer = (*S3Node)(nil)

func (n *S3Node) Fsync(ctx context.Context, f fs.FileHandle, flags uint32) syscall.Errno {
	if n.file == nil {
		fmt.Printf("ERROR: Fsync called with nil metadata entry\n")
		return syscall.EIO
	}
	if n.file.IsDir {
		return syscall.EISDIR
	}

	root, ok := n.Root().Operations().(*S3Root)
	if !ok || root == nil || root.cache == nil {
		fmt.Printf("ERROR: cache manager is not initialized for Fsync\n")
		return syscall.EIO
	}

	if err := root.cache.FlushFile(ctx, n.file.Key, n.file.Size); err != nil {
		fmt.Printf("ERROR: Fsync FlushFile failed: key=%q err=%v\n", n.file.Key, err)
		return syscall.EIO
	}
	return 0
}
