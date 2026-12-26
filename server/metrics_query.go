package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
)

const (
	metricsQueryTimeout = 30 * time.Second
	maxMetricsResponse  = 16 << 20
)

var (
	errMetricsURL      = errors.New("metrics-url has to be a http or https URL")
	errMetricsRedirect = errors.New("unexpected redirect")
)

// metricsQuery lets the dashboard read from Prometheus or VictoriaMetrics.
// Only queries get through, as these servers can also change or delete data.
type metricsQuery struct {
	base   *url.URL
	client *http.Client
}

func newMetricsQuery(address string) (*metricsQuery, error) {
	base, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errMetricsURL, err)
	}
	if (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return nil, errMetricsURL
	}
	return &metricsQuery{
		base: base,
		client: &http.Client{
			Timeout:       metricsQueryTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return errMetricsRedirect },
		},
	}, nil
}

// handler forwards to a function of the Prometheus API, with these parameters.
func (m *metricsQuery) handler(function string, params ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		query := url.Values{}
		for _, name := range params {
			if value, ok := c.GetQuery(name); ok {
				query.Set(name, value)
			}
		}
		target := m.base.JoinPath("api/v1", function) //nolint:gosec // only fixed names
		target.RawQuery = query.Encode()
		if err := m.forward(c, target.String()); err != nil {
			log.Errorf("failed to query metrics: %s", err)
			c.AbortWithStatusJSON(http.StatusBadGateway, NewErrorResponse("the metrics can't be reached"))
		}
	}
}

func (m *metricsQuery) forward(c *gin.Context, target string) error {
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	res, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxMetricsResponse))
	if err != nil {
		return err
	}
	c.Data(res.StatusCode, "application/json", body)
	return nil
}

// addMetricsRoutes adds the functions for the metrics page.
func addMetricsRoutes(rg *gin.RouterGroup, address string, admin func(gin.HandlerFunc) gin.HandlerFunc) error {
	if address == "" {
		off := admin(func(c *gin.Context) {
			c.AbortWithStatusJSON(http.StatusNotImplemented, NewErrorResponse("metrics-url is not configured"))
		})
		rg.GET("/metrics/query", off)
		rg.GET("/metrics/query_range", off)
		return nil
	}
	m, err := newMetricsQuery(address)
	if err != nil {
		return err
	}
	rg.GET("/metrics/query", admin(m.handler("query", "query", "time")))
	rg.GET("/metrics/query_range", admin(m.handler("query_range", "query", "start", "end", "step")))
	return nil
}
