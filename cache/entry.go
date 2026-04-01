package cache

import "sync"

type Entry struct {
	Key     BlockKey     // which block in which file
	SSDPath string       // SSD addr of this block
	Size    int64        // invalid bytes in this block
	Dirty   bool         // is Written?
	mu      sync.RWMutex // mutex lock
}
