package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"strings"
	"time"

	"github.com/iniwex5/vohive/internal/agentcalls"
	"github.com/iniwex5/vohive/internal/relayclient"
	"github.com/iniwex5/vohive/internal/voippush"
)

const (
	remoteAgentCallCheckInterval     = 10 * time.Second
	remoteAgentCallKeepaliveInterval = 45 * time.Second
)

// remoteAgentCalls returns newest-first AI call records for each authorized
// line. Offline lines stay Known=false so the App keeps its local cache.
func (h *usbDeviceHub) remoteAgentCalls(ids []string) []agentcalls.Module {
	result := make([]agentcalls.Module, 0, len(ids))
	for _, id := range ids {
		entry := agentcalls.Module{ID: id, Calls: []agentcalls.Call{}}
		if a, ok := h.runtime(id); ok {
			entry.Known = true
			entry.Calls, entry.Total = a.remoteAgentCallRecords(agentcalls.MaxCallsPerModule)
		}
		result = append(result, entry)
	}
	return agentcalls.Fit(result, agentcalls.PublishBudget)
}

// remoteAgentCallRecords projects the Web "AI 接听记录" list for the App.
// Recording paths never leave the Mac; only availability is published.
func (a *app) remoteAgentCallRecords(limit int) ([]agentcalls.Call, int) {
	controller := a.ensureVoiceAgent()
	if controller.runtime == nil {
		return []agentcalls.Call{}, 0
	}
	controller.runtime.mu.Lock()
	records := cloneVoiceAgentCallRecords(controller.runtime.callRecords)
	controller.runtime.mu.Unlock()
	calls := make([]agentcalls.Call, 0, min(limit, len(records)))
	total := 0
	for index := len(records) - 1; index >= 0; index-- {
		record := records[index]
		call, ok := remoteAgentCall(record)
		if !ok {
			continue
		}
		total++
		if len(calls) >= limit {
			continue
		}
		if record.RecordingPath != "" {
			if resolved, err := a.resolveVoiceAgentRecording(record.RecordingPath); err == nil {
				if info, statErr := os.Stat(resolved); statErr == nil && info.Mode().IsRegular() {
					call.RecordingAvailable = true
				}
			}
		}
		calls = append(calls, call)
	}
	return calls, total
}

func remoteAgentCall(record voiceAgentCallRecord) (agentcalls.Call, bool) {
	direction := record.Direction
	if direction != "outgoing" {
		direction = "incoming"
	}
	call := agentcalls.Call{
		CallID: record.CallID, Number: agentcalls.Clean(record.Number, 64), Direction: direction,
		Provider: agentcalls.Clean(record.Provider, 64), StartedAt: record.StartedAt.UTC(),
		Messages: []agentcalls.Message{},
	}
	if !agentcalls.ID(call.CallID) || call.StartedAt.IsZero() {
		return call, false
	}
	if record.EndedAt != nil {
		ended := record.EndedAt.UTC()
		if ended.Before(call.StartedAt) {
			ended = call.StartedAt
		}
		call.EndedAt = &ended
	}
	for _, message := range record.Messages {
		if message.Role != "caller" && message.Role != "ai" {
			continue
		}
		text := agentcalls.Clean(message.Text, agentcalls.MaxMessageBytes)
		if text == "" {
			continue
		}
		if len(call.Messages) >= agentcalls.MaxMessagesPerCall {
			call.Truncated = true
			break
		}
		at := message.At.UTC()
		if at.IsZero() {
			at = call.StartedAt
		}
		call.Messages = append(call.Messages, agentcalls.Message{Role: message.Role, Text: text, At: at})
	}
	return call, agentcalls.ValidCall(call)
}

func publishRemoteAgentCalls(parent context.Context, done <-chan struct{}, trigger <-chan struct{}, origin string, options relayclient.Options, access func() string, snapshot func() []agentcalls.Module) {
	publishRemoteAgentCallsEvery(parent, done, trigger, origin, options, access, snapshot, remoteAgentCallCheckInterval, remoteAgentCallKeepaliveInterval)
}

// Full snapshots are sent only when content changes; otherwise a tiny
// keepalive refreshes the Relay copy. Failures retry with a full publication.
func publishRemoteAgentCallsEvery(parent context.Context, done <-chan struct{}, trigger <-chan struct{}, origin string, options relayclient.Options, access func() string, snapshot func() []agentcalls.Module, check, keepalive time.Duration) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	go func() {
		select {
		case <-done:
			cancel()
		case <-ctx.Done():
		}
	}()
	client, err := relayclient.New(origin, options)
	if err != nil {
		return
	}
	defer client.Close()
	ticker := time.NewTicker(check)
	defer ticker.Stop()
	published := ""
	var sentAt, retryAt time.Time
	backoff := check
	for {
		if ctx.Err() != nil {
			return
		}
		if now := time.Now(); !now.Before(retryAt) {
			modules := snapshot()
			revision := agentcalls.Revision(modules)
			if revision != published || now.Sub(sentAt) >= keepalive {
				request, stop := context.WithTimeout(ctx, 10*time.Second)
				full := revision != published
				failed := false
				if !full {
					held, err := client.KeepAliveAgentCalls(request, access(), revision)
					if err == nil && held {
						sentAt = time.Now()
					} else {
						full = true
					}
				}
				if full {
					if err := client.PublishAgentCalls(request, access(), revision, modules); err == nil {
						published, sentAt = revision, time.Now()
					} else {
						log.Printf("publish remote agent calls failed (modules=%d): %v", len(modules), err)
						published, failed = "", true
					}
				}
				stop()
				// Avoid resending large snapshots every tick to an old or failing Relay.
				if failed {
					retryAt = time.Now().Add(backoff)
					backoff = min(backoff*2, 5*time.Minute)
				} else {
					retryAt, backoff = time.Time{}, check
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-trigger:
		case <-ticker.C:
		}
	}
}

var remoteAgentCallPushSlots = make(chan struct{}, 32)

func (h *usbDeviceHub) dispatchRemoteAgentCallNotification(a *app, call callRecord) {
	h.mu.RLock()
	manager := h.remoteHub
	h.mu.RUnlock()
	if manager == nil {
		return
	}
	if manager.agentCallsTrigger != nil {
		select {
		case manager.agentCallsTrigger <- struct{}{}:
		default:
		}
	}
	if manager.agentCallNotify == nil || a.deviceID == "" || call.ID == "" {
		return
	}
	select {
	case remoteAgentCallPushSlots <- struct{}{}:
	default:
		log.Printf("agent call app notification skipped (module %s, reason push_capacity)", a.deviceID)
		return
	}
	summary, count := a.voiceAgentCallSummary(call.ID)
	moduleName := ""
	if choices := h.remoteModuleNames([]string{a.deviceID}); len(choices) > 0 {
		moduleName = agentcalls.Clean(choices[0].Alias, 128)
	}
	at := call.StartedAt
	if call.EndedAt != nil && !call.EndedAt.IsZero() {
		at = *call.EndedAt
	}
	if at.IsZero() {
		at = time.Now()
	}
	digest := sha256.Sum256([]byte(a.deviceID + "\x00" + call.ID))
	notice := voippush.AgentCallNotification{
		ID:           hex.EncodeToString(digest[:]),
		ModuleID:     a.deviceID,
		CallID:       call.ID,
		Number:       agentcalls.Clean(call.Number, 64),
		ModuleName:   moduleName,
		Summary:      agentcalls.Clean(summary, 512),
		MessageCount: count,
		Timestamp:    at.UTC(),
	}
	go func() {
		defer func() { <-remoteAgentCallPushSlots }()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := manager.agentCallNotify(ctx, notice); err != nil {
			log.Printf("agent call app notification failed (module %s, call %s): %v", a.deviceID, call.ID, err)
		}
	}()
}

func (a *app) voiceAgentCallSummary(callID string) (string, int) {
	controller := a.ensureVoiceAgent()
	if controller.runtime == nil {
		return "", 0
	}
	controller.runtime.mu.Lock()
	defer controller.runtime.mu.Unlock()
	for index := len(controller.runtime.callRecords) - 1; index >= 0; index-- {
		record := controller.runtime.callRecords[index]
		if record.CallID != callID {
			continue
		}
		count := len(record.Messages)
		for m := count - 1; m >= 0; m-- {
			if text := strings.TrimSpace(record.Messages[m].Text); text != "" {
				return text, count
			}
		}
		return "", count
	}
	return "", 0
}
