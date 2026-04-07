package metadata

import (
	"testing"
)

func TestSplitPath(t *testing.T) {
	tests := []struct {
		path       string
		wantParent string
		wantName   string
		wantErr    bool
	}{
		{"/a/b/c.txt", "/a/b", "c.txt", false},
		{"a/b/c.txt", "/a/b", "c.txt", false},
		{"/foo", "/", "foo", false},
		{"/", "", "", true},
		{"", "", "", true},
	}

	for _, tt := range tests {
		parent, name, err := splitPath(tt.path)
		if tt.wantErr {
			if err == nil {
				t.Fatalf("splitPath(%q): expected error, got nil", tt.path)
			}
			continue
		}
		if err != nil {
			t.Fatalf("splitPath(%q): unexpected error: %v", tt.path, err)
		}
		if parent != tt.wantParent || name != tt.wantName {
			t.Fatalf("splitPath(%q): got (%q, %q), want (%q, %q)", tt.path, parent, name, tt.wantParent, tt.wantName)
		}
	}
}

// Insert Directory testing
func TestInsertDir(t *testing.T) {
	tree := NewMetaTree()

	_, err := tree.InsertDir("/newdir")
	if err != nil {
		t.Fatalf("InsertDir failed: %v", err)
	}

	node, err := tree.GetFile("/newdir")
	if err != nil {
		t.Fatalf("GetFile(/newdir) failed: %v", err)
	}
	if !node.IsDir {
		t.Fatalf("/newdir should be a directory")
	}
}

// InsertFile test
func TestInsertFile(t *testing.T) {
	tree := NewMetaTree()

	_, err := tree.InsertFile("/file.txt")
	if err != nil {
		t.Fatalf("InsertFile failed: %v", err)
	}

	node, err := tree.GetFile("/file.txt")
	if err != nil {
		t.Fatalf("GetFile(/file.txt) failed: %v", err)
	}
	if node.IsDir {
		t.Fatalf("/file.txt should be a file")
	}
	if node.Size != 0 {
		t.Fatalf("wrong size: got %d, want 123", node.Size)
	}
}

// Delete test
func TestDeleteFile(t *testing.T) {
	tree := NewMetaTree()
	_, err := tree.InsertFile("/file.txt")
	if err != nil {
		t.Fatalf("InsertFile failed: %v", err)
	}

	if err := tree.Delete("/file.txt"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}

	if _, err := tree.GetFile("/file.txt"); err == nil {
		t.Fatalf("expected /file.txt to be deleted")
	}
}

// Update test
func TestUpdateFile(t *testing.T) {
	tree := NewMetaTree()
	_, err := tree.InsertFile("/file.txt")
	if err != nil {
		t.Errorf("expected no error, got %v", err)
	}
	newSize := int64(456)
	_, err = tree.Update("/file.txt", UpdateAttrs{
		Size: &newSize,
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	node, err := tree.GetFile("/file.txt")
	if err != nil {
		t.Fatalf("GetFile failed: %v", err)
	}
	if node.Size != 456 {
		t.Fatalf("wrong size: got %d, expected 456", node.Size)
	}
}

func TestAddChunk(t *testing.T) {
	tree := NewMetaTree()
	_, err := tree.InsertFile("/file.txt")
	if err != nil {
		t.Fatalf("Failed to insert file: %v", err)
	}
	err = tree.AddChunk("/file.txt", 0, "/file.txt/0", 1024, 100)
	if err != nil {
		t.Fatalf("AddChunk failed: %v", err)
	}

	err = tree.AddChunk("/file.txt", 0, "/file.txt/0", 2048, 200)
	if err != nil {
		t.Fatalf("AddChunk (version 2) failed: %v", err)
	}
	err = tree.AddChunk("/file.txt", 1, "/file.txt/1", 1024, 150)
	if err != nil {
		t.Fatalf("AddChunk (chunk 1) failed: %v", err)
	}

	node, _ := tree.GetFile("/file.txt")
	expectedSize := int64(ChunkSize) + 1024
	if node.Size != expectedSize {
		t.Errorf("expected size %d, got %d", expectedSize, node.Size)
	}
	chunk0, exists := node.Chunks[0]
	if !exists {
		t.Fatalf("chunk 0 not found")
	}
	if chunk0.Size != 2048 {
		t.Errorf("chunk 0 size should be 2048 (latest write), got %d", chunk0.Size)
	}
	_ = tree.AddChunk("/file.txt", 0, "/file.txt/0", 9999, 50)
	if node.Chunks[0].Size == 9999 {
		t.Errorf("ERROR: old timestamp overwrote newer version!")
	}
}
