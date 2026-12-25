package artifactory

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/edgetx/cloudbuild/config"
	"github.com/edgetx/cloudbuild/storage"
	"github.com/edgetx/cloudbuild/targets"
	log "github.com/sirupsen/logrus"
)

const (
	nightlyRef = "nightly"

	cleanupBatchSize        = 50
	cleanupInterval         = time.Hour
	leftoverCleanupInterval = 7 * 24 * time.Hour

	// MinLeftoverAge protects files that were uploaded, but whose job has not
	// been saved yet.
	MinLeftoverAge = 24 * time.Hour
)

// ErrNoArtifacts means the database refers to no file at all. This is far more
// likely a wrong database than a storage full of leftovers.
var ErrNoArtifacts = errors.New("the database has no artifacts, refusing to look for leftover files")

// firmwareFileName matches the names given to firmware files: commit hash and
// flags hash, with an extension until May 2025.
var firmwareFileName = regexp.MustCompile(`^[0-9a-f]{40}-[0-9a-f]{64}(\.bin)?$`)

// RetentionPolicy tells how long builds are kept, counted from their last
// build. 0 keeps them forever.
type RetentionPolicy struct {
	Nightly    time.Duration
	Prerelease time.Duration
	Release    time.Duration
	// Unsupported applies to releases that are not in Supported, and thus
	// can't be requested any more. It is ignored if Supported is empty.
	Unsupported time.Duration
	Supported   []string
	// Keep lists releases that never expire.
	Keep []string
}

func NewRetentionPolicyFromConfig(c *config.CloudbuildOpts) *RetentionPolicy {
	const day = 24 * time.Hour
	return &RetentionPolicy{
		Nightly:     time.Duration(c.RetentionNightlyDays) * day,
		Prerelease:  time.Duration(c.RetentionPrereleaseDays) * day,
		Release:     time.Duration(c.RetentionReleaseDays) * day,
		Unsupported: time.Duration(c.RetentionUnsupportedDays) * day,
		Keep:        c.RetentionKeep,
	}
}

func (policy *RetentionPolicy) Enabled() bool {
	return policy.Nightly > 0 || policy.Prerelease > 0 || policy.Release > 0 ||
		policy.Unsupported > 0
}

// UpdateSupported takes the supported releases from the targets definition.
func (policy *RetentionPolicy) UpdateSupported() {
	policy.Supported = nil
	if defs := targets.GetTargets(); defs != nil {
		policy.Supported = defs.SupportedRefs()
	}
}

// CleanupResult counts what a cleanup deleted.
type CleanupResult struct {
	Jobs  int
	Files int
	Bytes int64
}

// deleteJobFiles deletes the files of a job that is no longer in the database.
func (artifactory *Artifactory) deleteJobFiles(
	ctx context.Context, job *BuildJobModel,
) (files int, bytes int64, err error) {
	for i := range job.Artifacts {
		artifact := &job.Artifacts[i]
		inUse, err := artifactory.BuildJobsRepository.IsArtifactFile(artifact.Filename)
		if err != nil {
			return files, bytes, err
		}
		if inUse {
			continue
		}
		if err := artifactory.ArtifactStorage.Delete(ctx, artifact.Filename); err != nil {
			return files, bytes, fmt.Errorf("failed to delete %s: %w", artifact.Filename, err)
		}
		files++
		bytes += artifact.Size
	}
	return files, bytes, nil
}

// DeleteExpiredBuilds deletes builds past their retention. The database entry
// goes first: a file without entry is only wasted space, and removed by
// DeleteLeftoverFiles, but an entry without file is a dead download link.
func (artifactory *Artifactory) DeleteExpiredBuilds(
	ctx context.Context, policy *RetentionPolicy,
) (CleanupResult, error) {
	var result CleanupResult
	now := time.Now()
	for ctx.Err() == nil {
		// In small batches, so that a file is deleted within seconds after its
		// entry, before a new request could have built it again.
		jobs, err := artifactory.BuildJobsRepository.DeleteExpired(policy, now, cleanupBatchSize)
		if err != nil {
			return result, err
		}
		if len(jobs) == 0 {
			return result, nil
		}
		result.Jobs += len(jobs)
		for i := range jobs {
			files, bytes, err := artifactory.deleteJobFiles(ctx, &jobs[i])
			result.Files += files
			result.Bytes += bytes
			if err != nil {
				log.Errorf("cleanup: %s", err)
			}
		}
	}
	return result, ctx.Err()
}

// ListLeftoverFiles returns the stored firmware files no job refers to, and
// the files that don't look like firmware, which are never deleted.
func (artifactory *Artifactory) ListLeftoverFiles(
	ctx context.Context, minAge time.Duration,
) (leftover, unknown []storage.Object, err error) {
	// List the files before the database entries: files that get their entry
	// meanwhile are then not taken for leftovers.
	var candidates []storage.Object
	maxTime := time.Now().Add(-minAge)
	err = artifactory.ArtifactStorage.List(ctx, func(object storage.Object) error {
		switch {
		case !firmwareFileName.MatchString(object.Name):
			unknown = append(unknown, object)
		case object.LastModified.Before(maxTime):
			candidates = append(candidates, object)
		}
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list files: %w", err)
	}

	inUse, err := artifactory.BuildJobsRepository.ListArtifactFiles()
	if err != nil {
		return nil, nil, err
	}
	if len(inUse) == 0 {
		return nil, nil, ErrNoArtifacts
	}
	for _, object := range candidates {
		if _, ok := inUse[object.Name]; !ok {
			leftover = append(leftover, object)
		}
	}
	return leftover, unknown, nil
}

// DeleteLeftoverFiles deletes the stored firmware files no job refers to.
func (artifactory *Artifactory) DeleteLeftoverFiles(
	ctx context.Context, minAge time.Duration,
) (CleanupResult, error) {
	var result CleanupResult
	leftover, _, err := artifactory.ListLeftoverFiles(ctx, minAge)
	if err != nil {
		return result, err
	}
	for i := range leftover {
		// The same build may have been requested again since listing.
		inUse, err := artifactory.BuildJobsRepository.IsArtifactFile(leftover[i].Name)
		if err != nil {
			return result, err
		}
		if inUse {
			continue
		}
		if err := artifactory.ArtifactStorage.Delete(ctx, leftover[i].Name); err != nil {
			return result, fmt.Errorf("failed to delete %s: %w", leftover[i].Name, err)
		}
		result.Files++
		result.Bytes += leftover[i].Size
	}
	return result, nil
}

func logCleanup(what string, result CleanupResult, err error) {
	if err != nil {
		log.Errorf("cleanup of %s failed: %s", what, err)
	}
	if result.Jobs > 0 || result.Files > 0 {
		log.Infof("cleanup of %s: deleted %d jobs and %d files (%d bytes)",
			what, result.Jobs, result.Files, result.Bytes)
	}
}

// RunCleanup deletes expired builds every hour, and leftover files every week,
// as far as enabled.
func (artifactory *Artifactory) RunCleanup(
	ctx context.Context, policy *RetentionPolicy, leftoverFiles bool,
) {
	if !policy.Enabled() && !leftoverFiles {
		return
	}
	var lastLeftoverCleanup time.Time
	ticker := time.NewTicker(cleanupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		policy.UpdateSupported()
		result, err := artifactory.DeleteExpiredBuilds(ctx, policy)
		logCleanup("expired builds", result, err)

		if leftoverFiles && time.Since(lastLeftoverCleanup) >= leftoverCleanupInterval {
			result, err := artifactory.DeleteLeftoverFiles(ctx, MinLeftoverAge)
			logCleanup("leftover files", result, err)
			if err == nil {
				lastLeftoverCleanup = time.Now()
			}
		}
	}
}
