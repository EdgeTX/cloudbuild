package artifactory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/edgetx/cloudbuild/config"
	"github.com/edgetx/cloudbuild/database"
	"github.com/edgetx/cloudbuild/storage"
	"github.com/prometheus/client_golang/prometheus"
	uuid "github.com/satori/go.uuid"
	log "github.com/sirupsen/logrus"
)

var (
	ErrNoArtifactStorage = errors.New("missing artifact storage")
	ErrBuildNotFound     = errors.New("build not found")
)

type Artifactory struct {
	BuildJobsRepository BuildJobsRepository
	ArtifactStorage     storage.Handler
	SourceRepository    string
	BuildContainerImage string
	PrefixURL           *url.URL
	newJobs             chan struct{}
}

func New(
	buildJobsRepository BuildJobsRepository,
	artifactStorage storage.Handler,
	buildContainerImage string,
	sourceRepository string,
	prefixURL *url.URL,
) *Artifactory {
	return &Artifactory{
		BuildJobsRepository: buildJobsRepository,
		ArtifactStorage:     artifactStorage,
		BuildContainerImage: buildContainerImage,
		SourceRepository:    sourceRepository,
		PrefixURL:           prefixURL,
		newJobs:             make(chan struct{}, 64),
	}
}

func NewFromConfig(ctx context.Context, c *config.CloudbuildOpts) (*Artifactory, error) {
	buildJobsRepository, err := NewBuildJobsDBRepositoryFromConfig(c)
	if err != nil {
		return nil, err
	}
	artifactStorage := storage.NewFromConfig(ctx, c)
	if artifactStorage == nil {
		return nil, ErrNoArtifactStorage
	}
	prefixURL, err := url.Parse(c.DownloadURL)
	if err != nil {
		return nil, fmt.Errorf("cannot parse PREFIX_URL: %w", err)
	}
	return New(
		buildJobsRepository,
		artifactStorage,
		c.BuildImage,
		c.SourceRepository,
		prefixURL,
	), nil
}

func (artifactory *Artifactory) ListJobs(query *JobQuery) (*database.Pagination, error) {
	res, err := artifactory.BuildJobsRepository.List(query)
	if err != nil {
		return nil, err
	}

	res.Rows, err = BuildJobsDtoFromInterface(res.Rows, artifactory.PrefixURL)
	return res, err
}

func (artifactory *Artifactory) DeleteJob(ctx context.Context, id string) error {
	uid, err := uuid.FromString(id)
	if err != nil {
		return err
	}
	job, err := artifactory.BuildJobsRepository.FindByID(uid)
	if err != nil {
		return err
	}
	if err := artifactory.BuildJobsRepository.Delete(uid); err != nil {
		return err
	}
	if job == nil {
		return nil
	}
	_, _, err = artifactory.deleteJobFiles(ctx, job)
	return err
}

func (artifactory *Artifactory) GetBuild(request *BuildRequest) (*BuildJobDto, error) {
	buildJob, err := artifactory.BuildJobsRepository.Get(request)
	if err != nil {
		return nil, err
	}
	if buildJob == nil {
		return nil, ErrBuildNotFound
	}

	return BuildJobDtoFromModel(buildJob, artifactory.PrefixURL)
}

func (artifactory *Artifactory) GetLogs(jobID string) (*[]AuditLogDto, error) {
	uid, err := uuid.FromString(jobID)
	if err != nil {
		return nil, err
	}

	logs, err := artifactory.BuildJobsRepository.GetLogs(uid)
	if err != nil {
		return nil, err
	}

	auditLogs := make([]AuditLogDto, 0)
	for i := range *logs {
		auditLogs = append(auditLogs, AuditLogDtoFromModel(&(*logs)[i]))
	}

	return &auditLogs, nil
}

// addErrorType is for jobs that failed before errors were stored.
func (artifactory *Artifactory) addErrorType(job *BuildJobModel) error {
	if job.ErrorType != "" {
		return nil
	}
	logs, err := artifactory.BuildJobsRepository.GetLogs(job.ID)
	if err != nil {
		return fmt.Errorf("failed to read build logs: %w", err)
	}
	job.ErrorType = lastBuildError(job, *logs)
	return artifactory.BuildJobsRepository.SetErrorType(job.ID, job.ErrorType)
}

func (artifactory *Artifactory) restartFailedJob(requesterIP string, job *BuildJobModel) error {
	job.AuditLogs = append(job.AuditLogs, AuditLogModel{
		RequestIP: requesterIP,
		From:      BuildError,
		To:        WaitingForBuild,
	})
	job.Status = WaitingForBuild
	job.ErrorType = ""
	if job.BuildAttempts >= MaxBuildAttempts {
		job.BuildAttempts = 0
	}

	if err := artifactory.BuildJobsRepository.Save(job); err != nil {
		return err
	}
	artifactory.jobAdded()
	return nil
}

func (artifactory *Artifactory) CreateBuildJob(
	requesterIP string, request *BuildRequest,
) (*BuildJobDto, error) {
	job, outcome, err := artifactory.findOrCreateJob(requesterIP, request)
	if err != nil {
		return nil, err
	}
	dto, err := BuildJobDtoFromModel(job, artifactory.PrefixURL)
	if err != nil {
		return nil, err
	}
	dto.Outcome = outcome
	return dto, nil
}

// requestExisting builds a failed job again if that may help.
func (artifactory *Artifactory) requestExisting(
	requesterIP string, job *BuildJobModel,
) (RequestOutcome, error) {
	if job.Status != BuildError {
		return outcomeOfExisting(job), nil
	}
	if err := artifactory.addErrorType(job); err != nil {
		return "", err
	}
	if !job.canRetry() {
		return outcomeOfExisting(job), nil
	}
	return OutcomeRetry, artifactory.restartFailedJob(requesterIP, job)
}

func (artifactory *Artifactory) findOrCreateJob(
	requesterIP string, request *BuildRequest,
) (*BuildJobModel, RequestOutcome, error) {
	job, err := artifactory.BuildJobsRepository.Get(request)
	if err != nil {
		return nil, "", fmt.Errorf("failed to check for existing build: %w", err)
	}

	if job != nil {
		outcome, err := artifactory.requestExisting(requesterIP, job)
		return job, outcome, err
	}

	buildFlags, err := request.GetBuildFlags()
	if err != nil {
		return nil, "", fmt.Errorf("failed to get build flags: %w", err)
	}
	optFlagsJSON, err := json.Marshal(request.Flags)
	if err != nil {
		return nil, "", fmt.Errorf("failed to marshal option flags: %w", err)
	}
	buildFlagsJSON, err := json.Marshal(buildFlags)
	if err != nil {
		return nil, "", fmt.Errorf("failed to marshal build flags: %w", err)
	}

	buildContainer := request.GetBuildContainerImage()
	if len(buildContainer) == 0 {
		buildContainer = artifactory.BuildContainerImage
	}

	job, err = artifactory.BuildJobsRepository.Create(BuildJobModel{
		Status:         WaitingForBuild,
		CommitRef:      request.Release,
		CommitHash:     request.GetCommitHash(),
		Target:         request.Target,
		Flags:          optFlagsJSON,
		BuildFlags:     buildFlagsJSON,
		ContainerImage: buildContainer,
		BuildFlagsHash: request.HashTargetAndFlags(),
		AuditLogs: []AuditLogModel{
			{
				RequestIP: requesterIP,
				From:      VoidStatus,
				To:        WaitingForBuild,
			},
		},
	})
	if err != nil {
		return nil, "", err
	}
	artifactory.jobAdded()

	return job, OutcomeNew, nil
}

func (artifactory *Artifactory) RunGarbageCollector() {
	jobsRepo := artifactory.BuildJobsRepository
	for {
		if lost, err := jobsRepo.TimeoutBuilds(MaxBuildDuration + resultGracePeriod); err == nil {
			metricBuildLost.Add(float64(lost))
		}
		time.Sleep(time.Second * 1)
	}
}

func (artifactory *Artifactory) RunMetrics(
	queued, building, failed prometheus.Gauge,
) {
	log.Debugln("Start RunMetrics")
	jobsRepo := artifactory.BuildJobsRepository
	for {
		jobsRepo.UpdateMetrics(queued, building, failed)
		time.Sleep(time.Second * 30)
	}
}
