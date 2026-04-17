package cache

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type fakeStore struct {
	mu        sync.Mutex
	objects   map[string][]byte
	readCalls int
	putCalls  int
}

type blockingStore struct {
	mu         sync.Mutex
	objects    map[string][]byte
	readCalls  int
	putCalls   int
	putStarted chan struct{}
	releasePut chan struct{}
	startOnce  sync.Once
}

func (f *blockingStore) ReadInRange(ctx context.Context, key string, start, end int64) ([]byte, error) {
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

func (f *blockingStore) PutObject(ctx context.Context, key string, data []byte) error {
	f.startOnce.Do(func() { close(f.putStarted) })

	<-f.releasePut // block until test allows

	f.mu.Lock()
	defer f.mu.Unlock()

	f.putCalls++
	buf := make([]byte, len(data))
	copy(buf, data)
	f.objects[key] = buf
	return nil
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		objects: make(map[string][]byte),
	}
}

func (f *blockingStore) ReadInRange(ctx context.Context, key string, start, end int64) ([]byte, error) {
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

func (f *blockingStore) PutObject(ctx context.Context, key string, data []byte) error {
	f.startOnce.Do(func() { close(f.putStarted) })

	<-f.releasePut // block until test allows

	f.mu.Lock()
	defer f.mu.Unlock()

	f.putCalls++
	buf := make([]byte, len(data))
	copy(buf, data)
	f.objects[key] = buf
	return nil
}

func newFakeStore() *fakeStore { return &fakeStore{objects: make(map[string][]byte)} }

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

	m, err := NewManager(blockSize, cacheDir, store, 64*1024*1024)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	return m, store, cacheDir
}

func newCapacityTestManager(t *testing.T, blockSize int64, capacity int64) (*Manager, *fakeStore, string) {
	t.Helper()

	store := newFakeStore()
	cacheDir := t.TempDir()

	m, err := NewManager(blockSize, cacheDir, store, capacity)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	return m, store, cacheDir
}

func TestGetBlock_MissLoadsFromStore(t *testing.T) {
	ctx := context.Background()
	m, store, cacheDir := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefghij")

	entry, err := m.GetBlock(ctx, "file1", 1, int64(len(store.objects["file1"])))
	if err != nil {
		t.Fatalf("GetBlock failed: %v", err)
	}
	if entry == nil || entry.Size != 4 {
		t.Fatalf("unexpected entry: %+v", entry)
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
	if _, err := m.GetBlock(ctx, "file1", 0, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := m.GetBlock(ctx, "file1", 0, 10); err != nil {
		t.Fatal(err)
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
	if n != 3 || string(buf[:n]) != "bcd" {
		t.Fatalf("expected bcd, got n=%d data=%q", n, string(buf[:n]))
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
	if n != 6 || string(buf[:n]) != "cdefgh" {
		t.Fatalf("expected cdefgh, got n=%d data=%q", n, string(buf[:n]))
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
	if n != 2 || fileSize != 8 {
		t.Fatalf("unexpected result n=%d size=%d", n, fileSize)
	}
	entry, ok := m.getEntry(BlockKey{FileKey: "file1", BlockIndex: 0})
	if !ok || !entry.Dirty {
		t.Fatal("expected dirty cached block 0")
	}
}

func TestWriteAt_CrossBlocks(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)
	store.objects["file1"] = []byte("abcdefgh")
	fileSize := int64(8)
	if _, err := m.WriteAt(ctx, "file1", &fileSize, []byte("XYZ12"), 3); err != nil {
		t.Fatal(err)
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
	if _, err := m.WriteAt(ctx, "file1", &fileSize, []byte("XYZ"), 4); err != nil {
		t.Fatal(err)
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
	if _, err := m.WriteAt(ctx, "file1", &fileSize, []byte("ZZ"), 2); err != nil {
		t.Fatal(err)
	}
	if err := m.FlushFile(ctx, "file1", fileSize); err != nil {
		t.Fatal(err)
	}
	if string(store.objects["file1"]) != "abZZefgh" {
		t.Fatalf("expected store object abZZefgh, got %q", string(store.objects["file1"]))
	}
	entry, ok := m.getEntry(BlockKey{FileKey: "file1", BlockIndex: 0})
	if !ok || entry.Dirty {
		t.Fatal("expected cached block 0 to be clean after flush")
	}
}

func TestFlushFile_CrossBlockWriteBack(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)
	store.objects["file1"] = []byte("abcdefgh")
	fileSize := int64(8)
	if _, err := m.WriteAt(ctx, "file1", &fileSize, []byte("XYZ12"), 3); err != nil {
		t.Fatal(err)
	}
	if err := m.FlushFile(ctx, "file1", fileSize); err != nil {
		t.Fatal(err)
	}
	if string(store.objects["file1"]) != "abcXYZ12" {
		t.Fatalf("expected abcXYZ12, got %q", string(store.objects["file1"]))
	}
}

func TestWriteAt_CreatesLocalBlockFiles(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)
	store.objects["file1"] = []byte("abcdefgh")
	fileSize := int64(8)
	if _, err := m.WriteAt(ctx, "file1", &fileSize, []byte("XYZ12"), 3); err != nil {
		t.Fatal(err)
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

func TestHasDirtyObject_FalseWhenNotCached(t *testing.T) {
	m, _, _ := newTestManager(t, 4)

	if m.HasDirtyObject("missing") {
		t.Fatal("expected missing object to be clean")
	}
}

func TestHasDirtyObject_FalseWhenCachedClean(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefgh")
	_, err := m.GetBlock(ctx, "file1", 0, 8)
	if err != nil {
		t.Fatalf("GetBlock failed: %v", err)
	}

	if m.HasDirtyObject("file1") {
		t.Fatal("expected clean cached object to be clean")
	}
}

func TestHasDirtyObject_TrueAfterWrite(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefgh")
	fileSize := int64(8)

	_, err := m.WriteAt(ctx, "file1", &fileSize, []byte("ZZ"), 1)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	if !m.HasDirtyObject("file1") {
		t.Fatal("expected object to be dirty")
	}
}

func TestFlushObject_NoDirtyBlocks_NoPut(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefgh")
	_, err := m.GetBlock(ctx, "file1", 0, 8)
	if err != nil {
		t.Fatalf("GetBlock failed: %v", err)
	}

	err = m.FlushObject(ctx, "file1", 8)
	if err != nil {
		t.Fatalf("FlushObject failed: %v", err)
	}

	if store.putCalls != 0 {
		t.Fatalf("expected no put calls for clean object, got %d", store.putCalls)
	}
}

func TestFlushObject_OnlyClearsDirtyForThatObject(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcdefgh")
	store.objects["file2"] = []byte("ABCDEFGH")
	size1 := int64(8)
	size2 := int64(8)

	if _, err := m.WriteAt(ctx, "file1", &size1, []byte("ZZ"), 1); err != nil {
		t.Fatalf("WriteAt file1 failed: %v", err)
	}
	if _, err := m.WriteAt(ctx, "file2", &size2, []byte("YY"), 2); err != nil {
		t.Fatalf("WriteAt file2 failed: %v", err)
	}

	if err := m.FlushObject(ctx, "file1", size1); err != nil {
		t.Fatalf("FlushObject file1 failed: %v", err)
	}

	if m.HasDirtyObject("file1") {
		t.Fatal("expected file1 to be clean after flush")
	}
	if !m.HasDirtyObject("file2") {
		t.Fatal("expected file2 to remain dirty")
	}
}

func TestFlushObject_ExtendedObjectWritesCorrectTail(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	store.objects["file1"] = []byte("abcd")
	fileSize := int64(4)

	if _, err := m.WriteAt(ctx, "file1", &fileSize, []byte("XYZ"), 4); err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}

	if err := m.FlushObject(ctx, "file1", fileSize); err != nil {
		t.Fatalf("FlushObject failed: %v", err)
	}

	if got := string(store.objects["file1"]); got != "abcdXYZ" {
		t.Fatalf("expected abcdXYZ, got %q", got)
	}
}

func TestFlushObject_ZeroLength(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newTestManager(t, 4)

	if err := m.client.PutObject(ctx, "empty", []byte("stale")); err != nil {
		t.Fatalf("seed put failed: %v", err)
	}

	// Force one dirty cached zero-length-like case through direct wrapper call.
	if err := m.FlushObject(ctx, "empty", 0); err != nil {
		t.Fatalf("FlushObject failed: %v", err)
	}

	if got := string(store.objects["empty"]); got != "stale" && got != "" {
		t.Fatalf("unexpected content after zero flush: %q", got)
	}
}


func TestScheduleFlushObject_AsynchronouslyWritesBack13Blocks(t *testing.T) {
	ctx := context.Background()

	store := &blockingStore{
		objects:    map[string][]byte{"file13": []byte{}},
		putStarted: make(chan struct{}),
		releasePut: make(chan struct{}),
	}

	cacheDir := t.TempDir()

	m, err := NewManager(4, cacheDir, store, 64*1024*1024)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	defer m.Close()

	// 13 blocks * 4 bytes = 52 bytes
	payload := []byte("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	payload = payload[:13*4]

	fileSize := int64(0)

	n, err := m.WriteAt(ctx, "file13", &fileSize, payload, 0)
	if err != nil {
		t.Fatalf("WriteAt failed: %v", err)
	}
	if n != len(payload) {
		t.Fatalf("expected %d bytes written, got %d", len(payload), n)
	}

	if m.DirtyBlockCount("file13") != 13 {
		t.Fatalf("expected 13 dirty blocks, got %d", m.DirtyBlockCount("file13"))
	}

	start := time.Now()
	err = m.ScheduleFlushObject(ctx, "file13", fileSize)
	if err != nil {
		t.Fatalf("ScheduleFlushObject failed: %v", err)
	}

	// ✅ proves async: should return immediately
	if time.Since(start) > 100*time.Millisecond {
		t.Fatalf("ScheduleFlushObject blocked; expected async")
	}

	// wait until background worker starts upload
	select {
	case <-store.putStarted:
	case <-time.After(1 * time.Second):
		t.Fatal("background flush never started")
	}

	store.mu.Lock()
	if store.putCalls != 0 {
		store.mu.Unlock()
		t.Fatalf("PutObject should still be blocked")
	}
	store.mu.Unlock()

	// allow upload to complete
	close(store.releasePut)
	m.WaitForBackgroundWork()

	store.mu.Lock()
	defer store.mu.Unlock()

	if store.putCalls != 1 {
		t.Fatalf("expected 1 PutObject, got %d", store.putCalls)
	}

	if string(store.objects["file13"]) != string(payload) {
		t.Fatalf("data mismatch after flush")
	}

	if m.HasDirtyObject("file13") {
		t.Fatal("object should be clean after flush")
	}
}


func TestEviction_HappensWhenCacheExceedsCapacity(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newCapacityTestManager(t, 4, 8) // only 2 blocks fit

	store.objects["fileA"] = []byte("AAAA")
	store.objects["fileB"] = []byte("BBBB")
	store.objects["fileC"] = []byte("CCCC")

	if _, err := m.GetBlock(ctx, "fileA", 0, 4); err != nil {
		t.Fatalf("GetBlock fileA failed: %v", err)
	}
	if _, err := m.GetBlock(ctx, "fileB", 0, 4); err != nil {
		t.Fatalf("GetBlock fileB failed: %v", err)
	}

	if _, ok := m.getEntry(BlockKey{FileKey: "fileA", BlockIndex: 0}); !ok {
		t.Fatal("expected fileA block cached")
	}
	if _, ok := m.getEntry(BlockKey{FileKey: "fileB", BlockIndex: 0}); !ok {
		t.Fatal("expected fileB block cached")
	}
	if got := m.CacheUsageBytes(); got != 8 {
		t.Fatalf("expected cache usage 8, got %d", got)
	}

	// Third block pushes cache over capacity, so one clean LRU block should be evicted.
	if _, err := m.GetBlock(ctx, "fileC", 0, 4); err != nil {
		t.Fatalf("GetBlock fileC failed: %v", err)
	}

	if _, ok := m.getEntry(BlockKey{FileKey: "fileA", BlockIndex: 0}); ok {
		t.Fatal("expected fileA block to be evicted")
	}
	if _, ok := m.getEntry(BlockKey{FileKey: "fileB", BlockIndex: 0}); !ok {
		t.Fatal("expected fileB block to remain cached")
	}
	if _, ok := m.getEntry(BlockKey{FileKey: "fileC", BlockIndex: 0}); !ok {
		t.Fatal("expected fileC block to remain cached")
	}
	if got := m.CacheUsageBytes(); got != 8 {
		t.Fatalf("expected cache usage back to 8 after eviction, got %d", got)
	}
}

func TestEviction_UsesLRUBehavior(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newCapacityTestManager(t, 4, 8) // only 2 blocks fit

	store.objects["fileA"] = []byte("AAAA")
	store.objects["fileB"] = []byte("BBBB")
	store.objects["fileC"] = []byte("CCCC")

	if _, err := m.GetBlock(ctx, "fileA", 0, 4); err != nil {
		t.Fatalf("GetBlock fileA failed: %v", err)
	}
	if _, err := m.GetBlock(ctx, "fileB", 0, 4); err != nil {
		t.Fatalf("GetBlock fileB failed: %v", err)
	}

	// Touch fileA again so fileB becomes the LRU victim.
	if _, err := m.GetBlock(ctx, "fileA", 0, 4); err != nil {
		t.Fatalf("second GetBlock fileA failed: %v", err)
	}

	if _, err := m.GetBlock(ctx, "fileC", 0, 4); err != nil {
		t.Fatalf("GetBlock fileC failed: %v", err)
	}

	if _, ok := m.getEntry(BlockKey{FileKey: "fileB", BlockIndex: 0}); ok {
		t.Fatal("expected fileB block to be evicted as LRU")
	}
	if _, ok := m.getEntry(BlockKey{FileKey: "fileA", BlockIndex: 0}); !ok {
		t.Fatal("expected fileA block to remain cached as MRU")
	}
	if _, ok := m.getEntry(BlockKey{FileKey: "fileC", BlockIndex: 0}); !ok {
		t.Fatal("expected fileC block to remain cached")
	}
}

func TestEviction_FlushesDirtyBlockBeforeEviction(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newCapacityTestManager(t, 4, 8) // only 2 blocks fit

	store.objects["fileA"] = []byte("AAAA")
	store.objects["fileB"] = []byte("BBBB")
	store.objects["fileC"] = []byte("CCCC")

	sizeA := int64(4)
	sizeB := int64(4)

	// Make both resident blocks dirty so clean-first eviction cannot apply.
	if _, err := m.WriteAt(ctx, "fileA", &sizeA, []byte("ZZZZ"), 0); err != nil {
		t.Fatalf("WriteAt fileA failed: %v", err)
	}
	if _, err := m.WriteAt(ctx, "fileB", &sizeB, []byte("YYYY"), 0); err != nil {
		t.Fatalf("WriteAt fileB failed: %v", err)
	}

	if !m.HasDirtyObject("fileA") {
		t.Fatal("expected fileA to be dirty")
	}
	if !m.HasDirtyObject("fileB") {
		t.Fatal("expected fileB to be dirty")
	}

	// Loading fileC forces eviction. Since all existing victims are dirty,
	// manager must flush one before removing it.
	if _, err := m.GetBlock(ctx, "fileC", 0, 4); err != nil {
		t.Fatalf("GetBlock fileC failed: %v", err)
	}

	if store.putCalls == 0 {
		t.Fatal("expected at least one PutObject call before dirty eviction")
	}
	if got := string(store.objects["fileA"]); got != "ZZZZ" {
		t.Fatalf("expected dirty victim fileA to be flushed as ZZZZ, got %q", got)
	}
	if _, ok := m.getEntry(BlockKey{FileKey: "fileA", BlockIndex: 0}); ok {
		t.Fatal("expected flushed dirty victim fileA to be evicted from cache")
	}
	if _, ok := m.getEntry(BlockKey{FileKey: "fileC", BlockIndex: 0}); !ok {
		t.Fatal("expected new fileC block to remain cached")
	}
}

func TestEviction_PrefersCleanBlockOverDirtyBlock(t *testing.T) {
	ctx := context.Background()
	m, store, _ := newCapacityTestManager(t, 4, 8) // only 2 blocks fit

	store.objects["fileA"] = []byte("AAAA")
	store.objects["fileB"] = []byte("BBBB")
	store.objects["fileC"] = []byte("CCCC")

	sizeA := int64(4)

	// fileA becomes dirty, fileB stays clean.
	if _, err := m.WriteAt(ctx, "fileA", &sizeA, []byte("ZZZZ"), 0); err != nil {
		t.Fatalf("WriteAt fileA failed: %v", err)
	}
	if _, err := m.GetBlock(ctx, "fileB", 0, 4); err != nil {
		t.Fatalf("GetBlock fileB failed: %v", err)
	}

	if _, err := m.GetBlock(ctx, "fileC", 0, 4); err != nil {
		t.Fatalf("GetBlock fileC failed: %v", err)
	}

	// Clean block fileB should be evicted first; dirty fileA should stay cached.
	if _, ok := m.getEntry(BlockKey{FileKey: "fileB", BlockIndex: 0}); ok {
		t.Fatal("expected clean fileB block to be evicted first")
	}
	if _, ok := m.getEntry(BlockKey{FileKey: "fileA", BlockIndex: 0}); !ok {
		t.Fatal("expected dirty fileA block to remain cached")
	}
	if store.putCalls != 0 {
		t.Fatalf("expected no PutObject calls when a clean victim exists, got %d", store.putCalls)
	}
	if !m.HasDirtyObject("fileA") {
		t.Fatal("expected dirty fileA to still be dirty and cached")
	}
}