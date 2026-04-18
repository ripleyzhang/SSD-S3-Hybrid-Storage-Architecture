package metadata

import (
	"fmt"
)

func normalizeObjectPath(fullPath string) string {
	key := fullPath
	if len(key) > 0 && key[0] == '/' {
		key = key[1:]
	}
	return key
}

func MakeChunkObjectKey(fullPath string, index int, version uint64) string {
	key := normalizeObjectPath(fullPath)
	return fmt.Sprintf(".chunks/%s/%d/v%d", key, index, version)
}
