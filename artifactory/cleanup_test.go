package artifactory_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/edgetx/cloudbuild/storage"
	"github.com/edgetx/cloudbuild/targets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const day = 24 * time.Hour

var testPolicy = artifactory.RetentionPolicy{
	Nightly:    30 * day,
	Prerelease: 90 * day,
	Release:    180 * day,
}

// cleanupFixture runs cleanups against the test database and a folder.
type cleanupFixture struct {
	*artifactory.Artifactory
	t       *testing.T
	folder  string
	counter int
}

func newCleanupFixture(t *testing.T) *cleanupFixture {
	t.Helper()
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	folder := t.TempDir()
	return &cleanupFixture{
		Artifactory: newArtifactory(testDB, storage.NewLocalStorage(folder)),
		t:           t,
		folder:      folder,
	}
}

func (f *cleanupFixture) addFile(name string, age time.Duration) string {
	f.t.Helper()
	file := path.Join(f.folder, name)
	require.NoError(f.t, os.WriteFile(file, []byte("firmware"), 0o600))
	modified := time.Now().Add(-age)
	require.NoError(f.t, os.Chtimes(file, modified, modified))
	return name
}

func (f *cleanupFixture) newFileName() string {
	f.counter++
	return fmt.Sprintf("%040x-%064x", f.counter, f.counter)
}

// addJob adds a job last built the given time ago, with its file and log, and
// returns the name of the file.
func (f *cleanupFixture) addJob(ref string, status artifactory.BuildStatus, age time.Duration) string {
	f.t.Helper()
	name := f.newFileName()
	built := time.Now().Add(-age)
	job := artifactory.BuildJobModel{
		Status:       status,
		CommitRef:    ref,
		CommitHash:   strings.Split(name, "-")[0],
		Flags:        []byte("[]"),
		BuildFlags:   []byte("[]"),
		BuildEndedAt: built,
		CreatedAt:    built,
		AuditLogs:    []artifactory.AuditLogModel{{To: status}},
	}
	if status == artifactory.BuildSuccess {
		f.addFile(name, age)
		job.Artifacts = []artifactory.ArtifactModel{{Slug: "firmware", Filename: name, Size: 8}}
	}
	_, err := f.BuildJobsRepository.Create(job)
	require.NoError(f.t, err)
	return name
}

func (f *cleanupFixture) files() []string {
	f.t.Helper()
	entries, err := os.ReadDir(f.folder)
	require.NoError(f.t, err)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func (f *cleanupFixture) count(model interface{}) int64 {
	f.t.Helper()
	var count int64
	require.NoError(f.t, testDB.Model(model).Count(&count).Error)
	return count
}

func TestDeleteExpiredBuilds(t *testing.T) {
	f := newCleanupFixture(t)
	keep := []string{
		f.addJob("nightly", artifactory.BuildSuccess, 29*day),
		f.addJob("v3.0.0-rc1", artifactory.BuildSuccess, 89*day),
		f.addJob("v2.12.0", artifactory.BuildSuccess, 179*day),
		// not a release name we know: never touched
		f.addJob("something-else", artifactory.BuildSuccess, 1000*day),
	}
	f.addJob("nightly", artifactory.BuildSuccess, 31*day)
	f.addJob("v3.0.0-rc1", artifactory.BuildSuccess, 91*day)
	f.addJob("v2.12.0", artifactory.BuildSuccess, 181*day)
	f.addJob("v2.12.0", artifactory.BuildError, 181*day)
	// unfinished jobs stay, whatever their age
	f.addJob("nightly", artifactory.WaitingForBuild, 1000*day)
	f.addJob("nightly", artifactory.BuildInProgress, 1000*day)

	listed, err := f.BuildJobsRepository.ListExpired(&testPolicy, time.Now())
	require.NoError(t, err)
	assert.Len(t, listed, 4)

	result, err := f.DeleteExpiredBuilds(context.Background(), &testPolicy)
	require.NoError(t, err)
	assert.Equal(t, artifactory.CleanupResult{Jobs: 4, Files: 3, Bytes: 24}, result)
	assert.ElementsMatch(t, keep, f.files())
	assert.EqualValues(t, 6, f.count(&artifactory.BuildJobModel{}))
	assert.EqualValues(t, 4, f.count(&artifactory.ArtifactModel{}))
	assert.EqualValues(t, 6, f.count(&artifactory.AuditLogModel{}))
}

func TestDeleteExpiredBuildsInSeveralBatches(t *testing.T) {
	f := newCleanupFixture(t)
	for i := 0; i < 120; i++ {
		f.addJob("nightly", artifactory.BuildSuccess, 31*day)
	}
	result, err := f.DeleteExpiredBuilds(context.Background(), &testPolicy)
	require.NoError(t, err)
	assert.Equal(t, 120, result.Jobs)
	assert.Empty(t, f.files())
}

func TestRetentionCountsFromLastBuild(t *testing.T) {
	f := newCleanupFixture(t)
	name := f.addJob("nightly", artifactory.BuildSuccess, 100*day)
	require.NoError(t, testDB.Exec("UPDATE build_jobs SET build_ended_at = ?", time.Now()).Error)

	result, err := f.DeleteExpiredBuilds(context.Background(), &testPolicy)
	require.NoError(t, err)
	assert.Zero(t, result)
	assert.Equal(t, []string{name}, f.files())
}

func TestNoRetentionDeletesNothing(t *testing.T) {
	f := newCleanupFixture(t)
	f.addJob("nightly", artifactory.BuildSuccess, 1000*day)
	f.addJob("v2.12.0-rc1", artifactory.BuildSuccess, 1000*day)
	f.addJob("v2.12.0", artifactory.BuildError, 1000*day)

	for _, policy := range []artifactory.RetentionPolicy{
		{},
		// no targets known: must not count as "nothing is supported"
		{Unsupported: day},
	} {
		result, err := f.DeleteExpiredBuilds(context.Background(), &policy)
		require.NoError(t, err)
		assert.Zero(t, result)
	}
	assert.Len(t, f.files(), 2)
}

func TestRetentionKeepAndUnsupported(t *testing.T) {
	f := newCleanupFixture(t)
	keep := []string{
		f.addJob("v2.8.5", artifactory.BuildSuccess, 1000*day),
		f.addJob("v1.2.3", artifactory.BuildSuccess, 20*day),
		f.addJob("nightly", artifactory.BuildSuccess, 20*day),
		// no longer supported, but only just built
		f.addJob("v1.2.2", artifactory.BuildSuccess, 6*day),
	}
	f.addJob("v1.2.2", artifactory.BuildSuccess, 8*day)
	f.addJob("v1.2.3-rc1", artifactory.BuildSuccess, 8*day)

	policy := testPolicy
	policy.Unsupported = 7 * day
	policy.Keep = []string{"v2.8.5"}
	policy.UpdateSupported()
	assert.Equal(t, []string{"v1.2.3"}, policy.Supported)

	result, err := f.DeleteExpiredBuilds(context.Background(), &policy)
	require.NoError(t, err)
	assert.Equal(t, 2, result.Jobs)
	assert.ElementsMatch(t, keep, f.files())
}

func TestSupportedRefsMatchRequestedNames(t *testing.T) {
	names := []string{"nightly", "v2.12.0", "v3.0.0-rc2"}
	releases := make([]string, 0, len(names))
	for _, name := range names {
		releases = append(releases, fmt.Sprintf(`%q: {"sha": "%040d"}`, name, 1))
	}
	defs, err := targets.ReadTargetsDefFromBytes(
		[]byte(`{"releases": {`+strings.Join(releases, ",")+`}}`), "")
	require.NoError(t, err)
	assert.ElementsMatch(t, names, defs.SupportedRefs())
}

func TestDeleteLeftoverFiles(t *testing.T) {
	f := newCleanupFixture(t)
	keep := []string{
		f.addJob("v2.12.0", artifactory.BuildSuccess, 100*day),
		f.addFile(f.newFileName(), time.Hour), // maybe not saved yet
		f.addFile("index.html", 100*day),
		f.addFile("backup-"+f.newFileName(), 100*day),
	}
	f.addFile(f.newFileName(), 100*day)
	f.addFile(f.newFileName()+".bin", 100*day)

	leftover, unknown, err := f.ListLeftoverFiles(context.Background(), artifactory.MinLeftoverAge)
	require.NoError(t, err)
	assert.Len(t, leftover, 2)
	assert.Len(t, unknown, 2)

	result, err := f.DeleteLeftoverFiles(context.Background(), artifactory.MinLeftoverAge)
	require.NoError(t, err)
	assert.Equal(t, artifactory.CleanupResult{Files: 2, Bytes: 16}, result)
	assert.ElementsMatch(t, keep, f.files())
}

func TestDeleteLeftoverFilesRefusesEmptyDatabase(t *testing.T) {
	f := newCleanupFixture(t)
	f.addFile(f.newFileName(), 100*day)

	_, err := f.DeleteLeftoverFiles(context.Background(), artifactory.MinLeftoverAge)
	assert.ErrorIs(t, err, artifactory.ErrNoArtifacts)
	assert.Len(t, f.files(), 1)
}

func TestDeleteJobDeletesItsFile(t *testing.T) {
	f := newCleanupFixture(t)
	f.addJob("v2.12.0", artifactory.BuildSuccess, day)
	keep := f.addJob("v2.12.0", artifactory.BuildSuccess, day)

	var job artifactory.BuildJobModel
	require.NoError(t, testDB.Order("commit_hash").First(&job).Error)
	require.NoError(t, f.DeleteJob(context.Background(), job.ID.String()))
	assert.Equal(t, []string{keep}, f.files())
}

func TestDeleteJobKeepsSharedFile(t *testing.T) {
	f := newCleanupFixture(t)
	name := f.addJob("v2.12.0", artifactory.BuildSuccess, day)
	f.addJob("v2.12.0", artifactory.BuildSuccess, day)
	require.NoError(t, testDB.Exec("UPDATE artifacts SET filename = ?", name).Error)

	var job artifactory.BuildJobModel
	require.NoError(t, testDB.Order("commit_hash").First(&job).Error)
	require.NoError(t, f.DeleteJob(context.Background(), job.ID.String()))
	assert.Contains(t, f.files(), name)
}

type failingStorage struct{ MockStorage }

var errStorage = errors.New("storage is down")

func (*failingStorage) Delete(context.Context, string) error { return errStorage }

func TestExpiredBuildsAreForgottenEvenIfStorageFails(t *testing.T) {
	f := newCleanupFixture(t)
	f.addJob("nightly", artifactory.BuildSuccess, 31*day)
	f.ArtifactStorage = &failingStorage{}

	// The file is left for DeleteLeftoverFiles, the dead link is not.
	result, err := f.DeleteExpiredBuilds(context.Background(), &testPolicy)
	require.NoError(t, err)
	assert.Equal(t, artifactory.CleanupResult{Jobs: 1}, result)
	assert.Zero(t, f.count(&artifactory.BuildJobModel{}))
}
