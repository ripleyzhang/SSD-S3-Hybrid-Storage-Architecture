package cache

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEncodeDecodeFileKey(t *testing.T) {
	original := "/foo/bar.txt/0"
	encoded := encodeFileKey(original)

	decoded, err := decodeFileKey(encoded)
	if err != nil {
		t.Fatalf("decodeFileKey failed: %v", err)
	}
	if decoded != original {
		t.Fatalf("decoded key = %q, want %q", decoded, original)
	}
}

func TestBlockNames(t *testing.T) {
	key := BlockKey{
		FileKey:    "/foo/bar.txt/0",
		BlockIndex: 12,
	}

	blk := blockFileName(key)
	meta := blockMetaName(key)

	if blk == "" {
		t.Fatal("blockFileName returned empty string")
	}
	if meta == "" {
		t.Fatal("blockMetaName returned empty string")
	}
	if filepath.Ext(blk) != ".blk" {
		t.Fatalf("block file extension = %q, want .blk", filepath.Ext(blk))
	}
	if filepath.Ext(meta) != ".json" {
		t.Fatalf("meta file extension = %q, want .json", filepath.Ext(meta))
	}
}

func TestWriteReadDeleteSidecar(t *testing.T) {
	cacheDir := t.TempDir()

	key := BlockKey{
		FileKey:    "/foo/bar.txt/0",
		BlockIndex: 3,
	}

	entry := &Entry{
		Key:            key,
		SSDPath:        blockFilePath(cacheDir, key),
		Size:           1234,
		Dirty:          true,
		LastAccessUnix: 999999,
	}

	if err := writeSidecar(cacheDir, entry); err != nil {
		t.Fatalf("writeSidecar failed: %v", err)
	}

	metaPath := blockMetaPath(cacheDir, key)
	if _, err := os.Stat(metaPath); err != nil {
		t.Fatalf("sidecar file not created: %v", err)
	}

	meta, err := readSidecar(metaPath)
	if err != nil {
		t.Fatalf("readSidecar failed: %v", err)
	}

	if meta.FileKey != entry.Key.FileKey {
		t.Fatalf("FileKey = %q, want %q", meta.FileKey, entry.Key.FileKey)
	}
	if meta.BlockIndex != entry.Key.BlockIndex {
		t.Fatalf("BlockIndex = %d, want %d", meta.BlockIndex, entry.Key.BlockIndex)
	}
	if meta.Size != entry.Size {
		t.Fatalf("Size = %d, want %d", meta.Size, entry.Size)
	}
	if meta.Dirty != entry.Dirty {
		t.Fatalf("Dirty = %v, want %v", meta.Dirty, entry.Dirty)
	}
	if meta.LastAccessUnix != entry.LastAccessUnix {
		t.Fatalf("LastAccessUnix = %d, want %d", meta.LastAccessUnix, entry.LastAccessUnix)
	}

	recovered := persistedMetaToEntry(cacheDir, meta)
	if recovered.Key != entry.Key {
		t.Fatalf("recovered key = %+v, want %+v", recovered.Key, entry.Key)
	}
	if recovered.SSDPath != blockFilePath(cacheDir, key) {
		t.Fatalf("recovered SSDPath = %q, want %q", recovered.SSDPath, blockFilePath(cacheDir, key))
	}

	if err := deleteSidecar(cacheDir, key); err != nil {
		t.Fatalf("deleteSidecar failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(cacheDir, blockMetaName(key))); !os.IsNotExist(err) {
		t.Fatalf("sidecar file still exists after delete, err=%v", err)
	}
}