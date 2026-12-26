package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/stretchr/testify/assert"
)

func scrape(t *testing.T) string {
	t.Helper()
	w := httptest.NewRecorder()
	promhttp.HandlerFor(RegisterMetrics(), promhttp.HandlerOpts{}).
		ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return w.Body.String()
}

func requestContext(headers map[string]string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/api/jobs", nil)
	for name, value := range headers {
		c.Request.Header.Set(name, value)
	}
	return c
}

func TestRequestCountry(t *testing.T) {
	c := requestContext(map[string]string{countryHeader: "AU"})
	assert.Equal(t, "AU", requestCountry(c, true))
	assert.Equal(t, unknown, requestCountry(c, false), "only Cloudflare can be trusted")
	for _, value := range []string{"", "au", "Australia", "A\"", "T"} {
		assert.Equal(t, unknown, requestCountry(requestContext(map[string]string{countryHeader: value}), true))
	}
	assert.Equal(t, "T1", requestCountry(requestContext(map[string]string{countryHeader: "T1"}), true), "Tor")
}

func TestRequestClient(t *testing.T) {
	browser := "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36"
	for _, test := range []struct {
		want    string
		headers map[string]string
	}{
		{"buddy", map[string]string{"Origin": "https://buddy.edgetx.org", "User-Agent": browser}},
		{"buddy", map[string]string{"Referer": "https://buddy.edgetx.org/assets/worker.js"}},
		{"browser", map[string]string{"User-Agent": browser}},
		{"browser", map[string]string{"Origin": "https://buddy.edgetx.org.example.com", "User-Agent": browser}},
		{"other", map[string]string{"User-Agent": "curl/8.14.1"}},
		{"other", map[string]string{"Referer": "://"}},
	} {
		assert.Equal(t, test.want, requestClient(requestContext(test.headers)), test.headers)
	}
}

func TestRequestMetrics(t *testing.T) {
	app := &Application{behindCloudflare: true}
	req := &artifactory.BuildRequest{
		Release: "v9.9.9", Target: "testradio",
		Flags: []artifactory.OptionFlag{{Name: "language", Value: "XX"}},
	}
	job := &artifactory.BuildJobDto{Status: artifactory.WaitingForBuild, Outcome: artifactory.OutcomeNew}
	c := requestContext(map[string]string{countryHeader: "NZ"})
	app.countRequest(c, req, job)
	countDelivery(req, job)
	assert.NotContains(t, scrape(t), "firmware_delivered_total{", "there is no link yet")
	job.Status, job.Outcome = artifactory.BuildSuccess, artifactory.OutcomeReady
	app.countRequest(c, req, job)
	countDelivery(req, job)
	countRejected(fmt.Errorf("x: %w", artifactory.ErrTargetNotSupported))
	countRejected(errors.New("no JSON")) //nolint:err113 // only here

	metrics := scrape(t)
	for _, line := range []string{
		`build_request_total{outcome="new",release="v9.9.9",target="testradio"} 1`,
		`build_request_total{outcome="ready",release="v9.9.9",target="testradio"} 1`,
		`build_request_option_total{option="language",value="XX"} 2`,
		`build_request_country_total{country="NZ"} 2`,
		`firmware_delivered_total{release="v9.9.9",target="testradio"} 1`,
		`build_request_rejected_total{reason="target"} 1`,
		`build_request_rejected_total{reason="invalid"} 1`,
	} {
		assert.Contains(t, metrics, line)
	}
}

func TestRequestDuration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(GinMetrics)
	ok := func(c *gin.Context) { c.Status(http.StatusOK) }
	router.GET("/api/test/:id", ok)
	router.POST(claimRoute, ok)
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/api/test/1"},
		{http.MethodGet, "/api/test/2"},
		{http.MethodPost, claimRoute},
		{http.MethodGet, "/api/nothing/here"},
	} {
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(r.method, r.path, nil))
	}
	metrics := scrape(t)
	assert.Contains(t, metrics, `http_request_duration_seconds_count{route="GET /api/test/:id"} 2`)
	assert.NotContains(t, metrics, "worker/claim")
	assert.NotContains(t, strings.ToLower(metrics), "nothing")
}
