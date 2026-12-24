package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// APIError is a non-2xx response from the daemon control plane.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("daemon API error (HTTP %d)", e.Status)
	}
	return e.Message
}

// Client talks to the daemon control plane over loopback HTTP.
type Client struct {
	Addr   string
	Token  string
	HTTP   *http.Client
	Scheme string
}

// NewClient builds a client for an explicit loopback endpoint.
func NewClient(addr, token string) *Client {
	addr = strings.TrimSpace(addr)
	if !strings.Contains(addr, "://") {
		addr = "http://" + addr
	}
	u, err := url.Parse(addr)
	if err == nil && u.Host != "" {
		return &Client{Addr: u.Host, Token: token, Scheme: u.Scheme, HTTP: &http.Client{Timeout: 30 * time.Second}}
	}
	return &Client{Addr: strings.TrimPrefix(addr, "http://"), Token: token, Scheme: "http", HTTP: &http.Client{Timeout: 30 * time.Second}}
}

// ClientForDir resolves the endpoint from the environment or the daemon state
// file under dir.
func ClientForDir(dir string) (*Client, error) {
	if addr := strings.TrimSpace(os.Getenv("ATLAS_AGENT_DAEMON_ADDR")); addr != "" {
		token := strings.TrimSpace(os.Getenv("ATLAS_AGENT_DAEMON_TOKEN"))
		if token == "" {
			if state, err := LoadState(defaultDirIfEmpty(dir)); err == nil {
				token = state.Token
			}
		}
		return NewClient(addr, token), nil
	}
	state, err := LoadState(defaultDirIfEmpty(dir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("the Atlas daemon is not running (no endpoint at %s); start it with `atlas daemon`", statePath(defaultDirIfEmpty(dir)))
		}
		return nil, fmt.Errorf("read daemon state: %w", err)
	}
	return NewClient(state.Addr, state.Token), nil
}

func defaultDirIfEmpty(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return DefaultDir()
	}
	return dir
}

func (c *Client) baseURL() string {
	scheme := c.Scheme
	if scheme == "" {
		scheme = "http"
	}
	return scheme + "://" + c.Addr
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	u := c.baseURL() + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var payload struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &payload)
		return &APIError{Status: resp.StatusCode, Message: payload.Error}
	}
	if out == nil {
		return nil
	}
	if raw, ok := out.(*string); ok {
		*raw = string(data)
		return nil
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// Health checks that the daemon answers.
func (c *Client) Health(ctx context.Context) error {
	return c.do(ctx, http.MethodGet, "/v1/health", nil, nil, nil)
}

// Stats fetches queue totals.
func (c *Client) Stats(ctx context.Context) (Stats, error) {
	var stats Stats
	err := c.do(ctx, http.MethodGet, "/v1/stats", nil, nil, &stats)
	return stats, err
}

// Submit enqueues a job and reports whether it was newly created.
func (c *Client) Submit(ctx context.Context, req SubmitRequest) (Job, bool, error) {
	var payload struct {
		Job     Job  `json:"job"`
		Created bool `json:"created"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/jobs", nil, req, &payload); err != nil {
		return Job{}, false, err
	}
	return payload.Job, payload.Created, nil
}

// ListJobs lists jobs with an optional filter.
func (c *Client) ListJobs(ctx context.Context, filter ListFilter) ([]Job, error) {
	query := url.Values{}
	if filter.Status != "" {
		query.Set("status", string(filter.Status))
	}
	if filter.Workspace != "" {
		query.Set("workspace", filter.Workspace)
	}
	if filter.Limit > 0 {
		query.Set("limit", strconv.Itoa(filter.Limit))
	}
	if filter.Offset > 0 {
		query.Set("offset", strconv.Itoa(filter.Offset))
	}
	var payload struct {
		Jobs []Job `json:"jobs"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/jobs", query, nil, &payload); err != nil {
		return nil, err
	}
	return payload.Jobs, nil
}

// GetJob fetches one job.
func (c *Client) GetJob(ctx context.Context, id string) (Job, error) {
	var payload struct {
		Job Job `json:"job"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/jobs/"+url.PathEscape(id), nil, nil, &payload); err != nil {
		return Job{}, err
	}
	return payload.Job, nil
}

// Events fetches state transitions for a job.
func (c *Client) Events(ctx context.Context, id string, limit int) ([]Event, error) {
	query := url.Values{}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	var payload struct {
		Events []Event `json:"events"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/jobs/"+url.PathEscape(id)+"/events", query, nil, &payload); err != nil {
		return nil, err
	}
	return payload.Events, nil
}

// Logs fetches the tail of a job's JSONL output log.
func (c *Client) Logs(ctx context.Context, id string, tailBytes int) (string, error) {
	query := url.Values{}
	if tailBytes > 0 {
		query.Set("tail", strconv.Itoa(tailBytes))
	}
	var out string
	if err := c.do(ctx, http.MethodGet, "/v1/jobs/"+url.PathEscape(id)+"/logs", query, nil, &out); err != nil {
		return "", err
	}
	return out, nil
}

func (c *Client) jobAction(ctx context.Context, id, action string, body any) (Job, error) {
	var payload struct {
		Job Job `json:"job"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/jobs/"+url.PathEscape(id)+"/"+action, nil, body, &payload); err != nil {
		return Job{}, err
	}
	return payload.Job, nil
}

// Cancel cancels a job.
func (c *Client) Cancel(ctx context.Context, id, reason string) (Job, error) {
	return c.jobAction(ctx, id, "cancel", map[string]string{"reason": reason})
}

// Pause pauses a queued job.
func (c *Client) Pause(ctx context.Context, id string) (Job, error) {
	return c.jobAction(ctx, id, "pause", nil)
}

// Resume resumes a paused job.
func (c *Client) Resume(ctx context.Context, id string) (Job, error) {
	return c.jobAction(ctx, id, "resume", nil)
}

// Retry retries a terminal job.
func (c *Client) Retry(ctx context.Context, id string) (Job, error) {
	return c.jobAction(ctx, id, "retry", nil)
}

// Delete removes a terminal job.
func (c *Client) Delete(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/jobs/"+url.PathEscape(id), nil, nil, nil)
}

// Stop asks the daemon to shut down.
func (c *Client) Stop(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/stop", nil, nil, nil)
}
