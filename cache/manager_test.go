package cache

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type fakeStore struct {
	mu        sync.Mutex
	objects   map[string][]byte
	readCalls int
	putCalls  int
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		objects: make(map[string][]byte),
	}
}

func (f *fakeStore) ReadInRange(ctx context.Context, key string, start, end int64) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.readCalls++

	data, ok := f.objects[key]
	if !ok {
		return nil, errors.New("object not found")
	}
	if start > int64(len(data)) {
		return []byte{}, nil
	}
	if end > int64(len(data)) {
		end = int64(len(data))
	}
	if start > end {
		return nil, errors.New("invalid range")
	}

	out := make([]byte, end-start)
	copy(out, data[start:end])
	return out, nil
}

func (f *fakeStore) PutObject(ctx context.Context, key string, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.putCalls++
	buf := make([]byte, len(data))
	copy(buf, data)
	f.objects[key] = buf
	return nil
}

func newTestManager(t *testing.T, blockSize int64) (*Manager, *fakeStore, string) {
	t.Helper()

	store := newFakeStore()
	cacheDir := t.TempDir()

	m, err := NewManager(blockSize, cacheDir, store, 1<<60)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	return m, store, cacheDir
}

func TestGetBlock_MissLoadsFromStore(t *testing.T) {
	ctx := context.Background()
	m, store, cacheDir := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefghij") // 10 bytes

	entry, err := m.GetBlock(ctx, "file1", 1, int64(len(store.objects["file1"])))
	if err != nil {
		t.Fatalf("GetBlock failed: %v", err)
	}

	if entry == nil {
		t.Fatal("expected non-nil entry")
	}
	if entry.Size != 4 {
		t.Fatalf("expected block size 4, got %d", entry.Size)
	}
	if store.readCalls != 1 {
		t.Fatalf("expected 1 store read, got %d", store.readCalls)
	}

	if entry.SSDPath == "" {
		t.Fatal("expected SSDPath to be set")
	}
	if filepath.Dir(entry.SSDPath) != cacheDir {
		t.Fatalf("expected block file under cacheDir, got %s", entry.SSDPath)
	}
}

func TestGetBlock_HitDoesNotReloadFromStore(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefghij")

	_, err := m.GetBlock(ctx, "file1", 0, 10)
	if err != nil {
		t.Fatalf("first GetBlock failed: %v", err)
	}
	_, err = m.GetBlock(ctx, "file1", 0, 10)
	if err != nil {
		t.Fatalf("second GetBlock failed: %v", err)
	}

	if store.readCalls != 1 {
		t.Fatalf("expected only 1 store read, got %d", store.readCalls)
	}
}

func TestReadAt_SingleBlock(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefghij")

	buf := make([]byte, 3)
	n, err := m.ReadAt(ctx, "file1", 10, buf, 1)
	if err != nil && err.Error() == "EOF" {
		t.Fatalf("unexpected EOF")
	}
	if n != 3 {
		t.Fatalf("expected n=3, got %d", n)
	}
	if string(buf[:n]) != "bcd" {
		t.Fatalf("expected bcd, got %q", string(buf[:n]))
	}
}
func TestReadAt_CrossBlocks(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefghij")

	buf := make([]byte, 6)
	n, err := m.ReadAt(ctx, "file1", 10, buf, 2)
	if err != nil && err.Error() == "EOF" {
		t.Fatalf("unexpected EOF")
	}
	if n != 6 {
		t.Fatalf("expected n=6, got %d", n)
	}
	if string(buf[:n]) != "cdefgh" {
		t.Fatalf("expected cdefgh, got %q", string(buf[:n]))
	}
}

func TestReadAt_EOF(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abc")

	buf := make([]byte, 5)
	n, err := m.ReadAt(ctx, "file1", 3, buf, 3)

	if n != 0 {
		t.Fatalf("expected n=0 at EOF, got %d", n)
	}
	if err == nil {
		t.Fatal("expected EOF error")
	}
}

func TestWriteAt_SingleBlockMarksDirty(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefgh")
	fileSize := int64(8)

	n, err := m.WriteAt(ctx, "file1", &fileSize, []byte("ZZ"), 2)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}
	if n != 2 {
		t.Fatalf("expected n=2, got %d", n)
	}
	if fileSize != 8 {
		t.Fatalf("expected fileSize to remain 8, got %d", fileSize)
	}

	entry, ok := m.getEntry(BlockKey{FileKey: "file1", BlockIndex: 0})
	if !ok {
		t.Fatal("expected block 0 to be cached")
	}
	if !entry.Dirty {
		t.Fatal("expected entry to be dirty")
	}
}

func TestWriteAt_CrossBlocks(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefgh")
	fileSize := int64(8)

	_, err := m.WriteAt(ctx, "file1", &fileSize, []byte("XYZ12"), 3)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	buf := make([]byte, 8)
	n, err := m.ReadAt(ctx, "file1", fileSize, buf, 0)
	if err != nil && n != 8 {
		t.Fatalf("ReadAt after write failed: n=%d err=%v", n, err)
	}
	if string(buf[:n]) != "abcXYZ12" {
		t.Fatalf("expected abcXYZ12, got %q", string(buf[:n]))
	}
}

func TestWriteAt_ExtendsFileSize(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcd")
	fileSize := int64(4)

	_, err := m.WriteAt(ctx, "file1", &fileSize, []byte("XYZ"), 4)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	if fileSize != 7 {
		t.Fatalf("expected fileSize=7, got %d", fileSize)
	}

	buf := make([]byte, 7)
	n, err := m.ReadAt(ctx, "file1", fileSize, buf, 0)
	if err != nil && n != 7 {
		t.Fatalf("ReadAt failed: n=%d err=%v", n, err)
	}
	if string(buf[:n]) != "abcdXYZ" {
		t.Fatalf("expected abcdXYZ, got %q", string(buf[:n]))
	}
}

func TestFlushFile_WritesBackAndClearsDirty(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefgh")
	fileSize := int64(8)

	_, err := m.WriteAt(ctx, "file1", &fileSize, []byte("ZZ"), 2)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	err = m.FlushFile(ctx, "file1", fileSize)
	if err != nil {
		t.Fatalf("FlushFile failed: %v", err)
	}

	got := string(store.objects["file1"])
	if got != "abZZefgh" {
		t.Fatalf("expected store object abZZefgh, got %q", got)
	}

	entry, ok := m.getEntry(BlockKey{FileKey: "file1", BlockIndex: 0})
	if !ok {
		t.Fatal("expected cached block 0")
	}
	if entry.Dirty {
		t.Fatal("expected entry dirty=false after flush")
	}

	if store.putCalls != 1 {
		t.Fatalf("expected 1 put call, got %d", store.putCalls)
	}
}

func TestFlushFile_CrossBlockWriteBack(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefgh")
	fileSize := int64(8)

	_, err := m.WriteAt(ctx, "file1", &fileSize, []byte("XYZ12"), 3)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	err = m.FlushFile(ctx, "file1", fileSize)
	if err != nil {
		t.Fatalf("FlushFile failed: %v", err)
	}

	got := string(store.objects["file1"])
	if got != "abcXYZ12" {
		t.Fatalf("expected abcXYZ12, got %q", got)
	}
}

func TestWriteAt_CreatesLocalBlockFiles(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefgh")
	fileSize := int64(8)

	_, err := m.WriteAt(ctx, "file1", &fileSize, []byte("XYZ12"), 3)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	e0, ok := m.getEntry(BlockKey{FileKey: "file1", BlockIndex: 0})
	if !ok {
		t.Fatal("expected block 0")
	}
	e1, ok := m.getEntry(BlockKey{FileKey: "file1", BlockIndex: 1})
	if !ok {
		t.Fatal("expected block 1")
	}

	if _, err := os.Stat(e0.SSDPath); err != nil {
		t.Fatalf("expected block0 file to exist: %v", err)
	}
	if _, err := os.Stat(e1.SSDPath); err != nil {
		t.Fatalf("expected block1 file to exist: %v", err)
	}
}

func TestLRU_EvictsLeastRecentlyUsed(t *testing.T) {
	ctx := context.Background()

	store := newFakeStore()
	store.objects["file1"] = []byte("abcdefghijkl") // 12 bytes, 3 blocks of size 4

	cacheDir := t.TempDir()
	m, err := NewManager(4, cacheDir, store, 8) // allow 2 blocks
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	// Cache block 0 and 1
	if _, err := m.GetBlock(ctx, "file1", 0, 12); err != nil {
		t.Fatalf("GetBlock(0) failed: %v", err)
	}
	if _, err := m.GetBlock(ctx, "file1", 1, 12); err != nil {
		t.Fatalf("GetBlock(1) failed: %v", err)
	}

	// Touch block 0 so block 1 becomes LRU
	if _, err := m.GetBlock(ctx, "file1", 0, 12); err != nil {
		t.Fatalf("GetBlock(0) failed: %v", err)
	}

	// Loading block 2 should evict block 1 (LRU)
	if _, err := m.GetBlock(ctx, "file1", 2, 12); err != nil {
		t.Fatalf("GetBlock(2) failed: %v", err)
	}

	if _, ok := m.getEntry(BlockKey{FileKey: "file1", BlockIndex: 1}); ok {
		t.Fatalf("expected block 1 to be evicted")
	}
	if _, ok := m.getEntry(BlockKey{FileKey: "file1", BlockIndex: 0}); !ok {
		t.Fatalf("expected block 0 to remain cached")
	}
	if _, ok := m.getEntry(BlockKey{FileKey: "file1", BlockIndex: 2}); !ok {
		t.Fatalf("expected block 2 to be cached")
	}
}

func TestLRU_EvictDirtyFlushesWriteBack(t *testing.T) {
	ctx := context.Background()

	store := newFakeStore()
	store.objects["file1"] = []byte("abcdefgh") // 8 bytes, 2 blocks of size 4

	cacheDir := t.TempDir()
	m, err := NewManager(4, cacheDir, store, 4) // allow only 1 block
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}

	fileSize := int64(8)
	if _, err := m.WriteAt(ctx, "file1", &fileSize, []byte("ZZ"), 2); err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	// Bring in another block to exceed capacity and force eviction of dirty block 0.
	if _, err := m.GetBlock(ctx, "file1", 1, fileSize); err != nil {
		t.Fatalf("GetBlock(1) failed: %v", err)
	}

	// Dirty data should have been flushed back before eviction.
	if got := string(store.objects["file1"]); got != "abZZefgh" {
		t.Fatalf("expected store object abZZefgh, got %q", got)
	}
}
