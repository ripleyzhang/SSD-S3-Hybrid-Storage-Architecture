package cache

const DefaultBlockSize int64 = 4096

type BlockKey struct {
	FileKey    string // which file
	BlockIndex int64  // which block
}
