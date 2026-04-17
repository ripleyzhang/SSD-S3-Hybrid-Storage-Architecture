package cache

import (
	"container/list"
	"sync"
)

// Entry describes one cached block stored on the local SSD cache.
type Entry struct {
	Key            BlockKey
	SSDPath        string
	Size           int64
	Dirty          bool
	LastAccessUnix int64

	mu      sync.RWMutex
	lruElem *list.Element
}
