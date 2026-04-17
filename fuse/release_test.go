package fuse

import (
	"context"
	"testing"

	"gitlab.oit.duke.edu/cy240/ece566-project/cache"
	"gitlab.oit.duke.edu/cy240/ece566-project/metadata"
)

type fakeStore struct {
	objects map[string][]byte
}

func (f *fakeStore) ReadInRange(ctx context.Context, key string, start, end int64) ([]byte, error) {
	data, ok := f.objects[key]
	if !ok {
		return nil, nil
	}
	if start >= int64(len(data)) {
		return []byte{}, nil
	}
	if end > int64(len(data)) {
		end = int64(len(data))
	}
	return data[start:end], nil
}

func (f *fakeStore) PutObject(ctx context.Context, key string, data []byte) error {
	if f.objects == nil {
		f.objects = make(map[string][]byte)
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	f.objects[key] = cp
	return nil
}

func TestWriteWithoutReleaseDoesNotFlushToStore(t *testing.T) {
	store := &fakeStore{objects: make(map[string][]byte)}
	cacheDir := t.TempDir()

	mgr, err := cache.NewManager(4, cacheDir, store, 1024)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	fileSize := int64(0)
	_, err = mgr.WriteAt(context.Background(), "/foo.txt/0", &fileSize, []byte("ABCD"), 0)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	if _, ok := store.objects["/foo.txt/0"]; ok {
		t.Fatal("object should not be flushed to store before Release")
	}
}

func TestReleaseFlushesDirtyDataToStore(t *testing.T) {
	store := &fakeStore{objects: make(map[string][]byte)}
	cacheDir := t.TempDir()

	mgr, err := cache.NewManager(4, cacheDir, store, 1024)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	fileSize := int64(0)
	_, err = mgr.WriteAt(context.Background(), "/foo.txt/0", &fileSize, []byte("ABCD"), 0)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	file := &metadata.Entry{
		FileName: "foo.txt",
		FullPath: "/foo.txt",
		IsDir:    false,
		Chunks: map[int]*metadata.Chunk{
			0: {
				Index: 0,
				S3Key: "/foo.txt/0",
				Size:  fileSize,
			},
		},
		Entries: nil,
	}

	err = flushAllChunksForFile(context.Background(), mgr, file)
	if err != nil {
		t.Fatalf("flushAllChunksForFile failed: %v", err)
	}

	got, ok := store.objects["/foo.txt/0"]
	if !ok {
		t.Fatal("object not flushed to store on Release")
	}
	if string(got) != "ABCD" {
		t.Fatalf("flushed data = %q, want %q", string(got), "ABCD")
	}
}
