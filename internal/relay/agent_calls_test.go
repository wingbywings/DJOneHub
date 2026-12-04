//go:build cgo

package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iniwex5/vohive/internal/agentcalls"
	"github.com/iniwex5/vohive/internal/callsignal"
	"github.com/iniwex5/vohive/internal/relayclient"
	"github.com/iniwex5/vohive/internal/voippush"
)

type agentCallRead struct {
	Hub       string              `json:"hub_id"`
	Available bool                `json:"available"`
	Revision  string              `json:"revision"`
	Unchanged bool                `json:"unchanged"`
	Modules   []agentcalls.Module `json:"modules"`
}

func readAgentCalls(t *testing.T, f *signalFixture, token, body string, status int) agentCallRead {
	t.Helper()
	req, _ := http.NewRequest("POST", f.http.URL+"/v1/agent-calls", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := f.http.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != status {
		t.Fatalf("read status %d want %d", res.StatusCode, status)
	}
	var value agentCallRead
	if status == 200 {
		if err := json.NewDecoder(res.Body).Decode(&value); err != nil {
			t.Fatal(err)
		}
	}
	return value
}

func sampleAgentModules() []agentcalls.Module {
	started := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	ended := started.Add(42 * time.Second)
	return []agentcalls.Module{
		{ID: "module", Known: true, Total: 1, Calls: []agentcalls.Call{{
			CallID: "1764835200000-1", Number: "13800000000", Direction: "incoming", Provider: "qwen",
			StartedAt: started, EndedAt: &ended, RecordingAvailable: true,
			Messages: []agentcalls.Message{{Role: "caller", Text: "你好", At: started}, {Role: "ai", Text: "您好，请问有什么事？", At: started.Add(time.Second)}},
		}}},
		{ID: "other", Known: true, Total: 1, Calls: []agentcalls.Call{{
			CallID: "secret-other", Direction: "incoming", StartedAt: started, Messages: []agentcalls.Message{},
		}}},
	}
}

func TestAgentCallsPublishScopedConditionalAndKeepalive(t *testing.T) {
	f := signalSetup(t)
	client, err := relayclient.New(f.http.URL, relayclient.Options{TLSConfig: f.tls})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if value := readAgentCalls(t, f, f.phone.AccessToken, `{}`, 200); value.Available || len(value.Modules) != 1 || value.Modules[0].Known || len(value.Modules[0].Calls) != 0 {
		t.Fatalf("snapshot exists before publication: %+v", value)
	}
	modules := sampleAgentModules()
	revision := agentcalls.Revision(modules)
	if held, err := client.KeepAliveAgentCalls(context.Background(), f.hub.AccessToken, revision); err != nil || held {
		t.Fatalf("keepalive before publication must ask for a full snapshot: %v %v", held, err)
	}
	if err := client.PublishAgentCalls(context.Background(), f.hub.AccessToken, revision, modules); err != nil {
		t.Fatal(err)
	}
	value := readAgentCalls(t, f, f.phone.AccessToken, `{}`, 200)
	if !value.Available || value.Revision != revision || len(value.Modules) != 1 || value.Modules[0].ID != "module" ||
		len(value.Modules[0].Calls) != 1 || len(value.Modules[0].Calls[0].Messages) != 2 || !value.Modules[0].Calls[0].RecordingAvailable {
		t.Fatalf("phone must only see its authorized line: %+v", value)
	}
	conditional := readAgentCalls(t, f, f.phone.AccessToken, `{"revision":"`+revision+`"}`, 200)
	if !conditional.Unchanged || len(conditional.Modules) != 0 {
		t.Fatalf("unchanged read should not resend records: %+v", conditional)
	}
	if held, err := client.KeepAliveAgentCalls(context.Background(), f.hub.AccessToken, revision); err != nil || !held {
		t.Fatalf("keepalive for current revision: %v %v", held, err)
	}
	if err := client.PublishAgentCalls(context.Background(), f.phone.AccessToken, revision, modules); err == nil {
		t.Fatal("phone may not publish AI call records")
	}
	bad := sampleAgentModules()
	bad[0].Calls[0].Messages[0].Role = "system"
	for _, invalid := range [][]agentcalls.Module{
		modules[:1],
		{modules[0], modules[0]},
		{modules[0], {ID: "foreign", Known: true, Calls: []agentcalls.Call{}}},
		bad,
		{modules[0], {ID: "other", Known: false, Total: 1, Calls: []agentcalls.Call{}}},
	} {
		if err := client.PublishAgentCalls(context.Background(), f.hub.AccessToken, agentcalls.Revision(invalid), invalid); err == nil {
			t.Fatalf("invalid publication accepted: %+v", invalid)
		}
	}
	if readAgentCalls(t, f, f.phone.AccessToken, `{}`, 200).Revision != revision {
		t.Fatal("invalid publication replaced snapshot")
	}
	other := f.enroll(t, "another-tenant")
	if err := client.PublishAgentCalls(context.Background(), other.AccessToken, strings.Repeat("a", 64), []agentcalls.Module{
		{ID: "module", Known: true, Calls: []agentcalls.Call{}}, {ID: "other", Known: true, Calls: []agentcalls.Call{}},
	}); err != nil {
		t.Fatal(err)
	}
	if readAgentCalls(t, f, f.phone.AccessToken, `{}`, 200).Revision != revision {
		t.Fatal("cross-hub AI call record leak")
	}
	readAgentCalls(t, f, f.hub.AccessToken, `{}`, 401)
	readAgentCalls(t, f, "", `{}`, 401)
	if err := f.store.RevokeInstallation(context.Background(), f.hub.AccessToken, f.phone.Principal.ID); err != nil {
		t.Fatal(err)
	}
	readAgentCalls(t, f, f.phone.AccessToken, `{}`, 401)
}

func TestAgentCallsExpireAndBounded(t *testing.T) {
	f := signalSetup(t)
	catalog := &agentCallCatalog{hubs: map[string]agentCallSnapshot{
		f.hub.Principal.ID: {revision: strings.Repeat("b", 64), modules: map[string]agentcalls.Module{"module": sampleAgentModules()[0]}, at: time.Now().Add(-4 * time.Minute)},
	}}
	mux := http.NewServeMux()
	catalog.routes(mux, f.store)
	req := httptest.NewRequest("POST", "/v1/agent-calls", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+f.phone.AccessToken)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"available":false`) || strings.Contains(w.Body.String(), "13800000000") {
		t.Fatalf("expired snapshot leaked: %s", w.Body.String())
	}
	for i := 0; i < agentCallHubLimit; i++ {
		catalog.hubs[strings.Repeat("x", i+1)] = agentCallSnapshot{at: time.Now()}
	}
	data, _ := json.Marshal(map[string]any{"revision": strings.Repeat("c", 64), "modules": sampleAgentModules()})
	req = httptest.NewRequest("PUT", "/v1/agent-calls", strings.NewReader(string(data)))
	req.Header.Set("Authorization", "Bearer "+f.hub.AccessToken)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 429 {
		t.Fatalf("catalogue should be bounded, got %d", w.Code)
	}
}

type fakeAgentCallPush struct {
	env     string
	sent    []voippush.AgentCallNotification
	tokens  []string
	invalid bool
}

func (f *fakeAgentCallPush) Environment() string { return f.env }
func (f *fakeAgentCallPush) Send(_ context.Context, _ string, _ callsignal.Message) (voippush.Result, error) {
	return voippush.Result{}, nil
}
func (f *fakeAgentCallPush) SendSMS(_ context.Context, _ string, _ voippush.SMS) (voippush.Result, error) {
	return voippush.Result{}, nil
}
func (f *fakeAgentCallPush) SendAgentCall(_ context.Context, token string, notice voippush.AgentCallNotification) (voippush.Result, error) {
	f.tokens = append(f.tokens, token)
	f.sent = append(f.sent, notice)
	if f.invalid {
		return voippush.Result{InvalidToken: true, InvalidatedAt: time.Now()}, voippush.ErrDelivery
	}
	return voippush.Result{}, nil
}

func TestAgentCallNotificationFansOutToAuthorizedInstallations(t *testing.T) {
	push := &fakeAgentCallPush{env: "production"}
	f := signalSetup(t, WithPush(push))
	otherPhone := f.pair(t, f.hub, "other")
	token1 := strings.Repeat("1", 64)
	token2 := strings.Repeat("2", 64)
	if err := f.store.SetAlertPushEndpoint(context.Background(), f.phone.AccessToken, "production", token1); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetAlertPushEndpoint(context.Background(), otherPhone.AccessToken, "production", token2); err != nil {
		t.Fatal(err)
	}
	client, err := relayclient.New(f.http.URL, relayclient.Options{TLSConfig: f.tls})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	notice := voippush.AgentCallNotification{
		ID:           strings.Repeat("a", 64),
		ModuleID:     "module",
		CallID:       "1764835200000-1",
		Number:       "13800000000",
		ModuleName:   "主卡",
		Summary:      "快递已放丰巢",
		MessageCount: 2,
		Timestamp:    time.Now().UTC(),
	}
	if err := client.SendAgentCallNotification(context.Background(), f.hub.AccessToken, notice); err != nil {
		t.Fatal(err)
	}
	if len(push.sent) != 1 || push.tokens[0] != token1 || push.sent[0].InstallationID != f.phone.Principal.ID || push.sent[0].HubID != f.hub.Principal.ID {
		t.Fatalf("only module-authorized phone should receive push: tokens=%v sent=%+v", push.tokens, push.sent)
	}
	if err := client.SendAgentCallNotification(context.Background(), f.phone.AccessToken, notice); err == nil {
		t.Fatal("phone may not send agent call notifications")
	}
}
