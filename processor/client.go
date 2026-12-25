package processor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/edgetx/cloudbuild/artifactory"
	log "github.com/sirupsen/logrus"
)

// requestTimeout has to be longer than the API lets a claim wait for a job.
const requestTimeout = 2 * time.Minute

var (
	ErrMissingAPIConfig = errors.New("api-url and worker-token are required")
	// ErrRejected is returned for requests that will never succeed.
	ErrRejected = errors.New("rejected by the API")
	ErrAPI      = errors.New("API error")
)

type HeartbeatRequest struct {
	Hostname    string          `json:"hostname"`
	Diagnostics json.RawMessage `json:"diagnostics,omitempty"`
}

type ClaimRequest struct {
	Hostname string `json:"hostname"`
}

// Client is the worker's only connection to the build server.
type Client struct {
	baseURL  *url.URL
	token    string
	hostname string
	http     *http.Client
}

func NewClient(apiURL, token, hostname string) (*Client, error) {
	if apiURL == "" || token == "" {
		return nil, ErrMissingAPIConfig
	}
	baseURL, err := url.Parse(apiURL)
	if err != nil {
		return nil, fmt.Errorf("invalid api-url: %w", err)
	}
	return &Client{
		baseURL:  baseURL.JoinPath("api", "worker"),
		token:    token,
		hostname: hostname,
		http:     &http.Client{Timeout: requestTimeout},
	}, nil
}

// post sends a request and decodes the answer into resp. It returns false if
// the answer was empty.
func (client *Client) post(ctx context.Context, path string, body, resp any) (bool, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return false, err
	}
	req, err := http.NewRequestWithContext(
		ctx, http.MethodPost,
		client.baseURL.JoinPath(path).String(), //nolint:gosec // the only variable part is an escaped job ID
		bytes.NewReader(data))
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+client.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.http.Do(req)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()

	switch {
	case res.StatusCode == http.StatusNoContent:
		return false, nil
	case res.StatusCode == http.StatusOK && resp != nil:
		return true, json.NewDecoder(res.Body).Decode(resp)
	case res.StatusCode >= 400:
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		kind := ErrAPI
		if res.StatusCode < 500 {
			kind = ErrRejected
		}
		return false, fmt.Errorf("%w: %s: %s", kind, res.Status, strings.TrimSpace(string(msg)))
	}
	return false, fmt.Errorf("%w: unexpected answer %s", ErrAPI, res.Status)
}

// Claim waits for a job and returns nil if there is none for a while.
func (client *Client) Claim(ctx context.Context) (*artifactory.BuildTask, error) {
	var task artifactory.BuildTask
	found, err := client.post(ctx, "claim", ClaimRequest{Hostname: client.hostname}, &task)
	if err != nil || !found {
		return nil, err
	}
	return &task, nil
}

func (client *Client) Finish(ctx context.Context, jobID string, result *artifactory.BuildResult) error {
	_, err := client.post(ctx, "jobs/"+url.PathEscape(jobID)+"/result", result, nil)
	return err
}

// RunHeartbeat tells the API regularly that this worker is alive.
func (client *Client) RunHeartbeat(ctx context.Context) {
	for {
		if err := client.Heartbeat(ctx, LatestDiagnostics()); err != nil {
			log.Errorf("failed to send heartbeat: %s", err)
		}
		if !sleep(ctx, HeartbeatInterval) {
			return
		}
	}
}

func (client *Client) Heartbeat(ctx context.Context, diagnostics []byte) error {
	_, err := client.post(ctx, "heartbeat", HeartbeatRequest{
		Hostname:    client.hostname,
		Diagnostics: diagnostics,
	}, nil)
	return err
}
