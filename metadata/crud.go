// split a path into parent path and current node
func splitPath(path string) (string, string, error) {
	path = strings.TrimSpace(path)
	if path == "" || path == "/" {
		return "", "", fmt.Errorf("invalid path: %s", path)
	}

	clean := strings.Trim(path, "/")
	parts := strings.Split(clean, "/")
	name := parts[len(parts)-1]
	if name == "" {
		return "", "", fmt.Errorf("invalid path: %s", path)
	}

	if len(parts) == 1 {
		return "/", name, nil
	}
	return "/" + strings.Join(parts[:len(parts)-1], "/"), name, nil
}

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

func (tree *MetaTree) GetFile(path string) (*File, error) {
	tree.mutex.RLock()
	defer tree.mutex.RUnlock()
	return tree.lookupUnlocked(path)
}

// Lookup(path)
func (tree *MetaTree) Lookup(path string) (*File, error) {
	return tree.GetFile(path)
}

// Insert(path)
func (tree *MetaTree) InsertDir(path string) (*File, error) {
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

	node := newDirectory(tree.newInode(), name, parent)
	parent.Files[name] = node
	return node, nil
}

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

	node := newFile(tree.newInode(), name, key, size, parent)
	parent.Files[name] = node
	return node, nil
}

// delete(path)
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

// update(path)
type UpdateAttrs struct {
	Size *int64
	Key  *string
}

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