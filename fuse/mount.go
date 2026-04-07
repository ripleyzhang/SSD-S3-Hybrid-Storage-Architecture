package fuse

import (
	"fmt"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	"gitlab.oit.duke.edu/cy240/ece566-project/cache"
	"gitlab.oit.duke.edu/cy240/ece566-project/metadata"
	"gitlab.oit.duke.edu/cy240/ece566-project/storage"
)

// Mounts an S3 bucket at the given mountpoint.
func Mount(
	mountpoint string,
	client *storage.S3Client,
	tree *metadata.MetaTree,
	cacheMgr *cache.Manager,
) error {
	root := &S3Root{
		client: client,
		tree:   tree,
		cache:  cacheMgr,
	}

	server, err := fs.Mount(mountpoint, root, &fs.Options{
		MountOptions: fuse.MountOptions{
			Debug:      true,
			FsName:     "myfilesys",
			Name:       "myfilesys",
			AllowOther: false,
		},
	})
	if err != nil {
		return fmt.Errorf("mount failed: %w", err)
	}

	fmt.Printf("%s mounted on %s\n", client.Bucket(), mountpoint)
	server.Wait()
	return nil
}
