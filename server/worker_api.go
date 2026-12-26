package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	"github.com/edgetx/cloudbuild/auth"
	"github.com/edgetx/cloudbuild/processor"
	"github.com/gin-gonic/gin"
	log "github.com/sirupsen/logrus"
)

const (
	// claimTimeout is how long a worker waits for a job in one request.
	// Proxies usually give up on requests after 60 seconds or more.
	claimTimeout = 25 * time.Second

	claimRoute = "/api/worker/claim"

	maxWorkerRequestSize = 1 << 20
	// Firmware is sent as base64, which is a third larger.
	maxResultSize = 100 << 20
)

// errInternal is all that workers are told about problems of the API.
var errInternal = errors.New("internal error")

type workerJobs interface {
	ClaimBuild(ctx context.Context, worker string) (*artifactory.BuildTask, error)
	FinishBuild(ctx context.Context, jobID string, result *artifactory.BuildResult) error
}

type workerRegistry interface {
	Heartbeat(name string, diagnostics []byte) error
}

// workerAPI is all that workers can access. It never returns credentials.
type workerAPI struct {
	jobs         workerJobs
	registry     workerRegistry
	claimTimeout time.Duration
}

func newWorkerAPI(jobs workerJobs, registry workerRegistry) *workerAPI {
	return &workerAPI{jobs: jobs, registry: registry, claimTimeout: claimTimeout}
}

func (api *workerAPI) addRoutes(rg *gin.RouterGroup, authenticator Authenticator, host string) {
	worker := func(handler gin.HandlerFunc) gin.HandlerFunc {
		return onHost(host, BearerAuth(authenticator, auth.RoleWorker, handler))
	}
	rg.POST("/heartbeat", worker(api.heartbeat))
	rg.POST("/claim", worker(api.claim))
	rg.POST("/jobs/:id/result", worker(api.result))
}

// workerName identifies a worker by its token, and by its host name if several
// workers share a token.
func workerName(c *gin.Context, hostname string) string {
	name := "unknown"
	if value, ok := c.Get(tokenKey); ok {
		if token, ok := value.(*auth.AuthToken); ok {
			name = token.User
		}
	}
	if hostname == "" || hostname == name {
		return name
	}
	return name + "@" + hostname
}

func bindWorkerRequest(c *gin.Context, maxSize int64, req any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxSize)
	if err := c.ShouldBindJSON(req); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, NewErrorResponse(err.Error()))
		} else {
			UnprocessableEntityResponse(c, err.Error())
		}
		return false
	}
	return true
}

func (api *workerAPI) heartbeat(c *gin.Context) {
	var req processor.HeartbeatRequest
	if !bindWorkerRequest(c, maxWorkerRequestSize, &req) {
		return
	}
	name := workerName(c, req.Hostname)
	if err := api.registry.Heartbeat(name, req.Diagnostics); err != nil {
		log.Errorf("failed to record the heartbeat of %s: %s", name, err)
		ServiceUnavailableResponse(c, errInternal)
		return
	}
	c.Status(http.StatusNoContent)
}

func (api *workerAPI) claim(c *gin.Context) {
	var req processor.ClaimRequest
	if !bindWorkerRequest(c, maxWorkerRequestSize, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), api.claimTimeout)
	defer cancel()

	name := workerName(c, req.Hostname)
	task, err := api.jobs.ClaimBuild(ctx, name)
	if err != nil {
		log.Errorf("failed to find a job for %s: %s", name, err)
		ServiceUnavailableResponse(c, errInternal)
		return
	}
	if task == nil {
		c.Status(http.StatusNoContent)
		return
	}
	log.Infof("job %s (%s %s) goes to %s", task.JobID, task.Release, task.Target, name)
	c.JSON(http.StatusOK, task)
}

func (api *workerAPI) result(c *gin.Context) {
	var result artifactory.BuildResult
	if !bindWorkerRequest(c, maxResultSize, &result) {
		return
	}
	// The worker is done, so the result is stored even if it disconnects now.
	err := api.jobs.FinishBuild(context.WithoutCancel(c.Request.Context()), c.Param("id"), &result)
	switch {
	case err == nil:
		c.Status(http.StatusNoContent)
	case errors.Is(err, artifactory.ErrLeaseLost):
		c.AbortWithStatusJSON(http.StatusConflict, NewErrorResponse(err.Error()))
	case errors.Is(err, artifactory.ErrBuildNotFound):
		c.AbortWithStatusJSON(http.StatusNotFound, NewErrorResponse(err.Error()))
	case errors.Is(err, artifactory.ErrEmptyResult):
		UnprocessableEntityResponse(c, err.Error())
	default:
		log.Errorf("failed to store the result of job %s: %s", c.Param("id"), err)
		ServiceUnavailableResponse(c, errInternal)
	}
}
