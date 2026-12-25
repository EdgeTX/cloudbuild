package artifactory

import (
	"time"

	uuid "github.com/satori/go.uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const endedColumn = "build_ended_at"

// builtBefore selects jobs last built (or requested, if never built) before
// the given time.
func builtBefore(before time.Time) clause.Expression {
	return clause.And(
		clause.Lt{Column: "created_at", Value: before},
		clause.Or(
			clause.Eq{Column: endedColumn, Value: nil},
			clause.Lt{Column: endedColumn, Value: before},
		),
	)
}

// expired selects finished jobs past their retention. Queued and running jobs
// are never selected.
func expired(policy *RetentionPolicy, now time.Time) func(db *gorm.DB) *gorm.DB {
	return func(db *gorm.DB) *gorm.DB {
		newDB := db.Session(&gorm.Session{NewDB: true})
		// Never matches by itself, so that no limit means no job.
		kinds := newDB.Where("1 = 0")
		add := func(retention time.Duration, query string, args ...any) {
			kinds = kinds.Or(newDB.
				Where(query, args...).
				Where(builtBefore(now.Add(-retention))))
		}
		if policy.Nightly > 0 {
			add(policy.Nightly, "commit_ref = ?", nightlyRef)
		}
		if policy.Prerelease > 0 {
			add(policy.Prerelease, "commit_ref LIKE 'v%-%'")
		}
		if policy.Release > 0 {
			add(policy.Release, "commit_ref LIKE 'v%' AND commit_ref NOT LIKE '%-%'")
		}
		if policy.Unsupported > 0 && len(policy.Supported) > 0 {
			add(policy.Unsupported, "commit_ref <> ? AND commit_ref NOT IN ?",
				nightlyRef, policy.Supported)
		}
		db = db.
			Where("status IN ?", []BuildStatus{BuildSuccess, BuildError}).
			Where(kinds)
		if len(policy.Keep) > 0 {
			db = db.Where("commit_ref NOT IN ?", policy.Keep)
		}
		return db
	}
}

// ListExpired returns the jobs DeleteExpired would delete.
func (repository *BuildJobsDBRepository) ListExpired(
	policy *RetentionPolicy, now time.Time,
) ([]BuildJobModel, error) {
	var jobs []BuildJobModel
	err := repository.db.
		Scopes(expired(policy, now)).
		Preload("Artifacts").
		Order("commit_ref, created_at").
		Find(&jobs).Error
	return jobs, err
}

// DeleteExpired deletes up to limit expired jobs with their artifacts and
// logs, and returns them. The stored files are left to the caller.
func (repository *BuildJobsDBRepository) DeleteExpired(
	policy *RetentionPolicy, now time.Time, limit int,
) ([]BuildJobModel, error) {
	var jobs []BuildJobModel
	err := repository.db.Transaction(func(tx *gorm.DB) error {
		// The lock keeps a failed job from being restarted meanwhile.
		err := tx.
			Scopes(expired(policy, now)).
			Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Preload("Artifacts").
			Order("created_at").
			Limit(limit).
			Find(&jobs).Error
		if err != nil || len(jobs) == 0 {
			return err
		}

		ids := make([]uuid.UUID, len(jobs))
		for i := range jobs {
			ids[i] = jobs[i].ID
		}
		if err := tx.Where("build_job_id IN ?", ids).Delete(&AuditLogModel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("build_job_id IN ?", ids).Delete(&ArtifactModel{}).Error; err != nil {
			return err
		}
		return tx.Where("id IN ?", ids).Delete(&BuildJobModel{}).Error
	})
	if err != nil {
		return nil, err
	}
	return jobs, nil
}

// ListArtifactFiles returns the names of all files that jobs refer to.
func (repository *BuildJobsDBRepository) ListArtifactFiles() (map[string]struct{}, error) {
	var names []string
	err := repository.db.Model(&ArtifactModel{}).Pluck("filename", &names).Error
	if err != nil {
		return nil, err
	}
	files := make(map[string]struct{}, len(names))
	for _, name := range names {
		files[name] = struct{}{}
	}
	return files, nil
}

// IsArtifactFile tells whether a job refers to the file.
func (repository *BuildJobsDBRepository) IsArtifactFile(fileName string) (bool, error) {
	var count int64
	err := repository.db.Model(&ArtifactModel{}).
		Where("filename = ?", fileName).
		Count(&count).Error
	return count > 0, err
}
