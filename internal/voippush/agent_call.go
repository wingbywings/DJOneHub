package voippush

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iniwex5/vohive/internal/callsignal"
)

// AgentCallNotification uses the regular APNs alert token and app alert topic,
// notifying paired iPhones when an AI-answered call finishes.
type AgentCallNotification struct {
	ID             string    `json:"id"`
	HubID          string    `json:"hub_id"`
	ModuleID       string    `json:"module_id"`
	InstallationID string    `json:"installation_id,omitempty"`
	CallID         string    `json:"call_id"`
	Number         string    `json:"number,omitempty"`
	ModuleName     string    `json:"module_name,omitempty"`
	Summary        string    `json:"summary,omitempty"`
	MessageCount   int       `json:"message_count,omitempty"`
	Timestamp      time.Time `json:"timestamp"`
}

type AgentCallSender interface {
	Environment() string
	SendAgentCall(context.Context, string, AgentCallNotification) (Result, error)
}

func (n AgentCallNotification) Valid() bool {
	id, err := hex.DecodeString(n.ID)
	if err != nil || len(id) != 32 || hex.EncodeToString(id) != n.ID {
		return false
	}
	if !callsignal.ID(n.ModuleID) || !callsignal.ID(n.CallID) || n.Timestamp.IsZero() {
		return false
	}
	if n.InstallationID != "" && !callsignal.ID(n.InstallationID) {
		return false
	}
	if len(n.Number) > 64 || !utf8.ValidString(n.Number) ||
		len(n.ModuleName) > 128 || !utf8.ValidString(n.ModuleName) ||
		len(n.Summary) > 1024 || !utf8.ValidString(n.Summary) ||
		n.MessageCount < 0 {
		return false
	}
	return true
}

func (c *Client) SendAgentCall(ctx context.Context, token string, n AgentCallNotification) (Result, error) {
	if !ValidToken(token) || !n.Valid() || !callsignal.ID(n.HubID) || !callsignal.ID(n.InstallationID) {
		return Result{}, ErrDelivery
	}
	caller := strings.TrimSpace(n.Number)
	if caller == "" {
		caller = "未知号码"
	}
	title := "AI 已接听 · " + caller
	summary := strings.TrimSpace(n.Summary)
	if summary == "" {
		if n.MessageCount > 0 {
			summary = "共 " + strconv.Itoa(n.MessageCount) + " 条通话转写，点击查看详情"
		} else {
			summary = "有新的 AI 接听记录，点击查看详情"
		}
	}
	metadata := map[string]any{
		"id":              n.ID,
		"hub_id":          n.HubID,
		"module_id":       n.ModuleID,
		"installation_id": n.InstallationID,
		"call_id":         n.CallID,
		"number":          caller,
		"timestamp":       n.Timestamp.UTC(),
	}
	runes := []rune(summary)
	for count := len(runes); count >= 0; {
		body := string(runes[:count])
		if count < len(runes) {
			body += "…"
		}
		alert := map[string]string{"title": title, "body": body}
		if name := strings.TrimSpace(n.ModuleName); name != "" {
			alert["subtitle"] = name
		}
		payload, err := json.Marshal(map[string]any{
			"aps": map[string]any{
				"alert":     alert,
				"sound":     "default",
				"thread-id": "agent-call-" + n.ModuleID,
			},
			"agent_call": metadata,
		})
		if err != nil {
			return Result{}, ErrDelivery
		}
		if len(payload) <= 4096 {
			return c.sendPayload(ctx, token, payload, "alert", c.config.BundleID,
				strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 10), "", n.ID)
		}
		remove := (len(payload) - 4096 + 5) / 6
		if remove > count {
			remove = count
		}
		if remove == 0 {
			break
		}
		count -= remove
	}
	return Result{}, ErrDelivery
}
