package storage

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
)

type FileSystemStorage struct {
	storageFolder string
}

func NewLocalStorage(storageFolder string) *FileSystemStorage {
	return &FileSystemStorage{
		storageFolder: storageFolder,
	}
}

func (storage *FileSystemStorage) Upload(ctx context.Context, data []byte, fileName string) error {
	return os.WriteFile(path.Join(storage.storageFolder, fileName), data, 0o600)
}

func (storage *FileSystemStorage) Delete(ctx context.Context, fileName string) error {
	err := os.Remove(path.Join(storage.storageFolder, fileName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (storage *FileSystemStorage) List(ctx context.Context, fn func(Object) error) error {
	entries, err := os.ReadDir(storage.storageFolder)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := fn(Object{
			Name:         entry.Name(),
			Size:         info.Size(),
			LastModified: info.ModTime(),
		}); err != nil {
			return err
		}
	}
	return nil
}
