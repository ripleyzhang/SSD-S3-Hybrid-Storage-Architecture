package metadata

import "testing"

func TestCreateSnapshotThenWriteSameChunk_LiveS3KeyChanges_SnapshotKeepsOldKey(t *testing.T) {
	tree := NewMetaTree()

	// Create a file entry
	entry, err := tree.InsertFile("/a.txt")
	if err != nil {
		t.Fatalf("InsertFile failed: %v", err)
	}

	// Seed one live chunk as the current file content
	liveChunk := entry.CreateOrGetWritableChunk(0)
	if liveChunk == nil {
		t.Fatal("expected initial live chunk, got nil")
	}
	liveChunk.S3Key = MakeChunkObjectKey(entry.FullPath, 0, liveChunk.Version)
	liveChunk.Size = 123

	oldKey := liveChunk.S3Key
	oldVersion := liveChunk.Version

	// Sanity check before snapshot
	if got := entry.Chunks[0].S3Key; got != oldKey {
		t.Fatalf("before snapshot: live chunk key = %q, want %q", got, oldKey)
	}

	// Create snapshot
	if err := tree.CreateSnapshot("/a.txt", "s1"); err != nil {
		t.Fatalf("CreateSnapshot failed: %v", err)
	}

	snap, err := tree.GetSnapshot("/a.txt", "s1")
	if err != nil {
		t.Fatalf("GetSnapshot failed: %v", err)
	}

	// After snapshot, live and snapshot should still point to the same old chunk
	if snap.Chunks[0] != entry.Chunks[0] {
		t.Fatal("expected snapshot and live file to share the same chunk before COW")
	}
	if snap.Chunks[0].S3Key != oldKey {
		t.Fatalf("snapshot key before COW = %q, want %q", snap.Chunks[0].S3Key, oldKey)
	}
	if entry.Chunks[0].RefCount != 2 {
		t.Fatalf("old chunk RefCount after snapshot = %d, want 2", entry.Chunks[0].RefCount)
	}

	// Simulate a write to the same logical chunk: this should trigger COW
	newLiveChunk := entry.CreateOrGetWritableChunk(0)
	if newLiveChunk == nil {
		t.Fatal("expected writable chunk after snapshot, got nil")
	}

	// In the real Write() path, the new writable chunk gets a versioned S3 key.
	if newLiveChunk.S3Key == "" {
		newLiveChunk.S3Key = MakeChunkObjectKey(entry.FullPath, 0, newLiveChunk.Version)
	}

	// Assertions:
	// live file should now point to a NEW chunk / NEW S3 key
	if newLiveChunk == snap.Chunks[0] {
		t.Fatal("expected live chunk to diverge from snapshot chunk after COW")
	}
	if newLiveChunk.S3Key == oldKey {
		t.Fatalf("live S3Key after COW = %q, expected it to differ from old key %q", newLiveChunk.S3Key, oldKey)
	}
	if newLiveChunk.Version <= oldVersion {
		t.Fatalf("new live chunk version = %d, want > %d", newLiveChunk.Version, oldVersion)
	}

	// snapshot must still keep the OLD chunk / OLD S3 key
	if snap.Chunks[0].S3Key != oldKey {
		t.Fatalf("snapshot S3Key after COW = %q, want old key %q", snap.Chunks[0].S3Key, oldKey)
	}
	if snap.Chunks[0].Version != oldVersion {
		t.Fatalf("snapshot chunk version after COW = %d, want old version %d", snap.Chunks[0].Version, oldVersion)
	}

	// live entry must now point at the new chunk
	if entry.Chunks[0] != newLiveChunk {
		t.Fatal("expected live file to point to the new writable chunk")
	}

	// refcount expectations:
	// old chunk is now only referenced by snapshot
	if snap.Chunks[0].RefCount != 1 {
		t.Fatalf("old snapshot chunk RefCount after COW = %d, want 1", snap.Chunks[0].RefCount)
	}
	// new live chunk is only referenced by live file
	if newLiveChunk.RefCount != 1 {
		t.Fatalf("new live chunk RefCount after COW = %d, want 1", newLiveChunk.RefCount)
	}
}