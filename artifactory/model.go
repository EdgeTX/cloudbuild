package artifactory

import (
	"time"

	"github.com/edgetx/cloudbuild/database"
	uuid "github.com/satori/go.uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type BuildStatus string

const (
	VoidStatus      BuildStatus = "VOID"
	WaitingForBuild BuildStatus = "WAITING_FOR_BUILD"
	BuildInProgress BuildStatus = "BUILD_IN_PROGRESS"
	BuildSuccess    BuildStatus = "BUILD_SUCCESS"
	BuildError      BuildStatus = "BUILD_ERROR"
)

type BuildErrorType string

const (
	MaxBuildAttempts = 3
	MaxBuildDuration = time.Minute * 15
	// resultGracePeriod is what a worker gets on top to clean up and report.
	resultGracePeriod = time.Minute * 5
	// retryPause is how long a build isn't tried again after MaxBuildAttempts.
	retryPause = time.Hour
)

type BuildJobModel struct {
	ID             uuid.UUID   `gorm:"type:uuid;primary_key;"`
	Status         BuildStatus `gorm:"index:build_job_status_idx"`
	BuildAttempts  int64
	CommitHash     string `gorm:"index:commit_hash_idx"`
	CommitRef      string `gorm:"index:commit_ref_idx"`
	Target         string `gorm:"index:target_idx"`
	Flags          datatypes.JSON
	BuildFlags     datatypes.JSON
	ContainerImage string
	BuildFlagsHash string          `gorm:"index:build_flags_hash_idx"`
	Artifacts      []ArtifactModel `gorm:"foreignKey:BuildJobID;constraint:OnDelete:CASCADE"`
	AuditLogs      []AuditLogModel `gorm:"foreignKey:BuildJobID;constraint:OnDelete:CASCADE"`
	// Worker is the last one that got the job. LeaseID identifies its attempt
	// and is only set while the job is being built.
	Worker  string
	LeaseID string
	// ErrorType is only set for failed builds.
	ErrorType      BuildErrorType
	BuildStartedAt time.Time
	BuildEndedAt   time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
	// Waited is only set by ReservePendingBuild.
	Waited time.Duration `gorm:"-"`
}

func (BuildJobModel) TableName() string {
	return "build_jobs"
}

// heldWith tells whether the job is being built under the given lease.
func (base *BuildJobModel) heldWith(leaseID string) bool {
	return base.Status == BuildInProgress && leaseID != "" && base.LeaseID == leaseID
}

// canRetry tells whether to build a failed job again when somebody asks for it.
// That is pointless if the source is the reason, as it doesn't change.
func (base *BuildJobModel) canRetry() bool {
	return !base.ErrorType.permanent() &&
		(base.BuildAttempts < MaxBuildAttempts || time.Since(base.BuildEndedAt) > retryPause)
}

func (base *BuildJobModel) BeforeCreate(db *gorm.DB) error {
	base.ID = uuid.NewV4()
	return nil
}

type ArtifactModel struct {
	ID         uuid.UUID `gorm:"type:uuid;primary_key;"`
	Slug       string
	BuildJobID string        `gorm:"index"`
	BuildJob   BuildJobModel `gorm:"foreignKey:BuildJobID"`
	Filename   string
	Size       int64
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func (ArtifactModel) TableName() string {
	return "artifacts"
}

func (base *ArtifactModel) BeforeCreate(db *gorm.DB) error {
	base.ID = uuid.NewV4()
	return nil
}

type AuditLogModel struct {
	ID         uuid.UUID     `gorm:"type:uuid;primary_key;"`
	BuildJobID string        `gorm:"index"`
	BuildJob   BuildJobModel `gorm:"foreignKey:BuildJobID"`
	RequestIP  string
	From       BuildStatus
	To         BuildStatus
	StdOut     string
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func (AuditLogModel) TableName() string {
	return "audit_logs"
}

func (base *AuditLogModel) BeforeCreate(db *gorm.DB) error {
	base.ID = uuid.NewV4()
	return nil
}

func init() {
	database.RegisterModels(
		&BuildJobModel{},
		&ArtifactModel{},
		&AuditLogModel{},
	)
}
