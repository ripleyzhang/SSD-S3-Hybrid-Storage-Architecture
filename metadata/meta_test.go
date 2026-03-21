package metadata

import (
	"testing"

	"gitlab.oit.duke.edu/cy240/ece566-project/storage"
)

func testObjects() []storage.S3Object {
	return []storage.S3Object{
		{Key: "a/b/test.txt", Size: 6},
		{Key: "a/c/test.txt", Size: 6},
	}
}

func buildTestTree() *MetaTree {
	tree := NewMetaTree()
	tree.BuildTree(testObjects())
	return tree
}

func TestBuildTree_Root(t *testing.T) {
	tree := buildTestTree()

	root, err := tree.GetFile("/")
	if err != nil {
		t.Fatalf("GetFile(/): %v", err)
	}
	if !root.IsDir {
		t.Error("root should be a directory")
	}
	if root.Inode != 1 {
		t.Errorf("root inode should be 1, got %d", root.Inode)
	}
}

func TestBuildTree_DirsCreated(t *testing.T) {
	tree := buildTestTree()

	node, err := tree.GetFile("a")
	if err != nil {
		t.Fatalf("GetFile(a): %v", err)
	}
	if !node.IsDir {
		t.Error("a should be a directory")
	}

	node, err = tree.GetFile("a/b")
	if err != nil {
		t.Fatalf("GetFile(a/b): %v", err)
	}
	if !node.IsDir {
		t.Error("a/b should be a directory")
	}
}

func TestBuildTree_FileNode(t *testing.T) {
	tree := buildTestTree()

	node, err := tree.GetFile("a/b/test.txt")
	if err != nil {
		t.Fatalf("GetFile(a/b/test.txt): %v", err)
	}
	if node.IsDir {
		t.Error("test.txt should be a file")
	}
	if node.Size != 6 {
		t.Errorf("expected size 6, got %d", node.Size)
	}
	if node.Key != "a/b/test.txt" {
		t.Errorf("expected Key a/b/test.txt, got %s", node.Key)
	}
}

func TestGetFile_NotFound(t *testing.T) {
	tree := buildTestTree()

	_, err := tree.GetFile("does/not/exist")
	if err == nil {
		t.Error("expected error for nonexistent path, got nil")
	}
}

func TestListFiles_Root(t *testing.T) {
	tree := buildTestTree()

	children, err := tree.ListFiles("/")
	if err != nil {
		t.Fatalf("ListFiles(/): %v", err)
	}
	if len(children) != 1 {
		t.Errorf("expected 1 child under root, got %d", len(children))
	}
	if children[0].FileName != "a" {
		t.Errorf("expected child name 'a', got %s", children[0].FileName)
	}
}

// Test that ListFiles returns correct children for a directory
func TestListFiles_Dir(t *testing.T) {
	tree := buildTestTree()

	children, err := tree.ListFiles("a")
	if err != nil {
		t.Fatalf("ListFiles(a): %v", err)
	}
	if len(children) != 2 {
		t.Errorf("expected 2 children under a, got %d", len(children))
	}
}

// Test that ListFiles returns error when called on a file
func TestListFiles_OnFile(t *testing.T) {
	tree := buildTestTree()

	_, err := tree.ListFiles("a/b/test.txt")
	if err == nil {
		t.Error("expected error when calling ListFiles on a file")
	}
}

// Test that all inodes are unique
func TestInode_Unique(t *testing.T) {
	tree := buildTestTree()

	inodes := map[uint64]bool{}
	var check func(f *File)
	check = func(f *File) {
		if inodes[f.Inode] {
			t.Errorf("duplicate inode %d for node %s", f.Inode, f.FileName)
		}
		inodes[f.Inode] = true
		for _, child := range f.Files {
			check(child)
		}
	}
	check(tree.root)
}
