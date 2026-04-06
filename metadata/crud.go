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

// Lookup(path)
func (tree *MetaTree) Lookup(path string) (*Entry, error) {
	return tree.GetFile(path)
}

// Make a directory in the metadata tree
// Throws an error when path already exists or trying to mkdir under a file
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
	if !parent.IsDir { // check parent is a dir
		return nil, fmt.Errorf("parent is not a directory: %s", parentPath)
	}
	if _, exists := parent.Entries[name]; exists {
		return nil, fmt.Errorf("path already exists: %s", path)
	}

	node := newDirectory(tree.newInode(), name, parent)
	parent.Entries[name] = node
	return node, nil
}

// Create and insert a file node into the metadata tree
// path : where to insert into metadata tree
// Throws an error when path already exists or trying to mkfile under a file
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

// Remove a single file or an empty directory from the metadata tree
// Throws an error when the given path is root, or directory is empty, or file not found
func (tree *MetaTree) Delete(path string) error {
	tree.mutex.Lock()
	defer tree.mutex.Unlock()

	if path == "" || path == "/" { // cannot delete root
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

// Update attributes of the given file
// Returns the most-update file node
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
	// TODO: remove chunks if it needs to truncate
	return node, nil
}

// Add chunk with index i into the file in path, update file size of the file entry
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

	if oldChunk, exists := node.Chunks[index]; exists {
		if ts <= oldChunk.Timestamp {
			return nil
		}
	}

	node.Chunks[index] = &Chunk{
		Index:     index,
		S3Key:     s3Key,
		Size:      size,
		Timestamp: ts,
	}

	var maxOffset int64 = 0
	for idx, chunk := range node.Chunks {
		currentChunkEnd := int64(idx)*int64(ChunkSize) + chunk.Size
		if currentChunkEnd > maxOffset {
			maxOffset = currentChunkEnd
		}
	}
	node.Size = maxOffset

	return nil
}
