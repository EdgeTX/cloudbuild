package processor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/edgetx/cloudbuild/buildlogs"
	"github.com/edgetx/cloudbuild/firmware"
	"github.com/edgetx/cloudbuild/source"
	"github.com/pkg/errors"
	log "github.com/sirupsen/logrus"
)

// API is what a worker needs from the build server.
type API interface {
	Claim(ctx context.Context) (*artifactory.BuildTask, error)
	Finish(ctx context.Context, jobID string, result *artifactory.BuildResult) error
}

type buildFunc func(ctx context.Context, task *artifactory.BuildTask) *artifactory.BuildResult

type Worker struct {
	api       API
	sourceURL string
	buildOpts firmware.Options

	build      buildFunc
	retryDelay time.Duration
	stop       context.CancelFunc
	stopped    context.Context
	done       chan struct{}
}

func New(api API, sourceURL string, buildOpts firmware.Options) *Worker {
	stopped, stop := context.WithCancel(context.Background())
	worker := &Worker{
		api:        api,
		sourceURL:  sourceURL,
		buildOpts:  buildOpts,
		retryDelay: 5 * time.Second,
		stop:       stop,
		stopped:    stopped,
		done:       make(chan struct{}),
	}
	worker.build = worker.buildTask
	return worker
}

const (
	sourceDirParent  = "/tmp"
	sourceDirPattern = "source*"

	// jobCleanupGracePeriod is how long to wait, after a job timed out,
	// for the build to stop and clean up before moving on.
	jobCleanupGracePeriod = 2 * time.Minute

	// reportTimeout is how long to try to deliver a result.
	reportTimeout = 3 * time.Minute
)

// removeSourceDir deletes a build working directory. If a plain removal
// fails (e.g. files owned by a sub-UID created inside the build container),
// it retries from within podman's user namespace.
func removeSourceDir(dir string) {
	err := os.RemoveAll(dir)
	if err == nil {
		return
	}
	log.Warnf("failed to remove source dir %s: %s, retrying with podman unshare", dir, err)

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	output, err := exec.CommandContext(ctx, "podman", "unshare", "rm", "-rf", dir).CombinedOutput()
	if err != nil {
		log.Errorf("failed to remove source dir %s: %s: %s", dir, err, output)
	}
}

// CleanupStaleBuilds removes everything previous worker runs may have left
// behind: build containers, their volumes and source directories.
// It must be called before the worker starts processing jobs.
func CleanupStaleBuilds(ctx context.Context) {
	firmware.CleanupStaleContainers(ctx)

	dirs, err := filepath.Glob(filepath.Join(sourceDirParent, sourceDirPattern))
	if err != nil {
		log.Errorf("failed to list stale source dirs: %s", err)
		return
	}
	for _, dir := range dirs {
		log.Infof("removing stale source dir %s", dir)
		removeSourceDir(dir)
	}
}

// buildFirmware downloads the source code and builds the task.
func buildFirmware(
	ctx context.Context,
	task *artifactory.BuildTask,
	sourceURL string,
	recorder *buildlogs.Recorder,
	sources source.Downloader,
	builder firmware.Builder,
) *artifactory.BuildResult {
	result := &artifactory.BuildResult{LeaseID: task.LeaseID}
	err := sources.Download(ctx, sourceURL, task.CommitHash)
	if err == nil {
		result.Firmware, err = builder.Build(
			ctx, task.ContainerImage, task.Target, task.Release, task.BuildFlags)
	}
	switch {
	case err != nil:
		result.Firmware = nil
		result.Error = err.Error()
	case len(result.Firmware) == 0:
		result.Error = "the build created an empty firmware"
	}
	result.Log = recorder.Logs()
	return result
}

func (worker *Worker) buildTask(
	ctx context.Context, task *artifactory.BuildTask,
) *artifactory.BuildResult {
	sourceDir, err := os.MkdirTemp(sourceDirParent, sourceDirPattern)
	if err != nil {
		return &artifactory.BuildResult{
			LeaseID: task.LeaseID,
			Error:   "failed to create source dir: " + err.Error(),
		}
	}
	defer removeSourceDir(sourceDir)

	recorder := buildlogs.NewRecorder()
	return buildFirmware(ctx, task, worker.sourceURL, recorder,
		source.NewGitDownloader(sourceDir, recorder),
		firmware.NewBuilder(sourceDir, recorder, worker.buildOpts))
}

func (worker *Worker) executeTask(task *artifactory.BuildTask) *artifactory.BuildResult {
	ctx, cancel := context.WithTimeout(context.Background(), artifactory.MaxBuildDuration)
	defer cancel()
	defer countJobProcessed()

	resultCh := make(chan *artifactory.BuildResult, 1)
	go func() { resultCh <- worker.build(ctx, task) }()

	select {
	case result := <-resultCh: // finished normally
		return result
	case <-ctx.Done(): // timeout
		log.Errorf("job %s timed out!", task.JobID)
	}

	// Wait for the build to stop its container and remove its source dir,
	// so that it neither leaks disk space nor competes with the next job.
	select {
	case result := <-resultCh:
		log.Infof("cleaned up timed out job %s", task.JobID)
		return result
	case <-time.After(jobCleanupGracePeriod):
		log.Errorf("job %s still running %s after timeout, giving up", task.JobID, jobCleanupGracePeriod)
		return &artifactory.BuildResult{LeaseID: task.LeaseID, Error: "build timed out"}
	}
}

// report delivers a result, and keeps trying for a while if the API can't be
// reached.
func (worker *Worker) report(task *artifactory.BuildTask, result *artifactory.BuildResult) {
	ctx, cancel := context.WithTimeout(context.Background(), reportTimeout)
	defer cancel()
	for {
		err := worker.api.Finish(ctx, task.JobID, result)
		if err == nil {
			log.Infof("processed job %s, error: %q", task.JobID, result.Error)
			return
		}
		log.Errorf("failed to report the result of job %s: %s", task.JobID, err)
		if errors.Is(err, ErrRejected) || !sleep(ctx, worker.retryDelay) {
			return
		}
	}
}

// sleep returns false if ctx was done first.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (worker *Worker) PullImage(ctx context.Context, buildImage string) error {
	/*
		We do this so actual build process is faster because of the cached build image
	*/
	recorder := buildlogs.NewRecorder()
	firmwareBuilder := firmware.NewBuilder("/tmp", recorder, worker.buildOpts)
	ctx, cancel := context.WithTimeout(ctx, artifactory.MaxBuildDuration)
	defer cancel()

	log.Infof("Will pull current build image for cache")
	err := firmwareBuilder.PullImage(ctx, buildImage)
	if err != nil {
		log.Errorf("pull image logs: %s", recorder.Logs())
	}
	return err
}

// Run builds one job after the other until Stop is called.
func (worker *Worker) Run() {
	defer close(worker.done)
	for worker.stopped.Err() == nil {
		task, err := worker.api.Claim(worker.stopped)
		if err != nil {
			if worker.stopped.Err() == nil {
				log.Errorf("failed to get a job: %s", err)
				sleep(worker.stopped, worker.retryDelay)
			}
			continue
		}
		if task != nil {
			log.Infof("starting job %s: %s %s", task.JobID, task.Release, task.Target)
			worker.report(task, worker.executeTask(task))
		}
	}
}

// Stop makes Run return after the current job, and waits for it.
func (worker *Worker) Stop(ctx context.Context) error {
	worker.stop()
	log.Info("Waiting for processor shutdown...")
	select {
	case <-ctx.Done():
		return errors.New("failed to shutdown worker in time")
	case <-worker.done:
		return nil
	}
}
