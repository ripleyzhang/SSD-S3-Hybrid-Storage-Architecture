package storage

// import (
// 	"context"
// 	"testing"
// )

// const (
// 	testBucket   = "test-bucket"
// 	testEndpoint = "http://localhost:9000"
// )

// func newTestClient(t *testing.T) *S3Client {
// 	ctx := context.Background()
// 	client, err := NewS3Client(ctx, testBucket, testEndpoint)
// 	if err != nil {
// 		t.Fatalf("NewS3Client failed: %v", err)
// 	}
// 	return client
// }

// func TestListObjects(t *testing.T) {
// 	ctx := context.Background()
// 	client := newTestClient(t)

// 	objects, err := client.ListObjects(ctx, "")
// 	if err != nil {
// 		t.Fatalf("ListObjects failed: %v", err)
// 	}

// 	if len(objects) == 0 {
// 		t.Fatal("expected objects in bucket but got none")
// 	}

// 	t.Logf("Found %d objects:", len(objects))
// 	for _, obj := range objects {
// 		t.Logf("  key=%-40s size=%d", obj.Key, obj.Size)
// 	}
// }

// func TestListObjects_WithPrefix(t *testing.T) {
// 	ctx := context.Background()
// 	client := newTestClient(t)

// 	objects, err := client.ListObjects(ctx, "a/b/")
// 	if err != nil {
// 		t.Fatalf("ListObjects failed: %v", err)
// 	}

// 	t.Logf("Found %d objects under a/b/:", len(objects))
// 	for _, obj := range objects {
// 		t.Logf("  key=%s", obj.Key)
// 	}
// }

// func TestHeadObject(t *testing.T) {
// 	ctx := context.Background()
// 	client := newTestClient(t)

// 	objects, err := client.ListObjects(ctx, "")
// 	if err != nil || len(objects) == 0 {
// 		t.Skip("no objects in bucket, skipping HeadObject test")
// 	}

// 	key := objects[0].Key
// 	obj, err := client.HeadObject(ctx, key)
// 	if err != nil {
// 		t.Fatalf("HeadObject failed: %v", err)
// 	}

// 	t.Logf("HeadObject: key=%s size=%d", obj.Key, obj.Size)

// 	if obj.Key != key {
// 		t.Errorf("expected key %q, got %q", key, obj.Key)
// 	}
// 	if obj.Size <= 0 {
// 		t.Errorf("expected size > 0, got %d", obj.Size)
// 	}
// }

// func TestHeadObject_NotFound(t *testing.T) {
// 	ctx := context.Background()
// 	client := newTestClient(t)

// 	_, err := client.HeadObject(ctx, "this/key/does/not/exist.txt")
// 	if err == nil {
// 		t.Fatal("expected error for nonexistent key, got nil")
// 	}
// 	t.Logf("got expected error: %v", err)
// }
