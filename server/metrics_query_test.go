package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/edgetx/cloudbuild/auth"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	adminToken  = "ADMIN-secret"
	workerToken = "WORKER-secret"
)

func metricsRouter(t *testing.T, address string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	require.NoError(t, addMetricsRoutes(router.Group("/api"), address, func(h gin.HandlerFunc) gin.HandlerFunc {
		return BearerAuth(fakeAuth{}, auth.RoleAdmin, h)
	}))
	return router
}

func getMetrics(router *gin.Engine, path, token string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	router.ServeHTTP(w, req)
	return w
}

func TestMetricsQuery(t *testing.T) {
	var asked []string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.String())
		assert.Empty(t, r.Header.Get("Authorization"), "the token stays here")
		if r.URL.Query().Get("query") == "broken(" {
			w.WriteHeader(http.StatusUnprocessableEntity)
		}
		_, _ = w.Write([]byte(`{"status":"x"}`))
	}))
	defer backend.Close()
	router := metricsRouter(t, backend.URL+"/prometheus/")

	w := getMetrics(router, "/api/metrics/query?query=up%7Ba%3D%22b%22%7D&extra_label=x", adminToken)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.JSONEq(t, `{"status":"x"}`, w.Body.String())
	getMetrics(router, "/api/metrics/query_range?query=up&start=1&end=2&step=60s", adminToken)
	assert.Equal(t, []string{
		"GET /prometheus/api/v1/query?query=up%7Ba%3D%22b%22%7D",
		"GET /prometheus/api/v1/query_range?end=2&query=up&start=1&step=60s",
	}, asked)
	assert.Equal(t, http.StatusUnprocessableEntity,
		getMetrics(router, "/api/metrics/query?query=broken(", adminToken).Code)

	asked = nil
	for _, token := range []string{"", "nonsense", workerToken} {
		code := getMetrics(router, "/api/metrics/query?query=up", token).Code
		assert.Contains(t, []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden}, code, token)
	}
	assert.Equal(t, http.StatusNotFound,
		getMetrics(router, "/api/metrics/admin/tsdb/delete_series", adminToken).Code)
	assert.Empty(t, asked)
}

func TestMetricsQueryFailures(t *testing.T) {
	backend := httptest.NewServer(http.RedirectHandler("http://example.com/", http.StatusFound))
	defer backend.Close()
	assert.Equal(t, http.StatusBadGateway,
		getMetrics(metricsRouter(t, backend.URL), "/api/metrics/query?query=up", adminToken).Code)
	assert.Equal(t, http.StatusNotImplemented,
		getMetrics(metricsRouter(t, ""), "/api/metrics/query?query=up", adminToken).Code)
	for _, address := range []string{"localhost:8428", "file:///etc", "http://", "://"} {
		assert.ErrorIs(t, addMetricsRoutes(gin.New().Group("/api"), address, nil), errMetricsURL, address)
	}
}
