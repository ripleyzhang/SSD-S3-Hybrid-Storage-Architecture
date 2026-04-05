package metadata

import (
	"testing"

	"gitlab.oit.duke.edu/cy240/ece566-project/storage"
)

func testObjects() []storage.S3Object {
	return []storage.S3Object{
		{Key: "a/b/test.txt/0", Size: 6},
		{Key: "a/c/test.txt/0", Size: 6},
	}
}

func buildTestTree() *MetaTree {
	tree := NewMetaTree()
	tree.BuildTree(testObjects())
	return tree
}

func TestBuildTree(t *testing.T) {
	tree := buildTestTree()
	// root
	root, err := tree.GetFile("/")
	if err != nil {
		t.Fatalf("GetFile(/): %v", err)
	}
	if !root.IsDir {
		t.Errorf("root should be a directory")
	}
	if root.Inode != 1 {
		t.Errorf("root inode should be 1, got %d", root.Inode)
	}
	// "/a"
	node_a, err := tree.GetFile("a")
	if err != nil {
		t.Fatalf("GetFile(a): %v", err)
	}
	if !node_a.IsDir {
		t.Error("a should be a directory")
	}
	// "a/b"
	node_ab, err := tree.GetFile("a/b")
	if err != nil {
		t.Fatalf("GetFile(a/b): %v", err)
	}
	if !node_ab.IsDir {
		t.Error("a/b should be a directory")
	}
	// "a/c"
	node_ac, err := tree.GetFile("a/c")
	if err != nil {
		t.Fatalf("GetFile(a/c): %v", err)
	}
	if !node_ac.IsDir {
		t.Error("a/c should be a directory")
	}
	// "a/b/test.txt"
	node_abt, err := tree.GetFile("a/b/test.txt")
	if err != nil {
		t.Fatalf("GetFile(a/b/test.txt): %v", err)
	}
	if node_abt.IsDir {
		t.Error("test.txt should be a file")
	}
	if node_abt.Size != 6 {
		t.Errorf("expected size 6, got %d", node_abt.Size)
	}
	chunk0, err := node_abt.GetChunk(0)
	if err != nil {
		t.Fatalf("chunk 0 not found for test.txt: %v", err)
	}

	expectedKey := "a/b/test.txt/0"
	if chunk0.S3Key != expectedKey {
		t.Errorf("expected Chunk Key %s, got %s", expectedKey, chunk0.S3Key)
	}
	// "a/c/test.txt"
	node_act, err := tree.GetFile("a/c/test.txt")
	if err != nil {
		t.Fatalf("GetFile(a/c/test.txt): %v", err)
	}
	if node_act.IsDir {
		t.Error("test.txt should be a file")
	}
	if node_act.Size != 6 {
		t.Errorf("expected size 6, got %d", node_act.Size)
	}
	act_chunk0, err := node_act.GetChunk(0)
	if err != nil {
		t.Fatalf("chunk 0 not found for test.txt: %v", err)
	}
	act_expectedKey := "a/c/test.txt/0"
	if act_chunk0.S3Key != act_expectedKey {
		t.Errorf("expected Chunk Key %s, got %s", act_expectedKey, act_chunk0.S3Key)
	}
}

func TestFileNotFound(t *testing.T) {
	tree := buildTestTree()

	_, err := tree.GetFile("does/not/exist")
	if err == nil {
		t.Error("expected error for nonexistent path, got nil")
	}
}

func TestListFiles_Root(t *testing.T) {
	tree := buildTestTree()

	items, err := tree.ListFiles("/")
	if err != nil {
		t.Fatalf("ListFiles(/): %v", err)
	}
	if len(items) != 3 {
		t.Errorf("expected 3 file under root, got %d", len(items))
	}
	if items[0].FileName != "a" {
		t.Errorf("expected dir name 'a', got %s", items[0].FileName)
	}
}

// Test that ListFiles returns correct contents of 'a/'
func TestListFiles_Dir(t *testing.T) {
	tree := buildTestTree()
	// check access to dir
	items, err := tree.ListFiles("a")
	if err != nil {
		t.Fatalf("ListFiles(a): %v", err)
	}
	// check contents of dir
	if len(items) != 4 {
		t.Errorf("expected 4 items under a, got %d", len(items))
	}
	names := map[string]bool{}
	for _, item := range items {
		names[item.FileName] = true
	}
	if !names["b"] {
		t.Error("expected 'b' under a")
	}
	if !names["c"] {
		t.Error("expected 'c' under a")
	}
}

// Test that ListFiles returns error when called on a file
func TestListFiles_File(t *testing.T) {
	tree := buildTestTree()
	_, err := tree.ListFiles("a/b/test.txt")
	if err == nil {
		t.Error("expected error when calling ListFiles on a file")
	}
}

func TestListFiles_dot(t *testing.T) {
	tree := buildTestTree()
	nodeA, err := tree.GetFile("a")
	if err != nil {
		t.Fatalf("GetFile(a): %v", err)
	}

	nodeB, err := tree.GetFile("a/b")
	if err != nil {
		t.Fatalf("GetFile(a/b): %v", err)
	}

	items, err := tree.ListFiles("a/b")
	if err != nil {
		t.Fatalf("ListFiles(a/b): %v", err)
	}

	names := map[string]bool{}
	for _, item := range items {
		names[item.FileName] = true
	}
	if !names["."] {
		t.Error("expected '.' in ListFiles result")
	}
	if !names[".."] {
		t.Error("expected '..' in ListFiles result")
	}
	for _, item := range items {
		if item.FileName == "." {
			if item.Inode != nodeB.Inode {
				t.Errorf("expected .. inode %d (a's inode), got %d", nodeB.Inode, item.Inode)
			}
			continue
		}
		if item.FileName == ".." {
			if item.Inode != nodeA.Inode {
				t.Errorf("expected .. inode %d (a's inode), got %d", nodeA.Inode, item.Inode)
			}
			return
		}
	}
	nodeFile, err := tree.GetFile("a/b/test.txt")
	if err != nil {
		t.Fatalf("GetFile(a/b/test.txt): %v", err)
	}
	if nodeFile.Parent.Inode != nodeB.Inode {
		t.Errorf("expected file's parent inode to be %d (a/b), got %d", nodeB.Inode, nodeFile.Parent.Inode)
	}
}
