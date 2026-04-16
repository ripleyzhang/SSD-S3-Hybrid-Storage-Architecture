package cache

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
)

func encodeFileKey(fileKey string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(fileKey))
}

func decodeFileKey(encoded string) (string, error) {
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func blockFileName(key BlockKey) string {
	return fmt.Sprintf("%s.%d.blk", encodeFileKey(key.FileKey), key.BlockIndex)
}

func blockMetaName(key BlockKey) string {
	return fmt.Sprintf("%s.%d.meta.json", encodeFileKey(key.FileKey), key.BlockIndex)
}

func blockFilePath(cacheDir string, key BlockKey) string {
	return filepath.Join(cacheDir, blockFileName(key))
}

func blockMetaPath(cacheDir string, key BlockKey) string {
	return filepath.Join(cacheDir, blockMetaName(key))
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
