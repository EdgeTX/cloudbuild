package artifactory_test

import (
	"context"

	"github.com/edgetx/cloudbuild/storage"
	"github.com/stretchr/testify/mock"
)

type MockStorage struct {
	mock.Mock
}

func (storage *MockStorage) Upload(ctx context.Context, data []byte, fileName string) error {
	args := storage.Called(ctx, data, fileName)
	return args.Error(0)
}

func (storage *MockStorage) Delete(ctx context.Context, fileName string) error {
	args := storage.Called(ctx, fileName)
	return args.Error(0)
}

func (*MockStorage) List(ctx context.Context, fn func(storage.Object) error) error {
	return nil
}
