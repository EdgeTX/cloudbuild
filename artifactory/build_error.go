package artifactory

import (
	"regexp"
	"slices"
	"time"
)

// Reasons for failed builds.
const (
	ErrorTooBig   BuildErrorType = "too_big"       // doesn't fit into the flash or RAM of the radio
	ErrorCompile  BuildErrorType = "compile_error" // the source doesn't compile with these options
	ErrorLink     BuildErrorType = "link_error"
	ErrorTimeout  BuildErrorType = "timeout"
	ErrorSource   BuildErrorType = "source_missing" // like a new submodule that a git mirror doesn't have
	ErrorDownload BuildErrorType = "download"       // of the source or the build image
	ErrorDisk     BuildErrorType = "disk_full"
	ErrorMemory   BuildErrorType = "out_of_memory"
	ErrorStorage  BuildErrorType = "storage" // the firmware could not be stored
	ErrorInternal BuildErrorType = "internal"
	ErrorOther    BuildErrorType = "other"
)

var (
	terminalCodes = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

	// The first match counts. Problems of the server come first, because the
	// compiler reports them like errors in the source.
	buildErrorPatterns = []struct {
		reason  BuildErrorType
		pattern *regexp.Regexp
	}{
		{ErrorDisk, regexp.MustCompile(`No space left on device`)},
		{ErrorMemory, regexp.MustCompile(
			`Cannot allocate memory|virtual memory exhausted|Killed signal terminated program`)},
		{ErrorTooBig, regexp.MustCompile("will not fit in region|region [`'\"]?\\w+'? overflowed by")},
		{ErrorCompile, regexp.MustCompile(`(?m):\d+:(?:\d+:)? (?:fatal )?error: `)},
		{ErrorLink, regexp.MustCompile(`undefined reference to|multiple definition of|ld returned \d+ exit status`)},
		{ErrorSource, regexp.MustCompile(`repository '[^']*' not found|not our ref|did not contain [0-9a-f]{40}`)},
		{ErrorDownload, regexp.MustCompile(
			`(?m)^fatal: |unable to access '|Could not resolve host|failed to pull|initializing source docker://`)},
	}
)

// ClassifyBuildError finds out from its duration and log why a build failed.
func ClassifyBuildError(duration time.Duration, buildLog string) BuildErrorType {
	if duration >= MaxBuildDuration {
		return ErrorTimeout
	}
	text := terminalCodes.ReplaceAllString(buildLog, "")
	for _, p := range buildErrorPatterns {
		if p.pattern.MatchString(text) {
			return p.reason
		}
	}
	return ErrorOther
}

// permanentErrors happen again with every attempt.
var permanentErrors = []BuildErrorType{ErrorTooBig, ErrorCompile, ErrorLink}

func (reason BuildErrorType) permanent() bool {
	return slices.Contains(permanentErrors, reason)
}

// Message explains the error to the user.
func (reason BuildErrorType) Message() string {
	switch reason {
	case ErrorTooBig:
		return "The firmware is too big for this radio. Try fewer options or another language."
	case ErrorCompile, ErrorLink:
		return "This release can't be built for this radio with these options. Try other options or another release."
	case ErrorTimeout:
		return "The build took too long. Try again later."
	case ErrorSource, ErrorDownload, ErrorDisk, ErrorMemory, ErrorStorage, ErrorInternal:
		return "The build failed because of a problem on the server. Try again later."
	case ErrorOther:
	}
	return "The build failed. Try again later."
}

// lastBuildError finds out why a job failed that has no ErrorType yet, because
// that was before errors were stored.
func lastBuildError(job *BuildJobModel, logs []AuditLogModel) BuildErrorType {
	var last *AuditLogModel
	for i := range logs {
		if logs[i].To == BuildError && (last == nil || logs[i].CreatedAt.After(last.CreatedAt)) {
			last = &logs[i]
		}
	}
	if last == nil {
		return ErrorOther
	}
	return ClassifyBuildError(job.BuildEndedAt.Sub(job.BuildStartedAt), last.StdOut)
}
