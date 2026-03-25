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
func (tree *MetaTree) lookupUnlocked(path string) (*File, error) {
	if path == "" || path == "/" {
		return tree.root, nil
	}

	parts := strings.Split(strings.Trim(path, "/"), "/")
	cur := tree.root
	for _, p := range parts {
		if p == "" {
			continue
		}
		next, ok := cur.Files[p]
		if !ok {
			return nil, fmt.Errorf("path does not exist: %s", path)
		}
		cur = next
	}
	return cur, nil
}

// Lookup(path)
func (tree *MetaTree) Lookup(path string) (*File, error) {
	return tree.GetFile(path)
}

// Make a directory in the metadata tree
// Throws an error when path already exists or trying to mkdir under a file
func (tree *MetaTree) InsertDir(path string) (*File, error) {
	tree.mutex.Lock() // for write 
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
	if _, exists := parent.Files[name]; exists { // check depulicated names
		return nil, fmt.Errorf("path already exists: %s", path)
	}

	node := newDirectory(tree.newInode(), name, parent)
	parent.Files[name] = node // add in tree
	return node, nil
}

// Insert a file node into the metadata tree
// path : where to insert into metadata tree
// key: where to add to the bucket
// Throws an error when path already exists or trying to mkfile under a file
func (tree *MetaTree) InsertFile(path string, key string, size int64) (*File, error) {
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
	if _, exists := parent.Files[name]; exists {
		return nil, fmt.Errorf("path already exists: %s", path)
	}

	node := newFile(tree.newInode(), name, key, size, parent) // key for s3 object key
	parent.Files[name] = node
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

	if node.IsDir && len(node.Files) > 0 {
		return fmt.Errorf("directory not empty: %s", path)
	}

	parent := node.Parent
	if parent == nil {
		return fmt.Errorf("node has no parent: %s", path)
	}

	delete(parent.Files, node.FileName)
	return nil
}

// Update attributes of the given file
// Returns the most-update file node
func (tree *MetaTree) Update(path string, attrs UpdateAttrs) (*File, error) {
	tree.mutex.Lock()
	defer tree.mutex.Unlock()

	node, err := tree.lookupUnlocked(path)
	if err != nil {
		return nil, err
	}

	if attrs.Size != nil {
		node.Size = *attrs.Size
	}
	if attrs.Key != nil {
		node.Key = *attrs.Key
	}
	return node, nil
}
