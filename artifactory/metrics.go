package artifactory

import (
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

const resultSuccess = "success"

var (
	metricBuildWait = prometheus.NewHistogram(prometheus.HistogramOpts{
		Name:    "build_wait_seconds",
		Help:    "Time between a request and the start of its build.",
		Buckets: []float64{1, 5, 15, 30, 60, 120, 300, 600, 1800, 3600},
	})
	// The version is without the patch level, to keep the number of series low.
	metricBuildDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "build_duration_seconds",
		Help:    "Duration of successful builds.",
		Buckets: []float64{30, 45, 60, 75, 90, 105, 120, 150, 180, 240, 300, 600, 900},
	}, []string{"version"})
	metricBuildResult = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "build_result_total",
		Help: "Finished builds by result: success, or the reason why they failed.",
	}, []string{"release", "target", "result"})
	metricBuildLost = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "build_lost_total",
		Help: "Builds given up because their worker did not answer any more.",
	})
	metricFirmwareFiles = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "firmware_files",
		Help: "Number of firmware files in the storage.",
	})
	metricFirmwareBytes = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "firmware_bytes",
		Help: "Total size of the firmware files in the storage.",
	})
)

// Collectors returns the metrics about builds.
func Collectors() []prometheus.Collector {
	return []prometheus.Collector{
		metricBuildWait,
		metricBuildDuration,
		metricBuildResult,
		metricBuildLost,
		metricFirmwareFiles,
		metricFirmwareBytes,
	}
}

// minorVersion turns v2.12.6 and v2.12.0-rc1 into v2.12. Other names stay.
func minorVersion(release string) string {
	parts := strings.Split(release, ".")
	if !strings.HasPrefix(release, "v") || len(parts) < 3 {
		return release
	}
	return parts[0] + "." + parts[1]
}

func countBuildResult(job *BuildJobModel, result string) {
	metricBuildResult.WithLabelValues(job.CommitRef, job.Target, result).Inc()
	if result == resultSuccess {
		metricBuildDuration.WithLabelValues(minorVersion(job.CommitRef)).
			Observe(time.Since(job.BuildStartedAt).Seconds())
	}
}
