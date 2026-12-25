package processor

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/edgetx/cloudbuild/buildlogs"
	"github.com/edgetx/cloudbuild/firmware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errTest = errors.New("test error")

type fakeAPI struct {
	mu         sync.Mutex
	claimErrs  []error
	finishErrs []error
	tasks      []*artifactory.BuildTask
	attempts   int
	results    chan *artifactory.BuildResult
}

func (api *fakeAPI) Claim(ctx context.Context) (*artifactory.BuildTask, error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.claimErrs) > 0 {
		err := api.claimErrs[0]
		api.claimErrs = api.claimErrs[1:]
		return nil, err
	}
	if len(api.tasks) > 0 {
		task := api.tasks[0]
		api.tasks = api.tasks[1:]
		return task, nil
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

func (api *fakeAPI) Finish(_ context.Context, _ string, result *artifactory.BuildResult) error {
	api.attempts++
	if len(api.finishErrs) > 0 {
		err := api.finishErrs[0]
		api.finishErrs = api.finishErrs[1:]
		return err
	}
	api.results <- result
	return nil
}

func testWorker(api *fakeAPI, build buildFunc) *Worker {
	api.results = make(chan *artifactory.BuildResult, 10)
	worker := New(api, "", firmware.Options{})
	worker.retryDelay = time.Millisecond
	worker.build = build
	return worker
}

func echoBuild(_ context.Context, task *artifactory.BuildTask) *artifactory.BuildResult {
	return &artifactory.BuildResult{LeaseID: task.LeaseID, Firmware: []byte(task.Target)}
}

func TestWorkerRetriesAndStops(t *testing.T) {
	api := &fakeAPI{
		claimErrs:  []error{errTest, errTest},
		finishErrs: []error{errTest, errTest},
		tasks:      []*artifactory.BuildTask{{LeaseID: "1", Target: "a"}, {LeaseID: "2", Target: "b"}},
	}
	worker := testWorker(api, echoBuild)
	go worker.Run()
	assert.Equal(t, "1", (<-api.results).LeaseID)
	assert.Equal(t, "2", (<-api.results).LeaseID)

	// stops at once although a claim is waiting
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	require.NoError(t, worker.Stop(ctx))
	assert.Equal(t, 4, api.attempts)
}

func TestWorkerDropsRejectedResult(t *testing.T) {
	api := &fakeAPI{
		finishErrs: []error{ErrRejected},
		tasks:      []*artifactory.BuildTask{{LeaseID: "1"}, {LeaseID: "2"}},
	}
	worker := testWorker(api, echoBuild)
	go worker.Run()
	assert.Equal(t, "2", (<-api.results).LeaseID)
	require.NoError(t, worker.Stop(context.Background()))
	assert.Equal(t, 2, api.attempts)
}

func TestWorkerFinishesJobBeforeStopping(t *testing.T) {
	api := &fakeAPI{tasks: []*artifactory.BuildTask{{LeaseID: "1"}, {LeaseID: "2"}}}
	started, proceed := make(chan struct{}), make(chan struct{})
	worker := testWorker(api, func(ctx context.Context, task *artifactory.BuildTask) *artifactory.BuildResult {
		close(started)
		<-proceed
		return echoBuild(ctx, task)
	})
	go worker.Run()
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	require.Error(t, worker.Stop(ctx))
	close(proceed)
	require.NoError(t, worker.Stop(context.Background()))
	assert.Equal(t, "1", (<-api.results).LeaseID)
	assert.Empty(t, api.results, "no new job after stopping")
}

type fakeSources struct{ err error }

func (sources fakeSources) Download(context.Context, string, string) error { return sources.err }

type fakeBuilder struct {
	bin []byte
	err error
}

func (builder fakeBuilder) PullImage(context.Context, string) error { return nil }

func (builder fakeBuilder) Build(
	context.Context, string, string, string, []firmware.BuildFlag,
) ([]byte, error) {
	return builder.bin, builder.err
}

func TestBuildFirmware(t *testing.T) {
	for name, tc := range map[string]struct {
		sources fakeSources
		builder fakeBuilder
		failed  bool
	}{
		"success":         {builder: fakeBuilder{bin: []byte("fw")}},
		"download failed": {sources: fakeSources{errTest}, builder: fakeBuilder{bin: []byte("fw")}, failed: true},
		"build failed":    {builder: fakeBuilder{bin: []byte("fw"), err: errTest}, failed: true},
		"empty firmware":  {failed: true},
	} {
		t.Run(name, func(t *testing.T) {
			recorder := buildlogs.NewRecorder()
			recorder.AddStdOut("log")
			result := buildFirmware(context.Background(), &artifactory.BuildTask{LeaseID: "1"}, "",
				recorder, tc.sources, tc.builder)
			assert.Equal(t, "1", result.LeaseID)
			assert.Equal(t, "log", result.Log)
			assert.Equal(t, tc.failed, result.Error != "")
			assert.Equal(t, tc.failed, len(result.Firmware) == 0)
		})
	}
}

func TestNewClientNeedsToken(t *testing.T) {
	_, err := NewClient("http://localhost:3000", "", "w0")
	require.ErrorIs(t, err, ErrMissingAPIConfig)
}
