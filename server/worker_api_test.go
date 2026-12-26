package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/edgetx/cloudbuild/auth"
	"github.com/edgetx/cloudbuild/config"
	"github.com/edgetx/cloudbuild/processor"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errSecret = errors.New("password=psw")

type fakeAuth struct{}

func (fakeAuth) Authenticate(accessKey, secretKey string, role auth.Role) (*auth.AuthToken, error) {
	if secretKey != "secret" {
		return nil, auth.ErrAuthenticationFailed
	}
	token := &auth.AuthToken{AccessKey: accessKey, User: "builder", Role: auth.Role(strings.ToLower(accessKey))}
	if accessKey == "LEGACY" {
		token.Role = ""
	}
	if !token.HasRole(role) {
		return nil, auth.ErrWrongRole
	}
	return token, nil
}

type fakeJobs struct {
	task      *artifactory.BuildTask
	err       error
	worker    string
	finished  string
	result    *artifactory.BuildResult
	finishErr error
}

func (jobs *fakeJobs) ClaimBuild(ctx context.Context, worker string) (*artifactory.BuildTask, error) {
	jobs.worker = worker
	if jobs.task == nil && jobs.err == nil {
		<-ctx.Done()
	}
	return jobs.task, jobs.err
}

func (jobs *fakeJobs) FinishBuild(_ context.Context, id string, result *artifactory.BuildResult) error {
	jobs.finished, jobs.result = id, result
	return jobs.finishErr
}

type fakeRegistry struct {
	name        string
	diagnostics string
}

func (registry *fakeRegistry) Heartbeat(name string, diagnostics []byte) error {
	registry.name, registry.diagnostics = name, string(diagnostics)
	return nil
}

func workerServer(t *testing.T, jobs *fakeJobs, registry *fakeRegistry) *httptest.Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := newWorkerAPI(jobs, registry)
	api.claimTimeout = 50 * time.Millisecond
	api.addRoutes(router.Group("/api/worker"), fakeAuth{}, "")
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	return srv
}

func workerClient(t *testing.T, srv *httptest.Server, token string) *processor.Client {
	t.Helper()
	client, err := processor.NewClient(srv.URL, token, "w0")
	require.NoError(t, err)
	return client
}

func TestWorkerRoundTrip(t *testing.T) {
	jobs := &fakeJobs{}
	registry := &fakeRegistry{}
	client := workerClient(t, workerServer(t, jobs, registry), "WORKER-secret")
	ctx := context.Background()

	task, err := client.Claim(ctx)
	require.NoError(t, err)
	assert.Nil(t, task, "no job")
	assert.Equal(t, "builder@w0", jobs.worker)

	jobs.task = &artifactory.BuildTask{JobID: "42", LeaseID: "lease", Target: "tx16s"}
	task, err = client.Claim(ctx)
	require.NoError(t, err)
	assert.Equal(t, jobs.task, task)

	result := &artifactory.BuildResult{LeaseID: "lease", Firmware: []byte{0, 1, 0xff}, Log: "ok"}
	require.NoError(t, client.Finish(ctx, task.JobID, result))
	assert.Equal(t, "42", jobs.finished)
	assert.Equal(t, result, jobs.result)

	require.NoError(t, client.Heartbeat(ctx, []byte(`{"podman_images":3}`)))
	assert.Equal(t, "builder@w0", registry.name)
	assert.JSONEq(t, `{"podman_images":3}`, registry.diagnostics)
	require.NoError(t, client.Heartbeat(ctx, nil))
	assert.Empty(t, registry.diagnostics)
}

func TestWorkerErrors(t *testing.T) {
	jobs := &fakeJobs{}
	client := workerClient(t, workerServer(t, jobs, &fakeRegistry{}), "WORKER-secret")
	ctx := context.Background()

	jobs.err = errSecret
	_, err := client.Claim(ctx)
	require.ErrorIs(t, err, processor.ErrAPI)
	assert.NotContains(t, err.Error(), "psw", "workers don't get internal errors")

	for finishErr, want := range map[error]error{
		artifactory.ErrLeaseLost:     processor.ErrRejected,
		artifactory.ErrBuildNotFound: processor.ErrRejected,
		artifactory.ErrEmptyResult:   processor.ErrRejected,
		errSecret:                    processor.ErrAPI,
	} {
		jobs.finishErr = finishErr
		err := client.Finish(ctx, "42", &artifactory.BuildResult{})
		require.ErrorIs(t, err, want)
		assert.NotContains(t, err.Error(), "psw")
	}
}

func TestWorkerRequestTooLarge(t *testing.T) {
	jobs := &fakeJobs{}
	client := workerClient(t, workerServer(t, jobs, &fakeRegistry{}), "WORKER-secret")
	diagnostics, err := json.Marshal(strings.Repeat("x", maxWorkerRequestSize))
	require.NoError(t, err)
	err = client.Heartbeat(context.Background(), diagnostics)
	require.ErrorIs(t, err, processor.ErrRejected)
	assert.Contains(t, err.Error(), "413")
}

// TestRouteAccess checks who can use which routes, and under which host name.
func TestRouteAccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	app := &Application{auth: fakeAuth{}}
	require.NoError(t, app.addAPIRoutes(router.Group("/api"), &config.CloudbuildOpts{
		AdminHost: "admin.example.org", WorkerHost: "api.internal",
	}))

	admin := [][2]string{
		{"GET", "/api/jobs"},
		{"DELETE", "/api/job/1"},
		{"GET", "/api/logs/1"},
		{"GET", "/api/workers"},
		{"PUT", "/api/targets"},
	}
	worker := [][2]string{
		{"POST", "/api/worker/heartbeat"},
		{"POST", "/api/worker/claim"},
		{"POST", "/api/worker/jobs/1/result"},
	}
	request := func(route [2]string, host, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(
			context.Background(), route[0], route[1], strings.NewReader("no json"))
		req.Host = host
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	status := func(route [2]string, host, token string) int {
		return request(route, host, token).Code
	}

	for _, route := range admin {
		for _, host := range []string{"example.org", "api.internal", ""} {
			assert.Equal(t, http.StatusNotFound, status(route, host, "ADMIN-secret"), "%s on %q", route, host)
		}
		assert.Equal(t, http.StatusUnauthorized, status(route, "admin.example.org", ""), route)
		assert.Equal(t, http.StatusBadRequest, status(route, "admin.example.org", "ADMIN-wrong"), route)
		assert.Equal(t, http.StatusForbidden, status(route, "admin.example.org", "WORKER-secret"), route)
	}
	for _, route := range worker {
		for _, host := range []string{"example.org", "admin.example.org"} {
			assert.Equal(t, http.StatusNotFound, status(route, host, "WORKER-secret"), "%s on %q", route, host)
		}
		assert.Equal(t, http.StatusUnauthorized, status(route, "api.internal", ""), route)
		assert.Equal(t, http.StatusForbidden, status(route, "api.internal", "ADMIN-secret"), route)
		assert.Equal(t, http.StatusForbidden, status(route, "api.internal", "LEGACY-secret"), route)
		// accepted, but the request is invalid
		assert.Equal(t, http.StatusUnprocessableEntity, status(route, "API.internal:3000", "WORKER-secret"), route)
	}
	// both kinds of admin tokens still work: the request gets to the handler
	for _, token := range []string{"ADMIN-secret", "LEGACY-secret"} {
		rec := request([2]string{"PUT", "/api/targets"}, "admin.example.org", token)
		assert.Contains(t, rec.Body.String(), "invalid character", token)
	}
	assert.Equal(t, http.StatusUnprocessableEntity,
		status([2]string{"POST", "/api/jobs"}, "example.org", ""), "public")
}
