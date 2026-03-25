package main

import (
	"context"
	"fmt"

	"gitlab.oit.duke.edu/cy240/ece566-project/storage"
)

func main() {
	ctx := context.Background()

	bucket := "ssd-s3-hybrid-storage-architecture"

	client, err := storage.NewS3Client(ctx, bucket, "")
	if err != nil {
		panic(err)
	}

	fmt.Println("Connected to bucket:", client.Bucket())

	objs, err := client.ListObjects(ctx, "")
	if err != nil {
		panic(err)
	}

	fmt.Println("=== Objects ===")
	for _, obj := range objs {
		fmt.Printf("Key: %-30s Size: %d\n", obj.Key, obj.Size)
	}

	if len(objs) > 0 {
		fmt.Println("\n=== HeadObject test ===")
		o, err := client.HeadObject(ctx, objs[0].Key)
		if err != nil {
			panic(err)
		}
		fmt.Printf("Key: %s Size: %d\n", o.Key, o.Size)
	}
}