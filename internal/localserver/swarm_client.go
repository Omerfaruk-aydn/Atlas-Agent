package localserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	stdpath "path"
	"time"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/proto"
)

// SwarmClient is a lightweight typed HTTP client for discovering and
// controlling active swarms on a running local Atlas server.
type SwarmClient struct {
	network string
	addr    string
	http    *http.Client
}

// DefaultSwarmClient connects to ATLAS_HOST if set, or DefaultHost otherwise.
func DefaultSwarmClient() (*SwarmClient, error) {
	u, err := ParseHostURL(ConfiguredHost())
	if err != nil {
		return nil, err
	}
	return NewSwarmClient(u.Scheme, u.Host), nil
}

// NewSwarmClient builds a SwarmClient targeting network and addr.
func NewSwarmClient(network, addr string) *SwarmClient {
	c := &SwarmClient{network: network, addr: addr}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return Dial(ctx, c.network, c.addr)
	}
	if network == "npipe" || network == "unix" {
		tr.DisableCompression = true
	}
	c.http = &http.Client{Transport: tr, Timeout: 15 * time.Second}
	return c
}

func (c *SwarmClient) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	u := &url.URL{Scheme: "http", Host: c.addr, Path: stdpath.Join("/v1", path)}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return err
	}
	if c.network == "npipe" || c.network == "unix" {
		req.Host = DummyHost
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	token, err := ReadToken(c.network, c.addr)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rsp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer rsp.Body.Close()
	if rsp.StatusCode != http.StatusOK {
		var pe proto.Error
		if json.NewDecoder(rsp.Body).Decode(&pe) == nil && pe.Message != "" {
			return fmt.Errorf("status %d: %s", rsp.StatusCode, pe.Message)
		}
		return fmt.Errorf("status %d", rsp.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(rsp.Body).Decode(out)
}

// ListWorkspaces returns all open workspaces on the server.
func (c *SwarmClient) ListWorkspaces(ctx context.Context) ([]proto.Workspace, error) {
	var ws []proto.Workspace
	err := c.do(ctx, http.MethodGet, "/workspaces", nil, &ws)
	return ws, err
}

// GetWorkspace returns metadata for a single workspace.
func (c *SwarmClient) GetWorkspace(ctx context.Context, workspaceID string) (proto.Workspace, error) {
	var ws proto.Workspace
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("/workspaces/%s", workspaceID), nil, &ws)
	return ws, err
}

// ListActiveSwarms returns only the sessions with an active swarm in
// workspaceID, avoiding N+1 per-session queries.
func (c *SwarmClient) ListActiveSwarms(ctx context.Context, workspaceID string) ([]proto.ActiveSwarm, error) {
	var swarms []proto.ActiveSwarm
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("/workspaces/%s/agent/swarms", workspaceID), nil, &swarms)
	return swarms, err
}

// GetSwarm returns the swarm status for a single workspace session.
func (c *SwarmClient) GetSwarm(ctx context.Context, workspaceID, sessionID string) (proto.SwarmStatus, error) {
	st := proto.EmptySwarmStatus()
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("/workspaces/%s/agent/sessions/%s/swarm", workspaceID, sessionID), nil, &st)
	return st, err
}

// StopSwarm stops the active swarm on workspaceID/sessionID.
func (c *SwarmClient) StopSwarm(ctx context.Context, workspaceID, sessionID string) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/workspaces/%s/agent/sessions/%s/swarm", workspaceID, sessionID), proto.AgentSwarmRequest{Task: ""}, nil)
}

// StopSwarmWorker cancels a single background worker of a swarm.
func (c *SwarmClient) StopSwarmWorker(ctx context.Context, workspaceID, sessionID, workerID string) error {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("/workspaces/%s/agent/sessions/%s/swarm/workers/%s", workspaceID, sessionID, url.PathEscape(workerID)), nil, nil)
}

// SendSwarmMessage posts an owner instruction to a swarm's team board.
func (c *SwarmClient) SendSwarmMessage(ctx context.Context, workspaceID, sessionID, text string) error {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/workspaces/%s/agent/sessions/%s/swarm/messages", workspaceID, sessionID), proto.AgentSwarmMessageRequest{Text: text}, nil)
}
