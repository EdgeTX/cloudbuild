package storage_test

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/mock"
)

type S3MockClient struct {
	mock.Mock
}

func (s3MockClient *S3MockClient) PutObject(
	ctx context.Context,
	params *s3.PutObjectInput,
	optFns ...func(*s3.Options),
) (*s3.PutObjectOutput, error) {
	args := s3MockClient.Called(ctx, params, optFns)
	out, ok := args.Get(0).(*s3.PutObjectOutput)
	if !ok {
		return nil, args.Error(1)
	}
	return out, args.Error(1)
}

func (s3MockClient *S3MockClient) DeleteObject(
	ctx context.Context,
	params *s3.DeleteObjectInput,
	optFns ...func(*s3.Options),
) (*s3.DeleteObjectOutput, error) {
	args := s3MockClient.Called(ctx, params, optFns)
	out, ok := args.Get(0).(*s3.DeleteObjectOutput)
	if !ok {
		return nil, args.Error(1)
	}
	return out, args.Error(1)
}

func (s3MockClient *S3MockClient) ListObjectsV2(
	ctx context.Context,
	params *s3.ListObjectsV2Input,
	optFns ...func(*s3.Options),
) (*s3.ListObjectsV2Output, error) {
	args := s3MockClient.Called(ctx, params, optFns)
	out, ok := args.Get(0).(*s3.ListObjectsV2Output)
	if !ok {
		return nil, args.Error(1)
	}
	return out, args.Error(1)
}
