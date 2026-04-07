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
	endpoint := flag.String("endpoint", "", "S3 endpoint URL (optional, for MinIO/LocalStack)")
	mountpoint := flag.String("mountpoint", "", "local directory to mount at (required)")
	cacheDir := flag.String("cache-dir", "./ssd-cache", "local SSD cache directory")
	blockSize := flag.Int64("block-size", 4096, "cache block size in bytes")
	flag.Parse()

	if *bucket == "" || *mountpoint == "" {
		fmt.Println("Usage: s3fs -bucket <bucket> -mountpoint <dir> [-endpoint <url>] [-cache-dir <dir>] [-block-size <n>]")
		fmt.Println("Example (MinIO): s3fs -bucket test-bucket -mountpoint /tmp/s3 -endpoint http://localhost:9000")
		fmt.Println("Example (AWS):   s3fs -bucket my-bucket -mountpoint /tmp/s3")
		os.Exit(1)
	}

	if _, err := os.Stat(*mountpoint); os.IsNotExist(err) {
		log.Fatalf("mountpoint %s does not exist, create it first with: mkdir %s", *mountpoint, *mountpoint)
	}

	ctx := context.Background()

	client, err := storage.NewS3Client(ctx, *bucket, *endpoint)
	if err != nil {
		log.Fatalf("failed to create S3 client: %v", err)
	}

	tree := metadata.NewMetaTree()

	cacheMgr, err := cache.NewManager(*blockSize, *cacheDir, client)
	if err != nil {
		log.Fatalf("failed to create cache manager: %v", err)
	}

	if err := myfuse.Mount(*mountpoint, client, tree, cacheMgr); err != nil {
		log.Fatalf("mount error: %v", err)
	}
}
