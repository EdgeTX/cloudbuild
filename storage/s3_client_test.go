package storage_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/edgetx/cloudbuild/config"
	"github.com/edgetx/cloudbuild/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type capturedRequest struct {
	method string
	host   string
	path   string
	header http.Header
	body   string
}

// newS3TestServer stands in for an S3-compatible endpoint and records the
// last request it received.
func newS3TestServer(t *testing.T) (*httptest.Server, *capturedRequest) {
	t.Helper()
	got := &capturedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*got = capturedRequest{
			method: r.Method,
			host:   r.Host,
			path:   r.URL.Path,
			header: r.Header.Clone(),
			body:   string(body),
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func s3TestOpts(url string, immutable bool) *config.CloudbuildOpts {
	return &config.CloudbuildOpts{
		StorageS3Bucket:        "test-bucket",
		StorageS3URL:           url,
		StorageS3HostImmutable: immutable,
		StorageS3AccessKey:     "access",
		StorageS3SecretKey:     "secret",
	}
}

// isolateAWSEnv keeps the AWS settings of the host out of the test.
func isolateAWSEnv(t *testing.T) {
	t.Helper()
	t.Setenv("AWS_REGION", "")
	t.Setenv("AWS_DEFAULT_REGION", "")
	t.Setenv("AWS_CONFIG_FILE", "/nonexistent")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/nonexistent")
}

func TestS3ClientUploadToCompatibleEndpoint(t *testing.T) {
	isolateAWSEnv(t)

	srv, got := newS3TestServer(t)
	opts := s3TestOpts(srv.URL, true)

	client, err := storage.NewS3ClientFromConfig(context.Background(), opts)
	require.NoError(t, err)

	s := storage.NewS3ArtifactStorage(opts.StorageS3Bucket, client)
	require.NoError(t, s.Upload(context.Background(), []byte("firmware"), "fw.bin"))

	assert.Equal(t, http.MethodPut, got.method)
	// Immutable host => path-style: bucket in the path, host untouched.
	assert.Equal(t, strings.TrimPrefix(srv.URL, "http://"), got.host)
	assert.Equal(t, "/test-bucket/fw.bin", got.path)
	assert.Equal(t, "public-read", got.header.Get("X-Amz-Acl"))
	assert.Equal(t, "firmware", got.body)

	// No default flexible checksums / aws-chunked trailers, which many
	// S3-compatible providers reject.
	for name := range got.header {
		assert.False(t, strings.HasPrefix(strings.ToLower(name), "x-amz-checksum-"),
			"unexpected checksum header %s", name)
	}
	assert.Empty(t, got.header.Get("X-Amz-Sdk-Checksum-Algorithm"))
	assert.Empty(t, got.header.Get("X-Amz-Trailer"))
	assert.NotContains(t, got.header.Get("Content-Encoding"), "aws-chunked")

	// Region falls back to us-east-1 when none is configured.
	assert.Contains(t, got.header.Get("Authorization"), "/us-east-1/s3/aws4_request")
}

// The default (EBUILD_S3_URL_IMMUTABLE unset) is virtual-host style: the
// bucket is prepended to the host and does not appear in the path.
func TestS3ClientUploadVirtualHostStyle(t *testing.T) {
	isolateAWSEnv(t)

	srv, got := newS3TestServer(t)
	opts := s3TestOpts("http://s3.example.test", false)

	client, err := storage.NewS3ClientFromConfig(context.Background(), opts)
	require.NoError(t, err)

	// Send every request to the test server, whatever its hostname.
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	client = s3.New(client.Options(), func(o *s3.Options) {
		o.HTTPClient = &http.Client{Transport: transport}
	})

	s := storage.NewS3ArtifactStorage(opts.StorageS3Bucket, client)
	require.NoError(t, s.Upload(context.Background(), []byte("firmware"), "fw.bin"))

	assert.Equal(t, http.MethodPut, got.method)
	assert.Equal(t, "test-bucket.s3.example.test", got.host)
	assert.Equal(t, "/fw.bin", got.path)
	assert.Equal(t, "firmware", got.body)
}
