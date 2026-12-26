package artifactory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/edgetx/cloudbuild/firmware"
	uuid "github.com/satori/go.uuid"
	log "github.com/sirupsen/logrus"
)

// claimRetryInterval is how often a waiting claim looks for jobs again. New
// jobs wake it up at once, but failed ones are only due after a while.
const claimRetryInterval = 5 * time.Second

var (
	// ErrLeaseLost is returned for results of a job that the worker doesn't
	// hold any more, because it took too long or has been given to another one.
	ErrLeaseLost   = errors.New("job is not assigned to this worker any more")
	ErrEmptyResult = errors.New("result contains neither firmware nor error")
)

// BuildTask is all that a worker gets to know about a job.
type BuildTask struct {
	JobID string `json:"job_id"`
	// LeaseID identifies this attempt and has to be sent back with the result.
	LeaseID        string               `json:"lease_id"`
	CommitHash     string               `json:"commit_hash"`
	Release        string               `json:"release"`
	Target         string               `json:"target"`
	ContainerImage string               `json:"container_image"`
	BuildFlags     []firmware.BuildFlag `json:"build_flags"`
}

// BuildResult is what a worker reports when it is done: either a firmware or
// an error, and the log in both cases.
type BuildResult struct {
	LeaseID  string `json:"lease_id"`
	Firmware []byte `json:"firmware,omitempty"`
	Error    string `json:"error,omitempty"`
	Log      string `json:"log"`
}

func buildTaskFromModel(job *BuildJobModel) (*BuildTask, error) {
	var flags []firmware.BuildFlag
	if err := json.Unmarshal(job.BuildFlags, &flags); err != nil {
		return nil, fmt.Errorf("failed to read build flags: %w", err)
	}
	return &BuildTask{
		JobID:          job.ID.String(),
		LeaseID:        job.LeaseID,
		CommitHash:     job.CommitHash,
		Release:        job.CommitRef,
		Target:         job.Target,
		ContainerImage: job.ContainerImage,
		BuildFlags:     flags,
	}, nil
}

// jobAdded wakes up one waiting worker.
func (artifactory *Artifactory) jobAdded() {
	select {
	case artifactory.newJobs <- struct{}{}:
	default: // enough wake-ups are pending already
	}
}

// ClaimBuild gives the oldest waiting job to the worker. If there is none, it
// waits for one until ctx is done, and then returns nil.
//
// A worker runs one job at a time. If it still holds one, it must have been
// restarted, so that job goes back into the queue.
func (artifactory *Artifactory) ClaimBuild(ctx context.Context, worker string) (*BuildTask, error) {
	if err := artifactory.BuildJobsRepository.ReleaseBuilds(worker); err != nil {
		return nil, err
	}
	for {
		// checked first, so that a job is never given to a worker that is gone
		if ctx.Err() != nil {
			return nil, nil //nolint:nilnil // no job
		}
		job, err := artifactory.BuildJobsRepository.ReservePendingBuild(worker)
		if err != nil {
			return nil, err
		}
		if job != nil {
			metricBuildWait.Observe(job.Waited.Seconds())
			task, err := buildTaskFromModel(job)
			if err != nil {
				return nil, errors.Join(err, artifactory.buildFailed(job, err.Error(), ErrorInternal))
			}
			return task, nil
		}
		select {
		case <-ctx.Done():
		case <-artifactory.newJobs:
		case <-time.After(claimRetryInterval):
		}
	}
}

func (artifactory *Artifactory) buildFailed(job *BuildJobModel, buildLog string, reason BuildErrorType) error {
	err := artifactory.BuildJobsRepository.FinishBuild(job.ID, job.LeaseID, buildLog, nil, reason)
	if err == nil {
		countBuildResult(job, string(reason))
	}
	return err
}

// FinishBuild stores the result of a job claimed with ClaimBuild.
func (artifactory *Artifactory) FinishBuild(ctx context.Context, jobID string, result *BuildResult) error {
	id, err := uuid.FromString(jobID)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrBuildNotFound, err)
	}
	if len(result.Firmware) == 0 && result.Error == "" {
		return ErrEmptyResult
	}
	job, err := artifactory.BuildJobsRepository.FindByID(id)
	if err != nil {
		return err
	}
	if job == nil {
		return ErrBuildNotFound
	}
	if !job.heldWith(result.LeaseID) {
		return ErrLeaseLost
	}

	// The database can't store NUL bytes in a text.
	buildLog := strings.ReplaceAll(result.Log, "\x00", "")
	if result.Error != "" {
		reason := strings.ReplaceAll(result.Error, "\x00", "")
		buildLog += "\n" + reason
		class := ClassifyBuildError(time.Since(job.BuildStartedAt), buildLog)
		log.Infof("build %s failed (%s): %q", jobID, class, reason)
		return artifactory.buildFailed(job, buildLog, class)
	}

	fileName := fmt.Sprintf("%s-%s", job.CommitHash, job.BuildFlagsHash)
	if err := artifactory.ArtifactStorage.Upload(ctx, result.Firmware, fileName); err != nil {
		err = fmt.Errorf("failed to store firmware: %w", err)
		return errors.Join(err, artifactory.buildFailed(job, buildLog+"\n"+err.Error(), ErrorStorage))
	}
	err = artifactory.BuildJobsRepository.FinishBuild(id, result.LeaseID, buildLog, &ArtifactModel{
		BuildJobID: id.String(),
		Slug:       "firmware",
		Filename:   fileName,
		Size:       int64(len(result.Firmware)),
	}, "")
	if err == nil {
		countBuildResult(job, resultSuccess)
	}
	return err
}
