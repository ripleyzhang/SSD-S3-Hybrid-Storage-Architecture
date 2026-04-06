package metadata

import (
	"fmt"
	"strings"
	"sync"

	"gitlab.oit.duke.edu/cy240/ece566-project/storage"
)

const ChunkSize = 4 * 1024 * 1024

// MetaOpr is the interface that the fuse layer depends on.
type MetaOpr interface {
	GetFile(path string) (*Entry, error)
	ListFiles(path string) ([]*Entry, error)
}

// MetaTree holds the entire filesystem tree in memory.
// It is built once at mount time from S3 object listings.
type MetaTree struct {
	mutex     sync.RWMutex
	root      *Entry
	nextInode uint64
}

// UpdateAttrs hold the attributes to be changed of a file node
type UpdateAttrs struct {
	Size *int64
}

func NewMetaTree() *MetaTree {
	root := newDirectory(1, "", nil)
	root.Parent = root
	return &MetaTree{
		root:      root,
		nextInode: 2, // inode 1 is reserved for root
	}
}

// Allocate and returns a new inode number.
func (tree *MetaTree) newInode() uint64 {
	num := tree.nextInode
	tree.nextInode++
	return num
}

// BuildTree constructs the in-memory tree structure from a flat list of S3 objects.
func (tree *MetaTree) BuildTree(objects []storage.S3Object) {
	tree.mutex.Lock()
	defer tree.mutex.Unlock()

	for _, obj := range objects {
		dirs := strings.Split(strings.Trim(obj.Key, "/"), "/")
		if len(dirs) < 3 {
			continue
		}
		cur_dir := tree.root
		for _, dir := range dirs[:len(dirs)-2] {
			if dir == "" {
				continue
			}
			next_dir, exists := cur_dir.Entries[dir]
			if !exists {
				next_dir = newDirectory(tree.newInode(), dir, cur_dir)
				cur_dir.Entries[dir] = next_dir
			}
			cur_dir = next_dir
		}
		fileName := dirs[len(dirs)-2]
		file, exists := cur_dir.Entries[fileName]
		if !exists {
			file = newFile(tree.newInode(), fileName, cur_dir)
			cur_dir.Entries[fileName] = file
		}
		var chunkIndex int
		var timestamp int64
		fmt.Sscanf(dirs[len(dirs)-1], "%d", &timestamp)
		fmt.Sscanf(dirs[len(dirs)-2], "%d", &chunkIndex)
		existingChunk, chunkExists := file.Chunks[chunkIndex]
		if !chunkExists || timestamp > existingChunk.Timestamp {
			new_chunk := newChunk(chunkIndex, obj.Key, obj.Size)
			new_chunk.Timestamp = timestamp
			file.Chunks[chunkIndex] = new_chunk
		}
	}
	tree.recalculateSize(tree.root)
}

func (tree *MetaTree) recalculateSize(node *Entry) {
	if !node.IsDir {
		var maxOffset int64 = 0
		for idx, chunk := range node.Chunks {
			offset := int64(idx)*int64(ChunkSize) + chunk.Size
			if offset > maxOffset {
				maxOffset = offset
			}
		}
		node.Size = maxOffset
		return
	}
	for _, child := range node.Entries {
		tree.recalculateSize(child)
	}
}

// Lookup a specific file with the given path.
// "" or "/" for the root directory.
// Returns an error if the path does not exist.
func (tree *MetaTree) GetFile(path string) (*Entry, error) {
	tree.mutex.RLock()
	defer tree.mutex.RUnlock()

	if path == "" || path == "/" {
		return tree.root, nil
	}

	dirs := strings.Split(strings.Trim(path, "/"), "/")
	cur_dir := tree.root
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		next_dir, exists := cur_dir.Entries[dir]
		if !exists {
			return nil, fmt.Errorf("path does not exist: %s", path)
		}
		cur_dir = next_dir
	}
	return cur_dir, nil
}

// List all files in the given directory.
// Returns an error if the path does not exist.
func (tree *MetaTree) ListFiles(path string) ([]*Entry, error) {
	target, err := tree.GetFile(path)
	if err != nil {
		return nil, err
	}
	if !target.IsDir {
		return nil, fmt.Errorf("%s is not a directory", path)
	}

	tree.mutex.RLock()
	defer tree.mutex.RUnlock()

	ans := make([]*Entry, 0, len(target.Entries))
	for _, f := range target.Entries {
		ans = append(ans, f)
	}
	ans = append(ans, &Entry{FileName: ".", IsDir: true, Inode: target.Inode})
	ans = append(ans, &Entry{FileName: "..", IsDir: true, Inode: target.Parent.Inode})
	return ans, nil
}

// Returns chunk with index i of the file
func (e *Entry) GetChunk(index int) (*Chunk, error) {
	chunk, exists := e.Chunks[index]
	if !exists {
		return nil, fmt.Errorf("chunk %d not found", index)
	}
	return chunk, nil
}
