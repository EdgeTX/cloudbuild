package server

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	buddyHost     = "buddy.edgetx.org"
	countryHeader = "CF-IPCountry"
	unknown       = "unknown"

	labelRelease = "release"
	labelTarget  = "target"
)

var (
	// HTTP metrics.
	metricRequestTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "http_request_total",
			Help: "Total number of requests.",
		},
		[]string{"code"},
	)

	metricRequestBody = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "http_request_body_total",
		Help: "Total size of request bodies.",
	})

	metricResponseBody = prometheus.NewCounter(prometheus.CounterOpts{
		Name: "http_response_body_total",
		Help: "Total size of response bodies.",
	})

	metricRequestDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "http_request_duration_seconds",
		Help:    "Time to answer a request. Workers waiting for a job are not included.",
		Buckets: []float64{.001, .0025, .005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
	}, []string{"route"})

	// Firmware metrics.
	metricBuildRequestTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "build_request_total",
			Help: "Requests for a firmware, by what they led to.",
		},
		[]string{labelRelease, labelTarget, "outcome"},
	)
	metricBuildRequestOption = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "build_request_option_total",
			Help: "Options chosen in requests for a firmware.",
		},
		[]string{"option", "value"},
	)
	metricBuildRequestCountry = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "build_request_country_total",
			Help: "Requests for a firmware by country, as reported by Cloudflare.",
		},
		[]string{"country"},
	)
	metricBuildRequestClient = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "build_request_client_total",
			Help: "Requests for a firmware by the program that sent them.",
		},
		[]string{"client"},
	)
	metricBuildRequestOS = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "build_request_os_total",
			Help: "Requests for a firmware by the operating system of the user.",
		},
		[]string{"os"},
	)
	metricBuildRequestRejected = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "build_request_rejected_total",
			Help: "Requests for something that can't be built.",
		},
		[]string{"reason"},
	)
	metricBuildRequestSources = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "build_request_sources",
			Help: "Estimated number of different addresses that requested a firmware.",
		},
		[]string{"window"},
	)
	// Clients stop asking once they get the link, and download the firmware.
	metricFirmwareDelivered = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "firmware_delivered_total",
			Help: "Answers with a download link, which is close to the number of downloads.",
		},
		[]string{labelRelease, labelTarget},
	)
	metricBuildRequestQueued = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "build_request_queued",
			Help: "Number of build requests queued.",
		},
	)
	metricBuildRequestBuilding = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "build_request_building",
			Help: "Number of build requests building.",
		},
	)
	metricBuildRequestFailed = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "build_request_failed",
			Help: "Number of build requests failed.",
		},
	)
)

var countryCode = regexp.MustCompile(`^[A-Z0-9]{2}$`)

func GinMetrics(c *gin.Context) {
	startTime := time.Now()
	c.Next()
	ginMetricsHandle(c, startTime)
}

func ginMetricsHandle(c *gin.Context, start time.Time) {
	r := c.Request
	w := c.Writer

	code := strconv.Itoa(w.Status())
	metricRequestTotal.WithLabelValues(code).Inc()

	if r.ContentLength > 0 {
		metricRequestBody.Add(float64(r.ContentLength))
	}

	if w.Size() > 0 {
		metricResponseBody.Add(float64(w.Size()))
	}

	// A claim waits for a job on purpose.
	if route := c.FullPath(); route != "" && route != claimRoute {
		metricRequestDuration.WithLabelValues(r.Method + " " + route).Observe(time.Since(start).Seconds())
	}
}

// requestCountry returns the country that Cloudflare adds to requests. Without
// Cloudflare in front, clients could send anything.
func requestCountry(c *gin.Context, behindCloudflare bool) string {
	country := c.GetHeader(countryHeader)
	if !behindCloudflare || !countryCode.MatchString(country) {
		return unknown
	}
	return country
}

func requestClient(c *gin.Context) string {
	for _, header := range []string{"Origin", "Referer"} {
		if u, err := url.Parse(c.GetHeader(header)); err == nil && u.Hostname() == buddyHost {
			return "buddy"
		}
	}
	switch agent := c.Request.UserAgent(); {
	case strings.HasPrefix(agent, "EdgeTX-Buddy/"): // the desktop app
		return "buddy_app"
	// Companion doesn't set a name yet, and this is what Qt sends then.
	// Browsers always add details.
	case agent == "Mozilla/5.0", strings.HasPrefix(agent, "EdgeTX-Companion/"):
		return "companion"
	case strings.HasPrefix(agent, "Mozilla/5.0 ("):
		return "browser"
	}
	return "other"
}

// Parts of the user agent by operating system. The first match counts, as Android
// also mentions Linux, and iPhones Mac OS X. iPads mostly claim to be a Mac.
var systems = []struct{ part, name string }{
	{"Windows", "windows"},
	{"Android", "android"},
	{"iPhone", "ios"},
	{"iPad", "ios"},
	{"Macintosh", "macos"},
	{"macOS", "macos"},
	{"CrOS", "chromeos"},
	{"Linux", "linux"},
}

func requestOS(c *gin.Context) string {
	agent := c.Request.UserAgent()
	for _, system := range systems {
		if strings.Contains(agent, system.part) {
			return system.name
		}
	}
	return unknown
}

// countRejected counts a request with an error from bindBuildRequest.
func countRejected(err error) {
	reason := "invalid"
	switch {
	case errors.Is(err, artifactory.ErrReleaseNotSupported):
		reason = labelRelease
	case errors.Is(err, artifactory.ErrTargetNotSupported):
		reason = labelTarget
	case errors.Is(err, artifactory.ErrOptionFlagNotSupported):
		reason = "option"
	case errors.Is(err, artifactory.ErrOptionFlagNotSupportedByRelease):
		reason = "option_in_release"
	}
	metricBuildRequestRejected.WithLabelValues(reason).Inc()
}

// countRequest counts a valid request. All labels come from targets.json or a
// short list, so clients can't create any number of series.
func (app *Application) countRequest(
	c *gin.Context, req *artifactory.BuildRequest, job *artifactory.BuildJobDto,
) {
	metricBuildRequestTotal.WithLabelValues(req.Release, req.Target, string(job.Outcome)).Inc()
	for _, flag := range req.Flags {
		metricBuildRequestOption.WithLabelValues(flag.Name, flag.Value).Inc()
	}
	metricBuildRequestCountry.WithLabelValues(requestCountry(c, app.behindCloudflare)).Inc()
	metricBuildRequestClient.WithLabelValues(requestClient(c)).Inc()
	metricBuildRequestOS.WithLabelValues(requestOS(c)).Inc()
	if app.sources != nil {
		app.sources.Add(c.ClientIP())
	}
}

func countDelivery(req *artifactory.BuildRequest, job *artifactory.BuildJobDto) {
	if job.Status == artifactory.BuildSuccess {
		metricFirmwareDelivered.WithLabelValues(req.Release, req.Target).Inc()
	}
}

func setSources(window string, count uint64) {
	metricBuildRequestSources.WithLabelValues(window).Set(float64(count))
}

func RegisterMetrics() *prometheus.Registry {
	r := prometheus.NewRegistry()
	r.MustRegister(
		metricRequestTotal,
		metricRequestBody,
		metricResponseBody,
		metricRequestDuration,
		metricBuildRequestTotal,
		metricBuildRequestOption,
		metricBuildRequestCountry,
		metricBuildRequestClient,
		metricBuildRequestOS,
		metricBuildRequestRejected,
		metricBuildRequestSources,
		metricFirmwareDelivered,
		metricBuildRequestQueued,
		metricBuildRequestBuilding,
		metricBuildRequestFailed,
	)
	r.MustRegister(artifactory.Collectors()...)
	return r
}
