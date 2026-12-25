package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/edgetx/cloudbuild/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestS3Upload(t *testing.T) {
	s3Mock := &S3MockClient{}
	s3Mock.On("PutObject", mock.Anything, mock.Anything, mock.Anything).
		Return(&s3.PutObjectOutput{}, nil)

	artifactStorage := storage.NewS3ArtifactStorage("test-bucket", s3Mock)
	fileName := "f79982d9968ef7fe4c5c23d9b9e9b200f30e38c28f68601973b98cf702c952e9.bin"

	err := artifactStorage.Upload(context.Background(), []byte("bob"), fileName)
	assert.Nil(t, err)
}

func TestS3Delete(t *testing.T) {
	s3Mock := &S3MockClient{}
	s3Mock.On("DeleteObject", mock.Anything, mock.MatchedBy(func(in *s3.DeleteObjectInput) bool {
		return aws.ToString(in.Bucket) == "test-bucket" && aws.ToString(in.Key) == "fw.bin"
	}), mock.Anything).Return(&s3.DeleteObjectOutput{}, nil).Once()

	artifactStorage := storage.NewS3ArtifactStorage("test-bucket", s3Mock)
	assert.NoError(t, artifactStorage.Delete(context.Background(), "fw.bin"))
	s3Mock.AssertExpectations(t)
}

func TestS3ListReadsAllPages(t *testing.T) {
	modified := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	object := func(name string) types.Object {
		return types.Object{Key: aws.String(name), Size: aws.Int64(7), LastModified: &modified}
	}
	s3Mock := &S3MockClient{}
	s3Mock.On("ListObjectsV2", mock.Anything, mock.MatchedBy(func(in *s3.ListObjectsV2Input) bool {
		return in.ContinuationToken == nil
	}), mock.Anything).Return(&s3.ListObjectsV2Output{
		Contents:              []types.Object{object("a"), object("b")},
		IsTruncated:           aws.Bool(true),
		NextContinuationToken: aws.String("next"),
	}, nil).Once()
	s3Mock.On("ListObjectsV2", mock.Anything, mock.MatchedBy(func(in *s3.ListObjectsV2Input) bool {
		return aws.ToString(in.ContinuationToken) == "next"
	}), mock.Anything).Return(&s3.ListObjectsV2Output{
		Contents: []types.Object{object("c")},
	}, nil).Once()

	var names []string
	artifactStorage := storage.NewS3ArtifactStorage("test-bucket", s3Mock)
	err := artifactStorage.List(context.Background(), func(o storage.Object) error {
		assert.Equal(t, int64(7), o.Size)
		assert.Equal(t, modified, o.LastModified)
		names = append(names, o.Name)
		return nil
	})
	assert.NoError(t, err)
	assert.Equal(t, []string{"a", "b", "c"}, names)
	s3Mock.AssertExpectations(t)
}

var errList = errors.New("no access")

func TestS3ListReportsErrors(t *testing.T) {
	s3Mock := &S3MockClient{}
	s3Mock.On("ListObjectsV2", mock.Anything, mock.Anything, mock.Anything).Return(nil, errList)

	artifactStorage := storage.NewS3ArtifactStorage("test-bucket", s3Mock)
	err := artifactStorage.List(context.Background(), func(storage.Object) error { return nil })
	assert.ErrorIs(t, err, errList)
}
