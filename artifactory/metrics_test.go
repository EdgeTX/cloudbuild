package artifactory_test

import (
	"context"
	"testing"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// metricValue returns the sum of all series with these labels. For histograms,
// it is the number of samples.
func metricValue(t *testing.T, name string, labels map[string]string) float64 {
	t.Helper()
	registry := prometheus.NewRegistry()
	registry.MustRegister(artifactory.Collectors()...)
	families, err := registry.Gather()
	require.NoError(t, err)
	var sum float64
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			if hasLabels(metric, labels) {
				sum += metric.GetCounter().GetValue() + metric.GetGauge().GetValue() +
					float64(metric.GetHistogram().GetSampleCount())
			}
		}
	}
	return sum
}

func hasLabels(metric *dto.Metric, labels map[string]string) bool {
	found := 0
	for _, pair := range metric.GetLabel() {
		if labels[pair.GetName()] == pair.GetValue() {
			found++
		}
	}
	return found == len(labels)
}

func TestRequestOutcome(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	art := newArtifactory(testDB, nil)
	ask := func() artifactory.RequestOutcome {
		job, err := art.CreateBuildJob("127.0.0.1", request)
		require.NoError(t, err)
		return job.Outcome
	}
	assert.Equal(t, artifactory.OutcomeNew, ask())
	assert.Equal(t, artifactory.OutcomePending, ask())
	set := func(status artifactory.BuildStatus, attempts int) {
		require.NoError(t, testDB.Model(&artifactory.BuildJobModel{}).Where("target = ?", target).
			UpdateColumns(map[string]any{"status": status, "build_attempts": attempts}).Error)
	}
	set(artifactory.BuildInProgress, 1)
	assert.Equal(t, artifactory.OutcomePending, ask())
	set(artifactory.BuildError, 1)
	assert.Equal(t, artifactory.OutcomeRetry, ask())
	set(artifactory.BuildError, artifactory.MaxBuildAttempts)
	assert.Equal(t, artifactory.OutcomeFailed, ask())
	set(artifactory.BuildSuccess, 1)
	assert.Equal(t, artifactory.OutcomeReady, ask())
}

func TestBuildMetrics(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	store := &MockStorage{}
	store.On("Upload", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	art := newArtifactory(testDB, store)
	result := func(name string) float64 {
		return metricValue(t, "build_result_total",
			map[string]string{"release": commitRef, "target": target, "result": name})
	}
	duration := func() float64 {
		return metricValue(t, "build_duration_seconds", map[string]string{"version": "v1.2"})
	}
	good, big, waits, builds := result("success"), result("too_big"),
		metricValue(t, "build_wait_seconds", nil), duration()

	setColumns(t, waitingJob(t), map[string]any{"updated_at": time.Now().Add(-time.Minute)})
	task := claimNow(t, art, "w0")
	require.NotNil(t, task)
	require.NoError(t, art.FinishBuild(context.Background(), task.JobID, &artifactory.BuildResult{
		LeaseID: task.LeaseID, Error: "exit status 2", Log: "region `FLASH' overflowed by 8 bytes",
	}))
	waitingJob(t)
	task = claimNow(t, art, "w0")
	require.NotNil(t, task)
	firmware := &artifactory.BuildResult{LeaseID: task.LeaseID, Firmware: []byte("edgetx")}
	require.NoError(t, art.FinishBuild(context.Background(), task.JobID, firmware))
	require.Error(t, art.FinishBuild(context.Background(), task.JobID, firmware), "counts only once")

	assert.InDelta(t, good+1, result("success"), 0)
	assert.InDelta(t, big+1, result("too_big"), 0)
	assert.InDelta(t, waits+2, metricValue(t, "build_wait_seconds", nil), 0)
	assert.InDelta(t, builds+1, duration(), 0, "only successful builds")

	gauge := func() prometheus.Gauge { return prometheus.NewGauge(prometheus.GaugeOpts{Name: "x"}) }
	artifactory.NewBuildJobsDBRepository(testDB).UpdateMetrics(gauge(), gauge(), gauge())
	assert.InDelta(t, 1, metricValue(t, "firmware_files", nil), 0)
	assert.InDelta(t, 6, metricValue(t, "firmware_bytes", nil), 0)
}

func TestWaitingTime(t *testing.T) {
	require.NoError(t, resetDB(testCfg.DatabaseDSN))
	setColumns(t, waitingJob(t), map[string]any{"updated_at": time.Now().Add(-time.Minute)})
	job, err := artifactory.NewBuildJobsDBRepository(testDB).ReservePendingBuild("w0")
	require.NoError(t, err)
	require.NotNil(t, job)
	assert.InDelta(t, 60, job.Waited.Seconds(), 5)
}
