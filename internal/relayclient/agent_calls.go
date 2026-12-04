package relayclient

import (
	"context"
	"net/http"

	"github.com/iniwex5/vohive/internal/agentcalls"
	"github.com/iniwex5/vohive/internal/voippush"
)

// PublishAgentCalls sends a full AI call record snapshot for every module in
// the Hub scope. The Relay keeps it in memory only.
func (c *Client) PublishAgentCalls(ctx context.Context, access, revision string, modules []agentcalls.Module) error {
	if !agentcalls.ValidRevision(revision) {
		return ErrRequest
	}
	var result struct {
		Updated bool `json:"updated"`
	}
	body := map[string]any{"revision": revision, "modules": modules}
	if err := c.request(ctx, http.MethodPut, "/v1/agent-calls", access, body, &result); err != nil {
		return err
	}
	if !result.Updated {
		return ErrRequest
	}
	return nil
}

// KeepAliveAgentCalls refreshes an unchanged snapshot. It returns false when
// the Relay no longer holds revision and a full publication is required.
func (c *Client) KeepAliveAgentCalls(ctx context.Context, access, revision string) (bool, error) {
	if !agentcalls.ValidRevision(revision) {
		return false, ErrRequest
	}
	var result struct {
		Updated bool `json:"updated"`
	}
	body := map[string]any{"revision": revision, "keepalive": true}
	if err := c.request(ctx, http.MethodPut, "/v1/agent-calls", access, body, &result); err != nil {
		return false, err
	}
	return result.Updated, nil
}

// SendAgentCallNotification asks the Relay to push an APNs alert to paired
// iPhones authorized for the module after an AI-answered call ends.
func (c *Client) SendAgentCallNotification(ctx context.Context, access string, notice voippush.AgentCallNotification) error {
	var result struct {
		Accepted  bool `json:"accepted"`
		Delivered int  `json:"delivered"`
	}
	if !notice.Valid() {
		return ErrRequest
	}
	if err := c.request(ctx, http.MethodPost, "/v1/agent-call-notifications", access, notice, &result); err != nil {
		return err
	}
	if !result.Accepted {
		return ErrRequest
	}
	return nil
}
