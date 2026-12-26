package artifactory

import (
	"strings"
	"time"

	"github.com/edgetx/cloudbuild/config"
	"github.com/edgetx/cloudbuild/database"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus"
	uuid "github.com/satori/go.uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// retryBackoff is how long a failed job waits before it is built again.
const retryBackoff = time.Minute

type BuildJobsRepository interface {
	Get(request *BuildRequest) (*BuildJobModel, error)
	List(query *JobQuery) (*database.Pagination, error)
	Delete(id uuid.UUID) error
	FindByID(ID uuid.UUID) (*BuildJobModel, error)
	GetLogs(ID uuid.UUID) (*[]AuditLogModel, error)
	Create(model BuildJobModel) (*BuildJobModel, error)
	Save(model *BuildJobModel) error
	ReservePendingBuild(worker string) (*BuildJobModel, error)
	ReleaseBuilds(worker string) error
	FinishBuild(id uuid.UUID, leaseID, buildLog string, artifact *ArtifactModel, reason BuildErrorType) error
	SetErrorType(id uuid.UUID, reason BuildErrorType) error
	TimeoutBuilds(timeout time.Duration) (int64, error)
	UpdateMetrics(queued, building, failed prometheus.Gauge)
	ListExpired(policy *RetentionPolicy, now time.Time) ([]BuildJobModel, error)
	DeleteExpired(policy *RetentionPolicy, now time.Time, limit int) ([]BuildJobModel, error)
	ListArtifactFiles() (map[string]struct{}, error)
	IsArtifactFile(fileName string) (bool, error)
}

type BuildJobsDBRepository struct {
	db *gorm.DB
}

func NewBuildJobsDBRepository(db *gorm.DB) *BuildJobsDBRepository {
	return &BuildJobsDBRepository{
		db: db,
	}
}

func NewBuildJobsDBRepositoryFromConfig(c *config.CloudbuildOpts) (*BuildJobsDBRepository, error) {
	db, err := database.New(c.DatabaseDSN)
	if err != nil {
		return nil, err
	}
	return NewBuildJobsDBRepository(db), nil
}

func (repository *BuildJobsDBRepository) Get(request *BuildRequest) (*BuildJobModel, error) {
	var buildJob BuildJobModel
	err := repository.db.Where(&BuildJobModel{
		CommitHash:     request.GetCommitHash(),
		Target:         request.Target,
		BuildFlagsHash: request.HashTargetAndFlags(),
	}).Preload("Artifacts").First(&buildJob).Error

	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return &buildJob, nil
}

func (repository *BuildJobsDBRepository) FindByID(id uuid.UUID) (*BuildJobModel, error) {
	var buildJob BuildJobModel
	err := repository.db.Where(&BuildJobModel{
		ID: id,
	}).Preload("Artifacts").First(&buildJob).Error

	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return &buildJob, nil
}

func (repository *BuildJobsDBRepository) GetLogs(id uuid.UUID) (*[]AuditLogModel, error) {
	logs := make([]AuditLogModel, 0)
	err := repository.db.Where(&AuditLogModel{
		BuildJobID: id.String(),
	}).Find(&logs).Error
	if err != nil {
		return nil, err
	}
	return &logs, nil
}

var statusLookup = map[string]interface{}{
	"all":         "",
	"success":     string(BuildSuccess),
	"error":       string(BuildError),
	"queued":      string(WaitingForBuild),
	"building":    string(BuildInProgress),
	"in-progress": []string{string(WaitingForBuild), string(BuildInProgress)},
}

// statusServerError stands for builds that failed because of a problem on our
// side. If the reason isn't known, they are left out.
const statusServerError = "server-error"

func jobQueryClause(query *JobQuery) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		if query.Status != "" {
			status, ok := statusLookup[query.Status]
			if ok && status != "" {
				db = db.Where("status IN (?)", status)
			}
		}
		if query.Status == statusServerError {
			db = db.Where("status = ? AND error_type <> '' AND error_type NOT IN ?", BuildError, permanentErrors)
		}
		if query.Target != "" {
			targets := strings.Split(query.Target, ",")
			db = db.Where("target IN(?)", targets)
		}
		if query.Release != "" {
			refs := strings.Split(query.Release, ",")
			db = db.Where("commit_ref IN(?)", refs)
		}
		if query.Sha != "" {
			shas := strings.Split(query.Sha, ",")
			db = db.Where("commit_hash IN(?)", shas)
		}
		if query.NotSha != "" {
			shas := strings.Split(query.NotSha, ",")
			db = db.Where("commit_hash NOT IN(?)", shas)
		}
		return db
	}
}

func (repository *BuildJobsDBRepository) List(query *JobQuery) (*database.Pagination, error) {
	if err := query.Validate(); err != nil {
		return nil, err
	}

	var jobs []BuildJobModel
	tx := repository.db.Preload("Artifacts").Scopes(jobQueryClause(query))
	err := tx.Scopes(
		database.Paginate(
			&BuildJobModel{}, query, tx,
		),
	).Find(&jobs).Error

	res := query.Pagination
	res.Rows = &jobs
	return &res, err
}

func (repository *BuildJobsDBRepository) Delete(id uuid.UUID) error {
	return repository.db.Select(clause.Associations).Delete(&BuildJobModel{ID: id}).Error
}

func (repository *BuildJobsDBRepository) Create(model BuildJobModel) (*BuildJobModel, error) {
	err := repository.db.Session(
		&gorm.Session{FullSaveAssociations: true},
	).Create(&model).Error
	if err != nil {
		return nil, errors.Wrap(err, "failed to create build job")
	}
	return &model, nil
}

// attemptEnded is what changes in a job when an attempt to build it ends. The
// lease is removed, so that a late result is refused. The reason is empty if the
// build was successful.
func attemptEnded(status BuildStatus, reason BuildErrorType) map[string]any {
	return map[string]any{"status": status, "error_type": reason, "lease_id": "", endedColumn: time.Now()}
}

// TimeoutBuilds gives up on jobs whose worker hasn't reported a result in time.
// It returns their number.
func (repository *BuildJobsDBRepository) TimeoutBuilds(timeout time.Duration) (int64, error) {
	res := repository.db.Model(&BuildJobModel{}).
		Where("status = ? AND build_started_at < ?", BuildInProgress, time.Now().Add(-timeout)).
		Updates(attemptEnded(BuildError, ErrorInternal))
	return res.RowsAffected, res.Error
}

// ReservePendingBuild assigns the job that has been waiting longest to the
// worker. It returns nil if there is none.
func (repository *BuildJobsDBRepository) ReservePendingBuild(worker string) (*BuildJobModel, error) {
	var buildJob *BuildJobModel
	err := repository.db.Transaction(func(tx *gorm.DB) error {
		var jobs []BuildJobModel
		now := time.Now()
		err := tx.
			Where("status = ? AND build_ended_at < ?", WaitingForBuild, now.Add(-retryBackoff)).
			// set when the job was created or restarted
			Order("updated_at").
			Limit(1).
			Find(&jobs).Error
		if err != nil || len(jobs) == 0 {
			return err
		}
		job := &jobs[0]
		job.Waited = now.Sub(job.UpdatedAt)
		job.Status = BuildInProgress
		job.Worker = worker
		job.LeaseID = uuid.NewV4().String()
		job.BuildAttempts++
		job.BuildStartedAt = now
		err = tx.Model(job).
			Select("Status", "Worker", "LeaseID", "BuildAttempts", "BuildStartedAt").
			Updates(job).Error
		if err != nil {
			return err
		}
		buildJob = job
		return tx.Omit(clause.Associations).Create(&AuditLogModel{
			BuildJobID: job.ID.String(),
			From:       WaitingForBuild,
			To:         BuildInProgress,
		}).Error
	})
	if err != nil {
		return nil, errors.Wrap(err, "failed to reserve job for build")
	}
	return buildJob, nil
}

// ReleaseBuilds puts unfinished jobs of a worker back into the queue. Jobs
// without attempts left have failed.
func (repository *BuildJobsDBRepository) ReleaseBuilds(worker string) error {
	return repository.db.Transaction(func(tx *gorm.DB) error {
		// Workers that access the database themselves don't set a lease.
		held := tx.
			Where("worker = ? AND status = ? AND lease_id <> ''", worker, BuildInProgress).
			Session(&gorm.Session{})
		err := held.Model(&BuildJobModel{}).
			Where("build_attempts >= ?", MaxBuildAttempts).
			Updates(attemptEnded(BuildError, ErrorInternal)).Error
		if err != nil {
			return err
		}
		return held.Model(&BuildJobModel{}).
			Updates(map[string]any{"status": WaitingForBuild, "lease_id": ""}).Error
	})
}

// SetErrorType adds the reason to a failed job, unless it was started again.
func (repository *BuildJobsDBRepository) SetErrorType(id uuid.UUID, reason BuildErrorType) error {
	return repository.db.Model(&BuildJobModel{}).
		Where("id = ? AND status = ?", id, BuildError).
		UpdateColumn("error_type", reason).Error
}

// FinishBuild ends an attempt, successfully if there is an artifact, and
// otherwise for the given reason.
func (repository *BuildJobsDBRepository) FinishBuild(
	id uuid.UUID, leaseID, buildLog string, artifact *ArtifactModel, reason BuildErrorType,
) error {
	status := BuildError
	if artifact != nil {
		status = BuildSuccess
	}
	return repository.db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&BuildJobModel{}).
			Where("id = ? AND lease_id = ? AND status = ?", id, leaseID, BuildInProgress).
			Updates(attemptEnded(status, reason))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrLeaseLost
		}
		if artifact != nil {
			if err := tx.Omit(clause.Associations).Create(artifact).Error; err != nil {
				return err
			}
		}
		return tx.Omit(clause.Associations).Create(&AuditLogModel{
			BuildJobID: id.String(),
			From:       BuildInProgress,
			To:         status,
			StdOut:     buildLog,
		}).Error
	})
}

func (repository *BuildJobsDBRepository) Save(model *BuildJobModel) error {
	return repository.db.Session(
		&gorm.Session{FullSaveAssociations: true},
	).Save(model).Error
}

func countRequestsByStatus(status interface{}) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		return db.Model(&BuildJobModel{}).Where(
			"status = ?", status,
		)
	}
}

func updateMetricsByStatus(db *gorm.DB, gauge prometheus.Gauge, status interface{}) {
	var count int64
	err := db.Scopes(countRequestsByStatus(status)).Count(&count).Error
	if err != nil {
		log.Errorf("failed to query: %s", err.Error())
	}
	gauge.Set(float64(count))
}

func (repository *BuildJobsDBRepository) UpdateMetrics(
	queued, building, failed prometheus.Gauge,
) {
	log.Debugln("UpdateMetrics")
	updateMetricsByStatus(repository.db, queued, WaitingForBuild)
	updateMetricsByStatus(repository.db, building, BuildInProgress)
	updateMetricsByStatus(repository.db, failed, BuildError)

	var files struct{ Count, Size int64 }
	err := repository.db.Model(&ArtifactModel{}).
		Select("COUNT(*) AS count, COALESCE(SUM(size), 0) AS size").Scan(&files).Error
	if err != nil {
		log.Errorf("failed to query: %s", err)
		return
	}
	metricFirmwareFiles.Set(float64(files.Count))
	metricFirmwareBytes.Set(float64(files.Size))
}
