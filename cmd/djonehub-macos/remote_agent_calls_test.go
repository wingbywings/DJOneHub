package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iniwex5/vohive/internal/agentcalls"
	"github.com/iniwex5/vohive/internal/relayclient"
	"github.com/iniwex5/vohive/internal/voiceagent"
	"github.com/iniwex5/vohive/internal/voippush"
)

func TestRemoteAgentCallsProjectsRecordsNewestFirstWithoutPath(t *testing.T) {
	recDir := t.TempDir()
	recPath := filepath.Join(recDir, "call-2.wav")
	if err := os.WriteFile(recPath, []byte("RIFF"), 0o600); err != nil {
		t.Fatal(err)
	}

	h := newUSBDeviceHub()
	online := &app{
		deviceID:               "line-1",
		demo:                   true,
		recordingRoot:          recDir,
		voiceAgentSettingsPath: filepath.Join(t.TempDir(), "voice-agent.json"),
	}
	controller := online.ensureVoiceAgent()
	started1 := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	started2 := started1.Add(10 * time.Minute)
	ended2 := started2.Add(35 * time.Second)

	controller.startCallRecord(callRecord{ID: "call-1", Number: "13800000001", Direction: "incoming", StartedAt: started1}, "qwen")
	controller.recordCallEvent("call-1", voiceagent.Event{Type: voiceagent.EventInputTranscriptFinal, Text: "快递到了", At: started1.Add(time.Second)})
	controller.startCallRecord(callRecord{ID: "call-2", Number: "13800000002", Direction: "incoming", StartedAt: started2}, "minimax")
	controller.recordCallEvent("call-2", voiceagent.Event{Type: voiceagent.EventOutputTranscriptFinal, Text: "您好，请问有什么事？", At: started2.Add(2 * time.Second)})
	controller.recordCallEvent("call-2", voiceagent.Event{Type: "recording.stopped", Text: recPath})
	controller.finishCallRecord("call-2", ended2)

	h.devices["line-1"] = &managedUSBDevice{ID: "line-1", State: "ready", Runtime: online}
	h.devices["line-2"] = &managedUSBDevice{ID: "line-2", State: "offline"}

	modules := h.remoteAgentCalls([]string{"line-1", "line-2"})
	if len(modules) != 2 {
		t.Fatalf("modules=%d", len(modules))
	}
	if !modules[0].Known || modules[0].Total != 2 || len(modules[0].Calls) != 2 {
		t.Fatalf("line-1=%+v", modules[0])
	}
	if modules[0].Calls[0].CallID != "call-2" || !modules[0].Calls[0].RecordingAvailable || modules[0].Calls[0].EndedAt == nil {
		t.Fatalf("newest call=%+v", modules[0].Calls[0])
	}
	if modules[0].Calls[1].CallID != "call-1" || modules[0].Calls[1].RecordingAvailable || modules[0].Calls[1].EndedAt != nil {
		t.Fatalf("older call=%+v", modules[0].Calls[1])
	}
	if modules[1].Known || modules[1].Total != 0 || len(modules[1].Calls) != 0 {
		t.Fatalf("offline line must stay unknown: %+v", modules[1])
	}
}

func TestPublishRemoteAgentCallsSendsFullThenKeepalive(t *testing.T) {
	var mu sync.Mutex
	var fullCount, keepaliveCount int
	var lastRevision string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/v1/agent-calls" {
			http.Error(w, "bad route", http.StatusNotFound)
			return
		}
		data, _ := io.ReadAll(r.Body)
		var body struct {
			Revision  string              `json:"revision"`
			Keepalive bool                `json:"keepalive"`
			Modules   []agentcalls.Module `json:"modules"`
		}
		if err := json.Unmarshal(data, &body); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		mu.Lock()
		if body.Keepalive {
			keepaliveCount++
			matched := body.Revision == lastRevision
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]bool{"updated": matched})
			return
		}
		fullCount++
		lastRevision = body.Revision
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]bool{"updated": true})
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	snapshot := func() []agentcalls.Module {
		return []agentcalls.Module{{ID: "m1", Known: true, Total: 0, Calls: []agentcalls.Call{}}}
	}
	stopped := make(chan struct{})
	go func() {
		publishRemoteAgentCallsEvery(ctx, done, nil, server.URL, relayclient.Options{AllowInsecureLoopback: true},
			func() string { return "tok" }, snapshot, 15*time.Millisecond, 35*time.Millisecond)
		close(stopped)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		f, k := fullCount, keepaliveCount
		mu.Unlock()
		if f >= 1 && k >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(done)
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("publisher did not stop when socket closed")
	}
	mu.Lock()
	defer mu.Unlock()
	if fullCount != 1 || keepaliveCount < 1 {
		t.Fatalf("expected 1 full and >=1 keepalive, got full=%d keepalive=%d", fullCount, keepaliveCount)
	}
}

func TestDispatchRemoteAgentCallNotificationTriggersSyncAndPush(t *testing.T) {
	h := newUSBDeviceHub()
	h.aliases["line-1"] = strings.Repeat("卡", 60)
	a := &app{
		deviceID:               "line-1",
		demo:                   true,
		voiceAgentSettingsPath: filepath.Join(t.TempDir(), "voice-agent.json"),
	}
	started := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	ended := started.Add(25 * time.Second)
	controller := a.ensureVoiceAgent()
	controller.startCallRecord(callRecord{ID: "call-99", Number: "13800009999", Direction: "incoming", StartedAt: started}, "qwen")
	controller.recordCallEvent("call-99", voiceagent.Event{Type: voiceagent.EventInputTranscriptFinal, Text: "顺丰快递已放丰巢", At: started.Add(time.Second)})
	controller.finishCallRecord("call-99", ended)

	trigger := make(chan struct{}, 1)
	received := make(chan voippush.AgentCallNotification, 1)
	h.remoteHub = &remoteHubService{
		agentCallsTrigger: trigger,
		agentCallNotify: func(_ context.Context, notice voippush.AgentCallNotification) error {
			received <- notice
			return nil
		},
	}

	h.dispatchRemoteAgentCallNotification(a, callRecord{ID: "call-99", Number: "13800009999", StartedAt: started, EndedAt: &ended})

	select {
	case <-trigger:
	default:
		t.Fatal("expected immediate agent calls publish trigger")
	}
	select {
	case notice := <-received:
		if !notice.Valid() || len(notice.ModuleName) > 128 || notice.ModuleName == "" ||
			notice.ModuleID != "line-1" || notice.CallID != "call-99" || notice.Number != "13800009999" ||
			notice.Summary != "顺丰快递已放丰巢" || notice.MessageCount != 1 {
			t.Fatalf("unexpected notice: %+v (len=%d valid=%v)", notice, len(notice.ModuleName), notice.Valid())
		}
	case <-time.After(time.Second):
		t.Fatal("agent call notification was not dispatched")
	}
}
