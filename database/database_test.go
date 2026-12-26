package database_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/edgetx/cloudbuild/auth"
	"github.com/edgetx/cloudbuild/database"
	"github.com/edgetx/cloudbuild/processor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

func open(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := database.New(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, database.Close(db)) })
	return db
}

func newDSN(t *testing.T, name string) string {
	t.Helper()
	return "file:" + filepath.Join(t.TempDir(), name)
}

func migrated(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	require.NoError(t, database.Migrate(dsn))
	return open(t, dsn)
}

func fill(t *testing.T, db *gorm.DB) {
	t.Helper()
	now := time.Now().In(time.FixedZone("", 3600)).Truncate(time.Microsecond)
	for i := range 120 {
		job := artifactory.BuildJobModel{
			Status:         artifactory.BuildSuccess,
			CommitRef:      "v2.12.0",
			Flags:          datatypes.JSON(`[{"name":"language","value":"ÄÖ'\""}]`),
			BuildFlags:     datatypes.JSON(`[]`),
			BuildStartedAt: now.Add(time.Duration(i) * time.Minute),
			Artifacts:      []artifactory.ArtifactModel{{Filename: "firmware", Size: 1 << 40}},
			AuditLogs:      []artifactory.AuditLogModel{{StdOut: "line 1\nline 2 ✓"}, {To: artifactory.BuildSuccess}},
		}
		require.NoError(t, db.Create(&job).Error)
	}
	require.NoError(t, db.Exec("UPDATE build_jobs SET worker = NULL, lease_id = NULL").Error)
	require.NoError(t, db.Create(&[]auth.AuthToken{
		{AccessKey: "A", SecretKey: "hash", ValidUntil: &now}, {AccessKey: "b", Role: auth.RoleWorker},
	}).Error)
	require.NoError(t, db.Create(&processor.WorkerModel{
		Hostname: "w0", Diagnostics: datatypes.JSON(`{"b":1,"a":[2]}`),
	}).Error)
}

func TestSecondMigrationChangesNothing(t *testing.T) {
	dsn := newDSN(t, "test.db")
	db := migrated(t, dsn)
	version := func() (v int) {
		require.NoError(t, db.Raw("PRAGMA schema_version").Scan(&v).Error)
		return v
	}
	before := version()
	require.NoError(t, database.Migrate(dsn))
	assert.Equal(t, before, version())
}

func TestTimesAreComparedAcrossTimeZones(t *testing.T) {
	db := migrated(t, newDSN(t, "test.db"))
	now := time.Now()
	// "later" has the earlier time of day
	later := auth.AuthToken{AccessKey: "later", CreatedAt: now.In(time.FixedZone("west", -8*3600))}
	earlier := auth.AuthToken{
		AccessKey: "earlier", CreatedAt: now.Add(-time.Hour).In(time.FixedZone("east", 9*3600))}
	require.NoError(t, db.Create(&[]auth.AuthToken{later, earlier}).Error)

	var keys []string
	require.NoError(t, db.Model(&auth.AuthToken{}).Order("created_at").Pluck("access_key", &keys).Error)
	assert.Equal(t, []string{"earlier", "later"}, keys)
	require.NoError(t, db.Model(&auth.AuthToken{}).
		Where("created_at < ?", now.Add(-time.Minute).In(time.FixedZone("", 5*3600))).
		Pluck("access_key", &keys).Error)
	assert.Equal(t, []string{"earlier"}, keys)

	var token auth.AuthToken
	require.NoError(t, db.First(&token, "access_key = ?", "later").Error)
	assert.True(t, token.CreatedAt.Equal(now))
}

func TestBackup(t *testing.T) {
	dsn := newDSN(t, "test.db")
	db := migrated(t, dsn)
	fill(t, db)
	file := filepath.Join(t.TempDir(), "it's a backup.db")
	require.NoError(t, database.Backup(context.Background(), dsn, file))
	require.NoError(t, db.Create(&auth.AuthToken{AccessKey: "new"}).Error)

	count := func() (n int64) {
		copied, err := database.New("file:" + file)
		require.NoError(t, err)
		require.NoError(t, copied.Model(&auth.AuthToken{}).Count(&n).Error)
		require.NoError(t, database.Close(copied))
		return n
	}
	assert.EqualValues(t, 2, count())
	require.NoError(t, database.Backup(context.Background(), dsn, file))
	assert.EqualValues(t, 3, count(), "replaced by the next backup")

	entries, err := os.ReadDir(filepath.Dir(file))
	require.NoError(t, err)
	require.Len(t, entries, 1, "nothing left over")
	info, err := entries[0].Info()
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestBackupErrors(t *testing.T) {
	file := filepath.Join(t.TempDir(), "backup.db")
	for dsn, want := range map[string]error{
		"host=db password=psw": database.ErrNotSQLite, "": database.ErrNotSQLite, "file:": database.ErrNoSQLiteFile,
	} {
		require.ErrorIs(t, database.Backup(context.Background(), dsn, file), want)
		err := database.Migrate(dsn)
		require.ErrorIs(t, err, want)
		assert.NotContains(t, err.Error(), "psw")
	}
	missing := newDSN(t, "missing.db")
	require.ErrorIs(t, database.Backup(context.Background(), missing, file), os.ErrNotExist)
	assert.NoFileExists(t, file)
}
