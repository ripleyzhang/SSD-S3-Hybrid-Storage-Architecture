package main

import (
    "context"
    "flag"
    "fmt"
    "log"
    "os"

    "gitlab.oit.duke.edu/cy240/ece566-project/cache"
    myfuse "gitlab.oit.duke.edu/cy240/ece566-project/fuse"
    "gitlab.oit.duke.edu/cy240/ece566-project/metadata"
    "gitlab.oit.duke.edu/cy240/ece566-project/storage"
)

func main() {
    bucket := flag.String("bucket", "", "S3 bucket name (required)")
    endpoint := flag.String("endpoint", "", "S3 endpoint URL (optional)")
    mountpoint := flag.String("mountpoint", "", "local directory to mount at (required)")
    cacheDir := flag.String("cache", "/tmp/s3_cache_data", "local directory for SSD cache")
    blockSize := flag.Int64("blocksize", 4096, "size of each cache block")
    cacheCapacityMB := flag.Int64("cache-capacity-mb", 256, "maximum SSD cache size in MB before LRU eviction")
    flag.Parse()
    if *bucket == "" || *mountpoint == "" {
        fmt.Println("Usage: s3fs -bucket <bucket> -mountpoint <dir> [-endpoint <url>] [-cache <dir>] [-cache-capacity-mb <mb>]")
        os.Exit(1)
    }
    if err := os.MkdirAll(*mountpoint, 0755); err != nil {
        log.Fatalf("failed to create mountpoint: %v", err)
    }
    if err := os.MkdirAll(*cacheDir, 0755); err != nil {
        log.Fatalf("failed to create cache dir: %v", err)
    }
    ctx := context.Background()
    client, err := storage.NewS3Client(ctx, *bucket, *endpoint)
    if err != nil {
        log.Fatalf("failed to create S3 client: %v", err)
    }
    cacheMgr, err := cache.NewManager(*blockSize, *cacheDir, client, *cacheCapacityMB*1024*1024)
    if err != nil {
        log.Fatalf("failed to initialize cache manager: %v", err)
    }
    tree := metadata.NewMetaTree()
    fmt.Printf("Starting S3FS on %s
", *mountpoint)
    fmt.Printf("Cache Directory: %s, Block Size: %d, Capacity: %d MB
", *cacheDir, *blockSize, *cacheCapacityMB)
    if err := myfuse.Mount(*mountpoint, client, tree, cacheMgr); err != nil {
        log.Fatalf("mount error: %v", err)
    }
}
