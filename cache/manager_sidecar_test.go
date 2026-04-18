package cache

import (
	"context"
	"os"
	"testing"
)

func TestPutEntryCreatesSidecar(t *testing.T) {
	cacheDir := t.TempDir()
	m, err := NewManager(4, cacheDir, &fakeStore{}, 1024)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer m.Close()

	key := BlockKey{FileKey: "/foo.txt/0", BlockIndex: 0}
	e := &Entry{
		Key:            key,
		SSDPath:        blockFilePath(cacheDir, key),
		Size:           4,
		Dirty:          false,
		LastAccessUnix: 111,
	}

	m.putEntry(e)

	if _, err := os.Stat(blockMetaPath(cacheDir, key)); err != nil {
		t.Fatalf("sidecar not created: %v", err)
	}
}

func TestGetEntryUpdatesLastAccess(t *testing.T) {
	cacheDir := t.TempDir()
	m, err := NewManager(4, cacheDir, &fakeStore{}, 1024)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer m.Close()

	key := BlockKey{FileKey: "/foo.txt/0", BlockIndex: 0}
	e := &Entry{
		Key:            key,
		SSDPath:        blockFilePath(cacheDir, key),
		Size:           4,
		Dirty:          false,
		LastAccessUnix: 1,
	}

	m.putEntry(e)

	old := e.LastAccessUnix
	_, ok := m.getEntry(key)
	if !ok {
		t.Fatal("getEntry should hit")
	}

	if e.LastAccessUnix <= old {
		t.Fatalf("LastAccessUnix not updated: old=%d new=%d", old, e.LastAccessUnix)
	}

	meta, err := readSidecar(blockMetaPath(cacheDir, key))
	if err != nil {
		t.Fatalf("readSidecar failed: %v", err)
	}
	if meta.LastAccessUnix != e.LastAccessUnix {
		t.Fatalf("persisted last_access = %d, want %d", meta.LastAccessUnix, e.LastAccessUnix)
	}
}

func TestWriteAtMarksDirtyAndPersists(t *testing.T) {
	cacheDir := t.TempDir()
	m, err := NewManager(4, cacheDir, &fakeStore{}, 1024)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer m.Close()

	ctx := context.Background()
	fileSize := int64(0)

	n, err := m.WriteAt(ctx, "/foo.txt/0", &fileSize, []byte("XY"), 0)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}
	if n != 2 {
		t.Fatalf("WriteAt wrote %d bytes, want 2", n)
	}

	key := BlockKey{FileKey: "/foo.txt/0", BlockIndex: 0}
	e, ok := m.getEntry(key)
	if !ok {
		t.Fatal("entry not found after WriteAt")
	}
	if !e.Dirty {
		t.Fatal("entry should be dirty after WriteAt")
	}

	meta, err := readSidecar(blockMetaPath(cacheDir, key))
	if err != nil {
		t.Fatalf("readSidecar failed: %v", err)
	}
	if !meta.Dirty {
		t.Fatal("sidecar dirty should be true after WriteAt")
	}
}

func TestWriteAtPersistsDirtyBeforeFlush(t *testing.T) {
	cacheDir := t.TempDir()

	store := &fakeStore{
		objects: map[string][]byte{
			"file1": []byte("abcd"),
		},
	}

	m, err := NewManager(4, cacheDir, store, 1024)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer m.Close()

	fileSize := int64(4)
	_, err = m.WriteAt(context.Background(), "file1", &fileSize, []byte("XY"), 0)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	key := BlockKey{FileKey: "file1", BlockIndex: 0}
	meta, err := readSidecar(blockMetaPath(cacheDir, key))
	if err != nil {
		t.Fatalf("readSidecar failed: %v", err)
	}

	if !meta.Dirty {
		t.Fatalf("expected dirty=true right after WriteAt, got false")
	}
}

func TestWriteThenFlushChangesDirtyTrueToFalse(t *testing.T) {
	cacheDir := t.TempDir()

	store := &fakeStore{
		objects: map[string][]byte{
			"file1": []byte("abcd"),
		},
	}

	m, err := NewManager(4, cacheDir, store, 1024)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer m.Close()

	ctx := context.Background()
	fileSize := int64(4)

	_, err = m.WriteAt(ctx, "file1", &fileSize, []byte("XY"), 0)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	key := BlockKey{FileKey: "file1", BlockIndex: 0}

	meta1, err := readSidecar(blockMetaPath(cacheDir, key))
	if err != nil {
		t.Fatalf("readSidecar after write failed: %v", err)
	}
	if !meta1.Dirty {
		t.Fatalf("after WriteAt: expected dirty=true, got false")
	}

	if err := m.FlushFile(ctx, "file1", fileSize); err != nil {
		t.Fatalf("FlushFile failed: %v", err)
	}

	meta2, err := readSidecar(blockMetaPath(cacheDir, key))
	if err != nil {
		t.Fatalf("readSidecar after flush failed: %v", err)
	}
	if meta2.Dirty {
		t.Fatalf("after FlushFile: expected dirty=false, got true")
	}
}

func TestFlushFileClearsDirtyAndPersists(t *testing.T) {
	cacheDir := t.TempDir()
	store := newFakeStore()

	m, err := NewManager(4, cacheDir, store, 1024)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer m.Close()

	ctx := context.Background()
	fileSize := int64(0)

	_, err = m.WriteAt(ctx, "/foo.txt/0", &fileSize, []byte("ABCD"), 0)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	err = m.FlushFile(ctx, "/foo.txt/0", fileSize)
	if err != nil {
		t.Fatalf("FlushFile failed: %v", err)
	}

	key := BlockKey{FileKey: "/foo.txt/0", BlockIndex: 0}
	e, ok := m.getEntry(key)
	if !ok {
		t.Fatal("entry not found after FlushFile")
	}
	if e.Dirty {
		t.Fatal("entry should be clean after FlushFile")
	}

	meta, err := readSidecar(blockMetaPath(cacheDir, key))
	if err != nil {
		t.Fatalf("readSidecar failed: %v", err)
	}
	if meta.Dirty {
		t.Fatal("sidecar dirty should be false after FlushFile")
	}
}

func TestRemoveEntryDeletesSidecar(t *testing.T) {
	cacheDir := t.TempDir()
	m, err := NewManager(4, cacheDir, &fakeStore{}, 1024)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer m.Close()

	key := BlockKey{FileKey: "/foo.txt/0", BlockIndex: 0}
	e := &Entry{
		Key:            key,
		SSDPath:        blockFilePath(cacheDir, key),
		Size:           4,
		Dirty:          false,
		LastAccessUnix: 123,
	}

	if err := os.WriteFile(e.SSDPath, []byte("ABCD"), 0o644); err != nil {
		t.Fatalf("failed to create block file: %v", err)
	}
	m.putEntry(e)

	if _, err := os.Stat(blockMetaPath(cacheDir, key)); err != nil {
		t.Fatalf("sidecar should exist before removal: %v", err)
	}

	m.mu.Lock()
	m.removeEntryLocked(e)
	m.mu.Unlock()

	if _, err := os.Stat(blockMetaPath(cacheDir, key)); !os.IsNotExist(err) {
		t.Fatalf("sidecar still exists after remove, err=%v", err)
	}
}