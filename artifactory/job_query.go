package artifactory

import (
	"github.com/edgetx/cloudbuild/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// durationSort sorts by build time.
type durationSort struct{ desc bool }

func (sort durationSort) Build(builder clause.Builder) {
	duration := "(build_ended_at - build_started_at)"
	if stmt, ok := builder.(*gorm.Statement); ok && stmt.Name() == "sqlite" {
		// times are stored as text
		duration = "(julianday(build_ended_at) - julianday(build_started_at))"
	}
	if sort.desc {
		duration += " DESC"
	}
	builder.WriteString(duration) //nolint:errcheck // never fails
}

type JobQuery struct {
	database.Pagination
	Status  string `form:"status"`
	Release string `form:"release"`
	Target  string `form:"target"`
	Sha     string `form:"sha"`
	NotSha  string `form:"not-sha"`
}

func (q *JobQuery) Validate() error {
	switch q.Sort {
	case "", "created_at", "updated_at":
		return nil
	case "build_started_at", endedColumn:
		return nil
	case "duration":
		return nil
	default:
		return database.ErrBadSortAttribute
	}
}

func (q *JobQuery) GetSort() interface{} {
	if q.Sort == "duration" {
		return clause.OrderBy{Expression: durationSort{desc: q.SortDesc}}
	}
	return q.Pagination.GetSort()
}
