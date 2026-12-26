package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"

	log "github.com/sirupsen/logrus"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/edgetx/cloudbuild/auth"
	"github.com/edgetx/cloudbuild/config"
	"github.com/edgetx/cloudbuild/processor"
	"github.com/edgetx/cloudbuild/targets"
	"github.com/edgetx/cloudbuild/usage"
	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	ginlogrus "github.com/toorop/gin-logrus"
)

const (
	staticContentDir = "./static"
	defaultFile      = "./static/index.html"
)

var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrNotFound       = errors.New("object not found")
)

type Application struct {
	artifactory *artifactory.Artifactory
	auth        Authenticator
	workers     *processor.WorkerDB
	promReg     *prometheus.Registry
	sources     *usage.Sources

	behindCloudflare bool
}

func New(
	ctx context.Context,
	art *artifactory.Artifactory,
	auth Authenticator,
	workers *processor.WorkerDB,
	sources *usage.Sources,
) *Application {
	r := RegisterMetrics()
	go art.RunMetrics(
		metricBuildRequestQueued,
		metricBuildRequestBuilding,
		metricBuildRequestFailed,
	)
	go sources.Run(ctx, setSources)
	return &Application{
		artifactory: art,
		auth:        auth,
		workers:     workers,
		promReg:     r,
		sources:     sources,
	}
}

func bindQuery(c *gin.Context, query interface{}) error {
	if err := c.ShouldBindQuery(query); err != nil {
		BadRequestResponse(c, err)
		return err
	}
	return nil
}

func bindBuildRequest(c *gin.Context) (*artifactory.BuildRequest, error) {
	req := artifactory.NewBuildRequest()
	if err := c.ShouldBindBodyWith(req, binding.JSON); err != nil {
		UnprocessableEntityResponse(c, err.Error())
		return nil, err
	}
	if err := req.Validate(); err != nil {
		UnprocessableEntityResponse(c, err.Error())
		return nil, err
	}
	return req, nil
}

func (app *Application) metricsHandler() gin.HandlerFunc {
	h := promhttp.HandlerFor(
		app.promReg,
		promhttp.HandlerOpts{},
	)
	return func(c *gin.Context) {
		h.ServeHTTP(c.Writer, c.Request)
	}
}

func (app *Application) listBuildJobs(c *gin.Context) {
	var query artifactory.JobQuery
	if bindQuery(c, &query) != nil {
		return
	}

	if err := query.Validate(); err != nil {
		BadRequestResponse(c, err)
		return
	}

	jobs, err := app.artifactory.ListJobs(&query)
	if err != nil {
		ServiceUnavailableResponse(c, err)
		return
	}
	c.JSON(http.StatusOK, jobs)
}

func (app *Application) deleteBuildJob(c *gin.Context) {
	jobID := c.Param("id")
	if jobID == "" {
		BadRequestResponse(c, ErrInvalidRequest)
		return
	}
	err := app.artifactory.DeleteJob(c.Request.Context(), jobID)
	if err != nil {
		ServiceUnavailableResponse(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "ok"})
}

func (app *Application) getBuildJobLogs(c *gin.Context) {
	jobID := c.Param("id")
	if jobID == "" {
		BadRequestResponse(c, ErrInvalidRequest)
		return
	}
	logs, err := app.artifactory.GetLogs(jobID)
	if err != nil {
		ServiceUnavailableResponse(c, err)
		return
	}
	if logs == nil {
		c.AbortWithStatusJSON(
			http.StatusNotFound,
			NewErrorResponse("job not found"),
		)
		return
	}
	c.JSON(http.StatusOK, logs)
}

func (app *Application) listWorkers(c *gin.Context) {
	workers, err := app.workers.List()
	if err != nil {
		ServiceUnavailableResponse(c, err)
		return
	}
	c.JSON(http.StatusOK, processor.WorkersDtoFromModels(workers))
}

func (app *Application) writeTargets(c *gin.Context) {
	var targetsDef targets.TargetsDef
	if err := c.BindJSON(&targetsDef); err != nil {
		UnprocessableEntityResponse(c, err.Error())
		return
	}
	targets.SetTargets(&targetsDef)
	c.JSON(http.StatusOK, gin.H{"message": "ok"})
}

func (app *Application) createBuildJob(c *gin.Context) {
	req, err := bindBuildRequest(c)
	if err != nil {
		countRejected(err)
		return
	}

	job, err := app.artifactory.CreateBuildJob(c.ClientIP(), req)
	if err != nil {
		ServiceUnavailableResponse(c, err)
		return
	}

	app.countRequest(c, req, job)
	countDelivery(req, job)
	c.JSON(http.StatusCreated, job)
}

func (app *Application) buildJobStatus(c *gin.Context) {
	req, err := bindBuildRequest(c)
	if err != nil {
		return
	}
	job, err := app.artifactory.GetBuild(req)
	if err != nil && !errors.Is(err, artifactory.ErrBuildNotFound) {
		ServiceUnavailableResponse(c, err)
		return
	}
	if job == nil {
		c.AbortWithStatusJSON(
			http.StatusNotFound,
			NewErrorResponse("no such job"),
		)
		return
	}
	countDelivery(req, job)
	c.JSON(http.StatusOK, job)
}

func (app *Application) getTargets(c *gin.Context) {
	c.JSON(http.StatusOK, targets.GetTargets())
}

// onHost hides a route from requests to other host names. This is not a
// replacement for authentication, but lets a proxy that decides by host name
// protect the route. An empty host allows all.
func onHost(host string, handler gin.HandlerFunc) gin.HandlerFunc {
	if host == "" {
		return handler
	}
	return func(c *gin.Context) {
		name := c.Request.Host
		if h, _, err := net.SplitHostPort(name); err == nil {
			name = h
		}
		if !strings.EqualFold(name, host) {
			routeNotFound(c)
			return
		}
		handler(c)
	}
}

func routeNotFound(c *gin.Context) {
	c.AbortWithStatusJSON(
		http.StatusNotFound,
		NewErrorResponse("route not found"),
	)
}

func (app *Application) addAPIRoutes(rg *gin.RouterGroup, opts *config.CloudbuildOpts) error {
	admin := func(handler gin.HandlerFunc) gin.HandlerFunc {
		return onHost(opts.AdminHost, BearerAuth(app.auth, auth.RoleAdmin, handler))
	}
	rg.GET("/jobs", admin(app.listBuildJobs))
	rg.DELETE("/job/:id", admin(app.deleteBuildJob))
	rg.GET("/logs/:id", admin(app.getBuildJobLogs))
	rg.GET("/workers", admin(app.listWorkers))
	rg.PUT("/targets", admin(app.writeTargets))
	// public
	rg.POST("/jobs", app.createBuildJob)
	rg.POST("/status", app.buildJobStatus)
	rg.GET("/targets", app.getTargets)
	// workers
	newWorkerAPI(app.artifactory, app.workers).
		addRoutes(rg.Group("/worker"), app.auth, opts.WorkerHost)
	return addMetricsRoutes(rg, opts.MetricsURL, admin)
}

func debugRoutes(method, path, _ string, _ int) {
	log.WithFields(log.Fields{
		"method": method,
		"path":   path,
	}).Debugf("endpoint")
}

func (app *Application) Start(listen string, opts *config.CloudbuildOpts) error {
	gin.DebugPrintRouteFunc = debugRoutes
	router := gin.New()
	router.Use(ginlogrus.Logger(log.New()))
	router.Use(gin.Recovery())

	if opts.TrustedPlatform == "cloudflare" {
		router.TrustedPlatform = gin.PlatformCloudflare
		app.behindCloudflare = true
	} else {
		router.SetTrustedProxies(nil) //nolint:errcheck
	}

	// later this should server static content (dashboard app?)
	router.Use(static.ServeRoot("/", staticContentDir))
	router.GET("/metrics", app.metricsHandler())

	api := router.Group("/api")
	api.Use(GinMetrics)
	api.Use(func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
	})
	if err := app.addAPIRoutes(api, opts); err != nil {
		return err
	}

	// catch-all route to serve the UI
	router.NoRoute(func(c *gin.Context) {
		path := c.Request.URL.Path
		if strings.HasPrefix(path, "/api") {
			routeNotFound(c)
		} else {
			c.File(defaultFile)
		}
	})

	var network string

	switch {
	case strings.HasPrefix(listen, "0.0.0.0"):
		network = "tcp4" // IPv4 only
	case listen == "" || strings.HasPrefix(listen, ":"):
		network = "tcp" // Dual-stack (default Go behavior)
	default:
		network = "tcp" // Let Go decide based on the address
	}

	listener, err := net.Listen(network, listen)
	if err != nil {
		return err
	}
	defer listener.Close()

	return router.RunListener(listener)
}
