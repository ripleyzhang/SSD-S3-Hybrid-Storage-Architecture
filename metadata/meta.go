package metadata

import (
	"fmt"
	"strings"
	"sync"

	"gitlab.oit.duke.edu/cy240/ece566-project/storage"
)

const ChunkSize = 4 * 1024 * 1024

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

// Allocate and return a new inode number.
func (tree *MetaTree) newInode() uint64 {
	num := tree.nextInode
	tree.nextInode++
	return num
}

// BuildTree constructs the in-memory tree from a flat list of S3 objects.
//
// S3 key format: {filePath}/{chunkIndex}
// Example:  "docs/notes.txt/0"  "docs/notes.txt/1"  "img/photo.jpg/0"
//
// Keys with fewer than 2 segments are skipped (they are not chunk objects).
func (tree *MetaTree) BuildTree(objects []storage.S3Object) {
	tree.mutex.Lock()
	defer tree.mutex.Unlock()

	for _, obj := range objects {
		// Split into parts: ["docs", "notes.txt", "0"]
		parts := strings.Split(strings.Trim(obj.Key, "/"), "/")
		if len(parts) < 2 {
			// Not a chunk key — skip
			continue
		}

		// Last part is the chunk index, everything before is the file path
		chunkIndexStr := parts[len(parts)-1]
		fileParts := parts[:len(parts)-1]

		var chunkIndex int
		if _, err := fmt.Sscanf(chunkIndexStr, "%d", &chunkIndex); err != nil {
			// Last segment is not a number — not a chunk key, skip
			continue
		}

		// Walk/create directory nodes for all but the last file part
		cur := tree.root
		for _, dir := range fileParts[:len(fileParts)-1] {
			if dir == "" {
				continue
			}
			next, exists := cur.Entries[dir]
			if !exists {
				next = newDirectory(tree.newInode(), dir, cur)
				cur.Entries[dir] = next
			}
			cur = next
		}

		// Create or retrieve the file node
		fileName := fileParts[len(fileParts)-1]
		file, exists := cur.Entries[fileName]
		if !exists {
			file = newFile(tree.newInode(), fileName, cur)
			cur.Entries[fileName] = file
		}

		// Register the chunk (fixed key, no versioning needed)
		if _, alreadyExists := file.Chunks[chunkIndex]; !alreadyExists {
			file.Chunks[chunkIndex] = &Chunk{
				Index:     chunkIndex,
				Version:   1,
				ChunkID:   fmt.Sprintf("%s:%d:v1", file.FullPath, chunkIndex),
				S3Key:     obj.Key,
				Size:      obj.Size,
				Timestamp: 0,
				RefCount:  1,
			}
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

// GetFile looks up a file or directory by absolute path.
// "" or "/" returns the root.
func (tree *MetaTree) GetFile(path string) (*Entry, error) {
	tree.mutex.RLock()
	defer tree.mutex.RUnlock()

	return tree.lookupUnlocked(path)
}

// ListFiles returns all entries in a directory.
func (tree *MetaTree) ListFiles(path string) ([]*Entry, error) {
	tree.mutex.RLock()
	defer tree.mutex.RUnlock()

	target, err := tree.lookupUnlocked(path)
	if err != nil {
		return nil, err
	}
	if !target.IsDir {
		return nil, fmt.Errorf("%s is not a directory", path)
	}

	ans := make([]*Entry, 0, len(target.Entries)+2)
	for _, f := range target.Entries {
		ans = append(ans, f)
	}
	ans = append(ans, &Entry{FileName: ".", IsDir: true, Inode: target.Inode})
	ans = append(ans, &Entry{FileName: "..", IsDir: true, Inode: target.Parent.Inode})
	return ans, nil
}
