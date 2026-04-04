package cache

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// block file name
func blockFileName(key BlockKey) string {
	sum := sha1.Sum([]byte(fmt.Sprintf("%s:%d", key.FileKey, key.BlockIndex)))
	return hex.EncodeToString(sum[:]) + ".blk"
}

// block file path
func blockFilePath(cacheDir string, key BlockKey) string {
	return filepath.Join(cacheDir, blockFileName(key))
}

// create block file
func ensureCacheDir(cacheDir string) error {
	return os.MkdirAll(cacheDir, 0o755)
}

// Write a whole block to SSD
func writeWholeBlock(path string, data []byte) error {
	return os.WriteFile(path, data, 0o644)
}

// read block file with offset
func readBlockRange(path string, buf []byte, off int64) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}

	// error check
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	return f.ReadAt(buf, off)
}

// write block file with offset
func writeBlockRange(path string, data []byte, off int64) (int, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return 0, err
	}

	// error check
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	return f.WriteAt(data, off)
}

// // delete a block
// func deleteBlockFile(path string) error {
// 	err := os.Remove(path)
// 	if os.IsNotExist(err) {
// 		return nil
// 	}
// 	return err
// }
