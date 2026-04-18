
package fuse

import (
	"context"
	"errors"
	"testing"

	"gitlab.oit.duke.edu/cy240/ece566-project/metadata"
)

type fakeCacheFlusher struct {
	dirty      map[string]bool
	flushed    []flushCall
	flushError map[string]error
}

type flushCall struct {
	key  string
	size int64
}

func (f *fakeCacheFlusher) HasDirtyObject(key string) bool {
	return f.dirty[key]
}

func (f *fakeCacheFlusher) ScheduleFlushObject(ctx context.Context, key string, size int64) error {
    if err, ok := f.flushError[key]; ok {
        return err
    }
    f.flushed = append(f.flushed, flushCall{key: key, size: size})
    f.dirty[key] = false
    return nil
}

func scheduleDirtyChunksForTest(ctx context.Context, file *metadata.Entry, mgr interface {
	HasDirtyObject(string) bool
	ScheduleFlushObject(context.Context, string, int64) error
}) error {
	if file == nil || file.IsDir {
		return nil
	}

	file.Mu.RLock()
	chunks := make([]*metadata.Chunk, 0, len(file.Chunks))
	for _, ch := range file.Chunks {
		chunks = append(chunks, ch)
	}
	file.Mu.RUnlock()

	for _, ch := range chunks {
		if ch == nil {
			continue
		}
		if !mgr.HasDirtyObject(ch.S3Key) {
			continue
		}
		if err := mgr.ScheduleFlushObject(ctx, ch.S3Key, ch.Size); err != nil {
			return err
		}
	}
	return nil
}

func TestFlushDirtyChunks_OnlyFlushesDirtyChunkObjects(t *testing.T) {
	ctx := context.Background()

	file := &metadata.Entry{
		FileName: "big1",
		FullPath: "/big1",
		IsDir:    false,
		Chunks: map[int]*metadata.Chunk{
			0: {Index: 0, S3Key: "/big1/0", Size: 4 * 1024 * 1024},
			1: {Index: 1, S3Key: "/big1/1", Size: 123},
		},
	}

	fake := &fakeCacheFlusher{
		dirty: map[string]bool{
			"/big1/0": false,
			"/big1/1": true,
		},
		flushError: map[string]error{},
	}

	if err := scheduleDirtyChunksForTest(ctx, file, fake); err != nil {
		t.Fatalf("scheduleDirtyChunksForTest failed: %v", err)
	}

	if len(fake.flushed) != 1 {
		t.Fatalf("expected exactly 1 flushed chunk, got %d", len(fake.flushed))
	}
	if fake.flushed[0].key != "/big1/1" {
		t.Fatalf("expected /big1/1 to flush, got %s", fake.flushed[0].key)
	}
}

func TestFlushDirtyChunks_PreservesChunkSizes(t *testing.T) {
	ctx := context.Background()

	file := &metadata.Entry{
		FileName: "big1",
		FullPath: "/big1",
		IsDir:    false,
		Chunks: map[int]*metadata.Chunk{
			0: {Index: 0, S3Key: "/big1/0", Size: 4096},
			1: {Index: 1, S3Key: "/big1/1", Size: 17},
		},
	}

	fake := &fakeCacheFlusher{
		dirty: map[string]bool{
			"/big1/0": true,
			"/big1/1": true,
		},
		flushError: map[string]error{},
	}

	if err := scheduleDirtyChunksForTest(ctx, file, fake); err != nil {
		t.Fatalf("scheduleDirtyChunksForTest failed: %v", err)
	}

	if len(fake.flushed) != 2 {
		t.Fatalf("expected 2 flushed chunks, got %d", len(fake.flushed))
	}

	sizes := map[string]int64{}
	for _, call := range fake.flushed {
		sizes[call.key] = call.size
	}

	if sizes["/big1/0"] != 4096 {
		t.Fatalf("expected size 4096 for /big1/0, got %d", sizes["/big1/0"])
	}
	if sizes["/big1/1"] != 17 {
		t.Fatalf("expected size 17 for /big1/1, got %d", sizes["/big1/1"])
	}
}

func TestFlushDirtyChunks_NoChunks_NoError(t *testing.T) {
	ctx := context.Background()

	file := &metadata.Entry{
		FileName: "empty",
		FullPath: "/empty",
		IsDir:    false,
		Chunks:   map[int]*metadata.Chunk{},
	}

	fake := &fakeCacheFlusher{
		dirty:      map[string]bool{},
		flushError: map[string]error{},
	}

	if err := scheduleDirtyChunksForTest(ctx, file, fake); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(fake.flushed) != 0 {
		t.Fatalf("expected no flushed chunks, got %d", len(fake.flushed))
	}
}

func TestFlushDirtyChunks_PropagatesFlushError(t *testing.T) {
	ctx := context.Background()

	file := &metadata.Entry{
		FileName: "big1",
		FullPath: "/big1",
		IsDir:    false,
		Chunks: map[int]*metadata.Chunk{
			0: {Index: 0, S3Key: "/big1/0", Size: 64},
		},
	}

	fake := &fakeCacheFlusher{
		dirty: map[string]bool{
			"/big1/0": true,
		},
		flushError: map[string]error{
			"/big1/0": errors.New("flush failed"),
		},
	}

	err := scheduleDirtyChunksForTest(ctx, file, fake)
	if err == nil {
		t.Fatal("expected flush error")
	}
}