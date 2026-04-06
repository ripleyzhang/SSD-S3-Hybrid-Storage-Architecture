// split a path into parent path and current node
package metadata

import (
	"fmt"
	"strings"
)

// A helper: split the an absolute path into its parent and the file name
// Returns the parent and the file name
func splitPath(path string) (string, string, error) {
	path = strings.TrimSpace(path) // trim space
	if path == "" || path == "/" {
		return "", "", fmt.Errorf("invalid path: %s", path)
	}

	clean := strings.Trim(path, "/") // trim fore and end '/'
	parts := strings.Split(clean, "/")
	name := parts[len(parts)-1] // cur node name
	if name == "" {
		return "", "", fmt.Errorf("invalid path: %s", path)
	}

	// check if it is at root dir
	if len(parts) == 1 {
		return "/", name, nil
	}
	return "/" + strings.Join(parts[:len(parts)-1], "/"), name, nil
}

// Get a single file or a directory of the given path
// Mutex not implemented
func (tree *MetaTree) lookupUnlocked(path string) (*Entry, error) {
	if path == "" || path == "/" {
		return tree.root, nil
	}

	parts := strings.Split(strings.Trim(path, "/"), "/")
	cur := tree.root
	for _, p := range parts {
		if p == "" {
			continue
		}
		next, ok := cur.Entries[p]
		if !ok {
			return nil, fmt.Errorf("path does not exist: %s", path)
		}
		cur = next
	}
	return cur, nil
}

// Lookup is an alias for GetFile.
func (tree *MetaTree) Lookup(path string) (*Entry, error) {
	return tree.GetFile(path)
}

// InsertDir creates a new directory node at path.
func (tree *MetaTree) InsertDir(path string) (*Entry, error) {
	tree.mutex.Lock()
	defer tree.mutex.Unlock()

	parentPath, name, err := splitPath(path)
	if err != nil {
		return nil, err
	}
	parent, err := tree.lookupUnlocked(parentPath)
	if err != nil {
		return nil, err
	}
	if !parent.IsDir {
		return nil, fmt.Errorf("parent is not a directory: %s", parentPath)
	}
	if _, exists := parent.Entries[name]; exists {
		return nil, fmt.Errorf("path already exists: %s", path)
	}
	node := newDirectory(tree.newInode(), name, parent)
	parent.Entries[name] = node
	return node, nil
}

// InsertFile creates a new file node at path.
func (tree *MetaTree) InsertFile(path string) (*Entry, error) {
	tree.mutex.Lock()
	defer tree.mutex.Unlock()

	parentPath, name, err := splitPath(path)
	if err != nil {
		return nil, err
	}
	parent, err := tree.lookupUnlocked(parentPath)
	if err != nil {
		return nil, err
	}
	if !parent.IsDir {
		return nil, fmt.Errorf("parent is not a directory: %s", parentPath)
	}
	if _, exists := parent.Entries[name]; exists {
		return nil, fmt.Errorf("path already exists: %s", path)
	}
	node := newFile(tree.newInode(), name, parent)
	parent.Entries[name] = node
	return node, nil
}

// Delete removes a file or empty directory at path.
func (tree *MetaTree) Delete(path string) error {
	tree.mutex.Lock()
	defer tree.mutex.Unlock()

	if path == "" || path == "/" {
		return fmt.Errorf("cannot delete root")
	}
	node, err := tree.lookupUnlocked(path)
	if err != nil {
		return err
	}
	if node.IsDir && len(node.Entries) > 0 {
		return fmt.Errorf("directory not empty: %s", path)
	}
	parent := node.Parent
	if parent == nil {
		return fmt.Errorf("node has no parent: %s", path)
	}
	delete(parent.Entries, node.FileName)
	return nil
}

// Update updates metadata attributes of the file at path.
func (tree *MetaTree) Update(path string, attrs UpdateAttrs) (*Entry, error) {
	tree.mutex.Lock()
	defer tree.mutex.Unlock()

	node, err := tree.lookupUnlocked(path)
	if err != nil {
		return nil, err
	}
	if attrs.Size != nil {
		node.Size = *attrs.Size
	}
	return node, nil
}

// AddChunk registers or updates a chunk on the file at path.
// ts is used only for concurrent write ordering; it is not part of the S3 key.
func (tree *MetaTree) AddChunk(path string, index int, s3Key string, size int64, ts int64) error {
	tree.mutex.Lock()
	defer tree.mutex.Unlock()

	node, err := tree.lookupUnlocked(path)
	if err != nil {
		return err
	}
	if node.IsDir {
		return fmt.Errorf("cannot add chunk to a directory")
	}

	// Only update if this write is newer than what we have
	if old, exists := node.Chunks[index]; exists {
		if ts != 0 && ts <= old.Timestamp {
			return nil
		}
	}

	node.Chunks[index] = &Chunk{
		Index:     index,
		S3Key:     s3Key,
		Size:      size,
		Timestamp: ts,
	}

	// Recompute apparent file size from all chunks
	var maxOffset int64
	for idx, chunk := range node.Chunks {
		end := int64(idx)*int64(ChunkSize) + chunk.Size
		if end > maxOffset {
			maxOffset = end
		}
	}
	node.Size = maxOffset
	return nil
}
