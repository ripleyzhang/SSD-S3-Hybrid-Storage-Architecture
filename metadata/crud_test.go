package metadata

import (
	"testing"

	"gitlab.oit.duke.edu/cy240/ece566-project/storage"
)

func TestSplitPath(t *testing.T) {
	tests := []struct {
		path string
		wantParent string
		wantName string
		wantErr bool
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

	_, err := tree.InsertFile("/file.txt", "file.txt", 123)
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
	if node.Size != 123 {
		t.Fatalf("wrong size: got %d, want 123", node.Size)
	}
}

// Delete test
func TestDeleteFile(t *testing.T) {
	tree := NewMetaTree()
	_, err := tree.InsertFile("/file.txt", "file.txt", 123)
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
	_, err := tree.InsertFile("/file.txt", "file.txt", 123)
	if err != nil {
		t.Fatalf("InsertFile failed: %v", err)
	}

	newSize := int64(456)
	newKey := "new-file.txt"
	_, err = tree.Update("/file.txt", UpdateAttrs{
		Size: &newSize,
		Key:  &newKey,
	})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	node, err := tree.GetFile("/file.txt")
	if err != nil {
		t.Fatalf("GetFile failed: %v", err)
	}
	if node.Size != 456 {
		t.Fatalf("wrong size: got %d, want 456", node.Size)
	}
	if node.Key != "new-file.txt" {
		t.Fatalf("wrong key: got %q", node.Key)
	}
}