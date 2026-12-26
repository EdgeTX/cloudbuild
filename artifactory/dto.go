package artifactory

import (
	"time"

	"github.com/edgetx/cloudbuild/firmware"
)

// RequestOutcome tells what a request for a build led to.
type RequestOutcome string

const (
	OutcomeReady   RequestOutcome = "ready"   // had been built already
	OutcomeNew     RequestOutcome = "new"     // has to be built
	OutcomePending RequestOutcome = "pending" // somebody else is waiting for it, too
	OutcomeRetry   RequestOutcome = "retry"   // failed before, is built again
	OutcomeFailed  RequestOutcome = "failed"  // failed before, is not built again
)

func outcomeOfExisting(job *BuildJobModel) RequestOutcome {
	switch job.Status {
	case BuildSuccess:
		return OutcomeReady
	case BuildError:
		return OutcomeFailed
	case VoidStatus, WaitingForBuild, BuildInProgress:
	}
	return OutcomePending
}

type BuildJobDto struct {
	// Outcome is only set in the answer to a request.
	Outcome RequestOutcome `json:"-"`

	ID     string      `json:"id"`
	Status BuildStatus `json:"status"`
	// Why the build failed: for programs, and as an English text for users.
	ErrorType BuildErrorType `json:"error_type,omitempty"`
	Error     string         `json:"error,omitempty"`

	// Worker is only shown to administrators.
	Worker string `json:"worker,omitempty"`

	BuildAttempts  int64                `json:"build_attempts"`
	CommitHash     string               `json:"commit_hash"`
	CommitRef      string               `json:"release"`
	Target         string               `json:"target"`
	Flags          []OptionFlag         `json:"flags"`
	BuildFlags     []firmware.BuildFlag `json:"build_flags"`
	Artifacts      []ArtifactDto        `json:"artifacts,omitempty"`
	AuditLogs      []AuditLogDto        `json:"build_logs,omitempty"`
	ContainerImage string               `json:"container_image"`
	BuildFlagsHash string               `json:"build_flags_hash"`
	BuildStartedAt time.Time            `json:"build_started_at"`
	BuildEndedAt   time.Time            `json:"build_ended_at"`
	CreatedAt      time.Time            `json:"created_at"`
	UpdatedAt      time.Time            `json:"updated_at"`
}

type ArtifactDto struct {
	ID          string    `json:"id"`
	Slug        string    `json:"slug"`
	DownloadURL string    `json:"download_url"`
	Size        int64     `json:"size"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type AuditLogDto struct {
	ID        string      `json:"id"`
	From      BuildStatus `json:"from"`
	To        BuildStatus `json:"to"`
	StdOut    string      `json:"std_out"`
	CreatedAt time.Time   `json:"created_at"`
	UpdatedAt time.Time   `json:"updated_at"`
}
