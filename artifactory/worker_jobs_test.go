package artifactory_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/edgetx/cloudbuild/database"
	uuid "github.com/satori/go.uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

var errUpload = errors.New("failed to upload")

// claimJob expects that there is a job. It only takes long if the database is
// slow, as it can be when other tests run at the same time.
func claimJob(t *testing.T, art *artifactory.Artifactory, worker string) *artifactory.BuildTask {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	task, err := art.ClaimBuild(ctx, worker)
	require.NoError(t, err)
	require.NotNil(t, task)
	return task
}

// claimNow doesn't wait for new jobs for long. It is for tests without jobs.
func claimNow(t *testing.T, art *artifactory.Artifactory, worker string) *artifactory.BuildTask {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	task, err := art.ClaimBuild(ctx, worker)
	require.NoError(t, err)
	return task
}

func waitingJob(t *testing.T) *artifactory.BuildJobModel {
	t.Helper()
	job, err := createBuildModel(testDB, artifactory.WaitingForBuild, request)
	require.NoError(t, err)
	return job
}

func loadJob(t *testing.T, id string) *artifactory.BuildJobModel {
	t.Helper()
	var job artifactory.BuildJobModel
	require.NoError(t, testDB.
		Preload("Artifacts").Preload("AuditLogs").First(&job, "id = ?", id).Error)
	return &job
}

func setColumns(t *testing.T, job *artifactory.BuildJobModel, columns map[string]any) {
	t.Helper()
	require.NoError(t, testDB.Model(&artifactory.BuildJobModel{}).
		Where("id = ?", job.ID).UpdateColumns(columns).Error)
}

func TestClaimWithoutJobs(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	assert.Nil(t, claimNow(t, newArtifactory(testDB, nil), "w0"))
}

func TestClaimOldestFirst(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	art := newArtifactory(testDB, nil)
	newer, older := waitingJob(t), waitingJob(t)
	setColumns(t, older, map[string]any{"updated_at": time.Now().Add(-time.Hour)})

	first := claimJob(t, art, "w0")
	assert.Equal(t, older.ID.String(), first.JobID)
	second := claimJob(t, art, "w1")
	assert.Equal(t, newer.ID.String(), second.JobID)
	assert.Nil(t, claimNow(t, art, "w2"))

	assert.Equal(t, commitHash, first.CommitHash)
	assert.Equal(t, commitRef, first.Release)
	assert.Equal(t, target, first.Target)
	assert.Len(t, first.BuildFlags, len(flags))
	job := loadJob(t, first.JobID)
	assert.Equal(t, artifactory.BuildInProgress, job.Status)
	assert.Equal(t, int64(1), job.BuildAttempts)
	assert.Equal(t, "w0", job.Worker)
}

func TestClaimGivesEachJobOnce(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	art := newArtifactory(testDB, nil)
	const jobs = 10
	for range jobs {
		waitingJob(t)
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		seen = map[string]int{}
	)
	for i := range 2 * jobs {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			task, err := art.ClaimBuild(ctx, fmt.Sprintf("w%d", i))
			assert.NoError(t, err)
			if task != nil {
				mu.Lock()
				seen[task.JobID]++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	assert.Len(t, seen, jobs)
	for id, n := range seen {
		assert.Equal(t, 1, n, id)
	}
}

func TestClaimIsWokenUpByNewJob(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	art := newArtifactory(testDB, nil)
	claimed := make(chan *artifactory.BuildTask, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		task, err := art.ClaimBuild(ctx, "w0")
		assert.NoError(t, err)
		claimed <- task
	}()
	time.Sleep(300 * time.Millisecond)
	job, err := art.CreateBuildJob("127.0.0.1", request)
	require.NoError(t, err)
	select {
	case task := <-claimed:
		require.NotNil(t, task)
		assert.Equal(t, job.ID, task.JobID)
	case <-time.After(2 * time.Second): // sooner than the next regular check
		t.Fatal("the waiting worker didn't get the new job")
	}
}

func TestClaimRespectsBackoff(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	art := newArtifactory(testDB, nil)
	job := waitingJob(t)
	setColumns(t, job, map[string]any{"build_attempts": 1, "build_ended_at": time.Now()})
	assert.Nil(t, claimNow(t, art, "w0"))
	assert.Equal(t, int64(1), loadJob(t, job.ID.String()).BuildAttempts)
}

func TestFinishBuildStoresFirmware(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	store := &MockStorage{}
	store.On("Upload", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	art := newArtifactory(testDB, store)
	waitingJob(t)
	task := claimJob(t, art, "w0")

	result := &artifactory.BuildResult{
		LeaseID: task.LeaseID, Firmware: []byte("edgetx"), Log: "all\x00 good",
	}
	require.NoError(t, art.FinishBuild(context.Background(), task.JobID, result))

	job := loadJob(t, task.JobID)
	fileName := fmt.Sprintf("%s-%s", job.CommitHash, job.BuildFlagsHash)
	store.AssertCalled(t, "Upload", mock.Anything, []byte("edgetx"), fileName)
	assert.Equal(t, artifactory.BuildSuccess, job.Status)
	require.Len(t, job.Artifacts, 1)
	assert.Equal(t, fileName, job.Artifacts[0].Filename)
	assert.Equal(t, int64(6), job.Artifacts[0].Size)
	assert.False(t, job.BuildEndedAt.Before(job.BuildStartedAt))
	require.Len(t, job.AuditLogs, 2)
	assert.Contains(t, job.AuditLogs[0].StdOut+job.AuditLogs[1].StdOut, "all good")

	// a second result for the same attempt is refused
	err := art.FinishBuild(context.Background(), task.JobID, result)
	require.ErrorIs(t, err, artifactory.ErrLeaseLost)
	assert.Len(t, loadJob(t, task.JobID).Artifacts, 1)
}

func TestFinishBuildWithError(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	store := &MockStorage{}
	art := newArtifactory(testDB, store)
	waitingJob(t)
	task := claimJob(t, art, "w0")

	err := art.FinishBuild(context.Background(), task.JobID, &artifactory.BuildResult{LeaseID: task.LeaseID})
	require.ErrorIs(t, err, artifactory.ErrEmptyResult)
	require.NoError(t, art.FinishBuild(context.Background(), task.JobID, &artifactory.BuildResult{
		LeaseID: task.LeaseID, Error: "no space left", Log: "compiling",
	}))
	store.AssertNotCalled(t, "Upload", mock.Anything, mock.Anything, mock.Anything)

	job := loadJob(t, task.JobID)
	assert.Equal(t, artifactory.BuildError, job.Status)
	assert.Empty(t, job.Artifacts)
	require.Len(t, job.AuditLogs, 2)
	assert.Equal(t, artifactory.ErrorOther, job.ErrorType)
	logs := job.AuditLogs[0].StdOut + job.AuditLogs[1].StdOut
	assert.Contains(t, logs, "compiling")
	assert.Contains(t, logs, "no space left")
}

func TestFinishBuildWhenUploadFails(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	store := &MockStorage{}
	store.On("Upload", mock.Anything, mock.Anything, mock.Anything).Return(errUpload)
	art := newArtifactory(testDB, store)
	waitingJob(t)
	task := claimJob(t, art, "w0")

	err := art.FinishBuild(context.Background(), task.JobID, &artifactory.BuildResult{
		LeaseID: task.LeaseID, Firmware: []byte("edgetx"),
	})
	require.ErrorIs(t, err, errUpload)
	job := loadJob(t, task.JobID)
	assert.Equal(t, artifactory.ErrorStorage, job.ErrorType)
	assert.Equal(t, artifactory.BuildError, job.Status)
	assert.Empty(t, job.Artifacts)
}

func TestFinishBuildUnknownJob(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	art := newArtifactory(testDB, nil)
	result := &artifactory.BuildResult{LeaseID: "x", Error: "x"}
	for _, id := range []string{"no-uuid", uuid.NewV4().String()} {
		err := art.FinishBuild(context.Background(), id, result)
		require.ErrorIs(t, err, artifactory.ErrBuildNotFound, id)
	}
}

func TestResultAfterTimeoutIsRefused(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	store := &MockStorage{}
	art := newArtifactory(testDB, store)
	model := waitingJob(t)
	task := claimJob(t, art, "w0")
	repo := artifactory.NewBuildJobsDBRepository(testDB)
	lost, err := repo.TimeoutBuilds(time.Hour)
	require.NoError(t, err)
	assert.Zero(t, lost)
	assert.Equal(t, artifactory.BuildInProgress, loadJob(t, task.JobID).Status)
	setColumns(t, model, map[string]any{"build_started_at": time.Now().Add(-2 * time.Hour)})
	lost, err = repo.TimeoutBuilds(time.Hour)
	require.NoError(t, err)
	assert.Equal(t, int64(1), lost)
	assert.Equal(t, artifactory.BuildError, loadJob(t, task.JobID).Status)
	assert.Equal(t, artifactory.ErrorInternal, loadJob(t, task.JobID).ErrorType)

	// even if another worker is on it by now
	setColumns(t, model, map[string]any{"status": artifactory.WaitingForBuild, "build_ended_at": time.Time{}})
	claimJob(t, art, "w1")
	err = art.FinishBuild(context.Background(), task.JobID, &artifactory.BuildResult{
		LeaseID: task.LeaseID, Firmware: []byte("late"),
	})
	require.ErrorIs(t, err, artifactory.ErrLeaseLost)
	store.AssertNotCalled(t, "Upload", mock.Anything, mock.Anything, mock.Anything)
	assert.Equal(t, artifactory.BuildInProgress, loadJob(t, task.JobID).Status)
}

func TestRestartedWorkerGivesJobBack(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	art := newArtifactory(testDB, nil)
	waitingJob(t)
	leases := map[string]bool{}
	for range artifactory.MaxBuildAttempts {
		task := claimJob(t, art, "w0")
		leases[task.LeaseID] = true
		assert.Nil(t, claimNow(t, art, "w1"), "job of another worker")
	}
	assert.Len(t, leases, artifactory.MaxBuildAttempts)
	// a job that kills its worker each time isn't tried forever
	assert.Nil(t, claimNow(t, art, "w0"))
	var job artifactory.BuildJobModel
	require.NoError(t, testDB.First(&job).Error)
	assert.Equal(t, artifactory.BuildError, job.Status)
}

func TestJobsOfOldWorkersAreLeftAlone(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	art := newArtifactory(testDB, nil)
	job := waitingJob(t)
	// what workers with direct database access do
	require.NoError(t, testDB.Exec(
		"UPDATE build_jobs SET status = ?, build_started_at = ?, lease_id = NULL, worker = NULL",
		artifactory.BuildInProgress, time.Now()).Error)
	assert.Nil(t, claimNow(t, art, ""))
	err := art.FinishBuild(context.Background(), job.ID.String(), &artifactory.BuildResult{Error: "x"})
	require.ErrorIs(t, err, artifactory.ErrLeaseLost)
	assert.Equal(t, artifactory.BuildInProgress, loadJob(t, job.ID.String()).Status)
}

func TestListJobsByDuration(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	art := newArtifactory(testDB, nil)
	// started later, but took longer, and across a change of the date
	start := time.Date(2026, 12, 24, 23, 59, 30, 0, time.UTC)
	short, long := waitingJob(t), waitingJob(t)
	setColumns(t, short, map[string]any{
		"build_started_at": start, "build_ended_at": start.Add(45 * time.Second)})
	setColumns(t, long, map[string]any{
		"build_started_at": start.Add(time.Hour), "build_ended_at": start.Add(time.Hour + 90*time.Second)})

	for desc, first := range map[bool]string{true: long.ID.String(), false: short.ID.String()} {
		page, err := art.ListJobs(&artifactory.JobQuery{
			Pagination: database.Pagination{Sort: "duration", SortDesc: desc}})
		require.NoError(t, err)
		assert.EqualValues(t, 2, page.TotalRows)
		jobs, ok := page.Rows.(*[]artifactory.BuildJobDto)
		require.True(t, ok, "%T", page.Rows)
		assert.Equal(t, first, (*jobs)[0].ID, "descending: %t", desc)
	}
}

func TestListServerErrors(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	art := newArtifactory(testDB, nil)
	jobs := map[string]string{}
	for _, reason := range []artifactory.BuildErrorType{
		artifactory.ErrorSource, artifactory.ErrorOther, artifactory.ErrorTooBig, artifactory.ErrorCompile, "",
	} {
		job := waitingJob(t)
		jobs[job.ID.String()] = string(reason)
		setColumns(t, job, map[string]any{
			"status": artifactory.BuildError, "error_type": reason, "worker": "w0@host"})
	}
	setColumns(t, waitingJob(t), map[string]any{"error_type": nil, "status": artifactory.BuildError})
	setColumns(t, waitingJob(t), map[string]any{"error_type": artifactory.ErrorSource})

	page, err := art.ListJobs(&artifactory.JobQuery{Status: "server-error"})
	require.NoError(t, err)
	rows, ok := page.Rows.(*[]artifactory.BuildJobDto)
	require.True(t, ok, "%T", page.Rows)
	got := make([]string, 0, len(*rows))
	for _, job := range *rows {
		got = append(got, jobs[job.ID])
		assert.Equal(t, "w0@host", job.Worker)
	}
	assert.ElementsMatch(t, []string{"source_missing", "other"}, got)

	public, err := art.GetBuild(request)
	require.NoError(t, err)
	assert.Empty(t, public.Worker, "only for administrators")
}

// failBuild builds the waiting job, with an error in the log.
func failBuild(t *testing.T, art *artifactory.Artifactory, buildLog string) {
	t.Helper()
	require.NoError(t, testDB.Model(&artifactory.BuildJobModel{}).Where("target = ?", target).
		UpdateColumn("build_ended_at", time.Time{}).Error, "no need to wait")
	task := claimJob(t, art, "w0")
	require.NoError(t, art.FinishBuild(context.Background(), task.JobID, &artifactory.BuildResult{
		LeaseID: task.LeaseID, Error: "exit status 1", Log: buildLog,
	}))
}

func TestPermanentErrorIsNotRetried(t *testing.T) {
	for buildLog, want := range map[string]artifactory.BuildErrorType{
		"region `FLASH' overflowed by 8 bytes": artifactory.ErrorTooBig,
		"/src/a.cpp:1:1: error: x":             artifactory.ErrorCompile,
		"undefined reference to `bt_init'":     artifactory.ErrorLink,
	} {
		require.NoError(t, resetDB(testCfg.DatabaseDSN))
		art := newArtifactory(testDB, nil)
		job, err := art.CreateBuildJob("127.0.0.1", request)
		require.NoError(t, err)
		assert.Empty(t, job.Error)
		failBuild(t, art, buildLog)
		require.NoError(t, testDB.Model(&artifactory.BuildJobModel{}).Where("target = ?", target).
			UpdateColumn("build_ended_at", time.Now().Add(-24*time.Hour)).Error, "not even a day later")

		again, err := art.CreateBuildJob("127.0.0.1", request)
		require.NoError(t, err)
		assert.Equal(t, artifactory.OutcomeFailed, again.Outcome)
		status, err := art.GetBuild(request)
		require.NoError(t, err)
		for _, dto := range []*artifactory.BuildJobDto{again, status} {
			assert.Equal(t, artifactory.BuildError, dto.Status)
			assert.Equal(t, want, dto.ErrorType)
			assert.Equal(t, want.Message(), dto.Error)
			assert.Equal(t, int64(1), dto.BuildAttempts)
		}
	}
}

func TestTransientErrorIsRetried(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	art := newArtifactory(testDB, nil)
	ask := func() *artifactory.BuildJobDto {
		job, err := art.CreateBuildJob("127.0.0.1", request)
		require.NoError(t, err)
		return job
	}
	missing := "fatal: repository 'http://localhost/Someone/new.git/' not found"
	ask()
	for attempt := 1; attempt <= artifactory.MaxBuildAttempts; attempt++ {
		failBuild(t, art, missing)
		job := ask()
		if attempt < artifactory.MaxBuildAttempts {
			assert.Equal(t, artifactory.OutcomeRetry, job.Outcome)
			assert.Equal(t, artifactory.WaitingForBuild, job.Status)
			assert.Empty(t, job.ErrorType)
			assert.Empty(t, job.Error)
			continue
		}
		assert.Equal(t, artifactory.OutcomeFailed, job.Outcome, "no more attempts for now")
		assert.Equal(t, artifactory.ErrorSource, job.ErrorType)
	}
	// somebody may have solved the problem by now
	require.NoError(t, testDB.Model(&artifactory.BuildJobModel{}).Where("target = ?", target).
		UpdateColumn("build_ended_at", time.Now().Add(-2*time.Hour)).Error)
	job := ask()
	assert.Equal(t, artifactory.OutcomeRetry, job.Outcome)
	assert.Zero(t, job.BuildAttempts)
	failBuild(t, art, missing)
	assert.Equal(t, artifactory.OutcomeRetry, ask().Outcome, "has all its attempts again")
}

func TestErrorIsGoneAfterSuccess(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	store := &MockStorage{}
	store.On("Upload", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	art := newArtifactory(testDB, store)
	_, err := art.CreateBuildJob("127.0.0.1", request)
	require.NoError(t, err)
	failBuild(t, art, "failed to pull container image: exit status 125")
	_, err = art.CreateBuildJob("127.0.0.1", request)
	require.NoError(t, err)
	require.NoError(t, testDB.Model(&artifactory.BuildJobModel{}).Where("target = ?", target).
		UpdateColumn("build_ended_at", time.Time{}).Error)
	task := claimJob(t, art, "w0")
	require.NoError(t, art.FinishBuild(context.Background(), task.JobID, &artifactory.BuildResult{
		LeaseID: task.LeaseID, Firmware: []byte("edgetx"),
	}))
	job, err := art.GetBuild(request)
	require.NoError(t, err)
	assert.Equal(t, artifactory.BuildSuccess, job.Status)
	assert.Empty(t, job.ErrorType)
	assert.Empty(t, job.Error)
}

// Jobs that failed before errors were stored have none, or NULL.
func TestErrorOfOldJobComesFromLog(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	art := newArtifactory(testDB, nil)
	created, err := art.CreateBuildJob("127.0.0.1", request)
	require.NoError(t, err)
	failBuild(t, art, "fatal: repository 'x' not found")
	_, err = art.CreateBuildJob("127.0.0.1", request)
	require.NoError(t, err)
	failBuild(t, art, "region `FLASH' overflowed by 8 bytes")
	require.NoError(t, testDB.Exec("UPDATE build_jobs SET error_type = NULL").Error)

	job, err := art.CreateBuildJob("127.0.0.1", request)
	require.NoError(t, err)
	assert.Equal(t, artifactory.OutcomeFailed, job.Outcome)
	assert.Equal(t, artifactory.ErrorTooBig, job.ErrorType)
	assert.Equal(t, artifactory.ErrorTooBig, loadJob(t, created.ID).ErrorType, "stored")
}
