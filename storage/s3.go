package storage

import (
	"bytes"
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsCfg "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/edgetx/cloudbuild/config"
	log "github.com/sirupsen/logrus"
)

type PutObjectToS3 interface {
	PutObject(
		ctx context.Context,
		params *s3.PutObjectInput,
		optFns ...func(*s3.Options),
	) (*s3.PutObjectOutput, error)
}

type S3ArtifactStorage struct {
	bucket string
	s3     PutObjectToS3
}

func NewS3ArtifactStorage(bucket string, s3 PutObjectToS3) *S3ArtifactStorage {
	return &S3ArtifactStorage{
		bucket: bucket,
		s3:     s3,
	}
}

// defaultS3Region is used when no region is configured (e.g. AWS_REGION is
// unset). S3-compatible providers generally accept it, and the SDK refuses to
// resolve an endpoint without a region.
const defaultS3Region = "us-east-1"

func NewS3ArtifactStorageFromConfig(
	ctx context.Context, c *config.CloudbuildOpts,
) *S3ArtifactStorage {
	s3Client, err := NewS3ClientFromConfig(ctx, c)
	if err != nil {
		log.Fatalf("failed to load s3 config: %s", err)
	}
	return NewS3ArtifactStorage(c.StorageS3Bucket, s3Client)
}

// NewS3ClientFromConfig builds an S3 client for an S3-compatible endpoint.
func NewS3ClientFromConfig(ctx context.Context, c *config.CloudbuildOpts) (*s3.Client, error) {
	cfg, err := awsCfg.LoadDefaultConfig(
		ctx,
		awsCfg.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(
				c.StorageS3AccessKey, c.StorageS3SecretKey, "",
			),
		),
		// Since s3 v1.73 the SDK adds CRC32 checksums to uploads by default,
		// which many S3-compatible providers reject. Only send them when the
		// operation requires it, as before.
		awsCfg.WithRequestChecksumCalculation(aws.RequestChecksumCalculationWhenRequired),
		awsCfg.WithResponseChecksumValidation(aws.ResponseChecksumValidationWhenRequired),
	)
	if err != nil {
		return nil, err
	}
	if cfg.Region == "" {
		cfg.Region = defaultS3Region
	}

	return s3.NewFromConfig(cfg, func(o *s3.Options) {
		if c.StorageS3URL != "" {
			o.BaseEndpoint = aws.String(c.StorageS3URL)
		}
		// An immutable hostname means the bucket must not be prepended to
		// the host, i.e. path-style requests.
		o.UsePathStyle = c.StorageS3HostImmutable
	}), nil
}

func (storage *S3ArtifactStorage) Upload(ctx context.Context, data []byte, fileName string) error {
	input := &s3.PutObjectInput{
		Bucket: aws.String(storage.bucket),
		Key:    aws.String(fileName),
		Body:   bytes.NewReader(data),
		ACL:    "public-read",
	}

	_, err := storage.s3.PutObject(ctx, input)
	return err
}
