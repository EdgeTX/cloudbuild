package storage

import (
	"context"
	"time"

	"github.com/edgetx/cloudbuild/config"
)

const (
	StorageTypeS3  = "S3"
	StorageTypeLFS = "FILE_SYSTEM_STORAGE"
)

// Object describes a stored file.
type Object struct {
	Name         string
	Size         int64
	LastModified time.Time
}

type Handler interface {
	Upload(context context.Context, data []byte, fileName string) error
	// Delete removes a file. Deleting a file that does not exist is not an error.
	Delete(ctx context.Context, fileName string) error
	// List calls fn for every stored file, until fn returns an error.
	List(ctx context.Context, fn func(Object) error) error
}

func NewFromConfig(ctx context.Context, c *config.CloudbuildOpts) Handler {
	switch c.StorageType {
	case StorageTypeS3:
		return NewS3ArtifactStorageFromConfig(ctx, c)
	case StorageTypeLFS:
		return NewLocalStorage(c.StoragePath)
	}
	return nil
}
