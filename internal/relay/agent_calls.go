package relay

import (
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/iniwex5/vohive/internal/agentcalls"
	"github.com/iniwex5/vohive/internal/relay/identity"
	"github.com/iniwex5/vohive/internal/voippush"
)

// AI call records are display-only transcripts kept in memory for a short
// time. The Relay never persists them and never receives audio recordings.
const (
	agentCallSnapshotTTL = 3 * time.Minute
	agentCallHubLimit    = 256
)

type agentCallSnapshot struct {
	revision string
	modules  map[string]agentcalls.Module
	at       time.Time
}

type agentCallCatalog struct {
	mu   sync.Mutex
	hubs map[string]agentCallSnapshot
}

func (c *agentCallCatalog) expireLocked(now time.Time) {
	for id, value := range c.hubs {
		if now.Sub(value.at) > agentCallSnapshotTTL {
			delete(c.hubs, id)
		}
	}
}

func (c *agentCallCatalog) routes(mux *http.ServeMux, store *identity.Store) {
	mux.HandleFunc("PUT /v1/agent-calls", func(w http.ResponseWriter, r *http.Request) {
		p, err := store.Authenticate(r.Context(), identity.Bearer(r.Header.Get("Authorization")))
		if err == nil && p.Kind != "hub" {
			err = identity.ErrUnauthorized
		}
		if err != nil {
			result(w, 200, nil, err)
			return
		}
		var body struct {
			Revision  string              `json:"revision"`
			Keepalive bool                `json:"keepalive,omitempty"`
			Modules   []agentcalls.Module `json:"modules,omitempty"`
		}
		if !decodeLimit(w, r, &body, agentcalls.MaxBodyBytes) {
			return
		}
		if !agentcalls.ValidRevision(body.Revision) {
			result(w, 200, nil, identity.ErrInvalid)
			return
		}
		now := time.Now()
		if body.Keepalive {
			if len(body.Modules) != 0 {
				result(w, 200, nil, identity.ErrInvalid)
				return
			}
			c.mu.Lock()
			c.expireLocked(now)
			value, ok := c.hubs[p.ID]
			matched := ok && value.revision == body.Revision
			if matched {
				value.at = now
				c.hubs[p.ID] = value
			}
			c.mu.Unlock()
			// updated=false asks the Hub to send a full publication.
			result(w, 200, map[string]bool{"updated": matched}, nil)
			return
		}
		if len(body.Modules) != len(p.Modules) || len(body.Modules) > agentcalls.MaxModules {
			result(w, 200, nil, identity.ErrInvalid)
			return
		}
		modules := make(map[string]agentcalls.Module, len(body.Modules))
		for _, m := range body.Modules {
			if !slices.Contains(p.Modules, m.ID) || !agentcalls.ValidModule(m) {
				result(w, 200, nil, identity.ErrInvalid)
				return
			}
			if _, exists := modules[m.ID]; exists {
				result(w, 200, nil, identity.ErrInvalid)
				return
			}
			modules[m.ID] = m
		}
		c.mu.Lock()
		c.expireLocked(now)
		if _, exists := c.hubs[p.ID]; !exists && len(c.hubs) >= agentCallHubLimit {
			c.mu.Unlock()
			result(w, 200, nil, identity.ErrCapacity)
			return
		}
		c.hubs[p.ID] = agentCallSnapshot{revision: body.Revision, modules: modules, at: now}
		c.mu.Unlock()
		result(w, 200, map[string]bool{"updated": true}, nil)
	})
	mux.HandleFunc("POST /v1/agent-calls", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Revision string `json:"revision,omitempty"`
		}
		if !decode(w, r, &body) {
			return
		}
		p, err := store.Authenticate(r.Context(), identity.Bearer(r.Header.Get("Authorization")))
		if err == nil && p.Kind != "installation" {
			err = identity.ErrUnauthorized
		}
		if err != nil {
			result(w, 200, nil, err)
			return
		}
		c.mu.Lock()
		value, ok := c.hubs[p.HubID]
		available := ok && time.Since(value.at) <= agentCallSnapshotTTL
		response := map[string]any{"hub_id": p.HubID, "available": available, "modules": []agentcalls.Module{}}
		if available {
			response["revision"] = value.revision
			response["published_at"] = value.at.UTC()
		}
		if available && body.Revision != "" && body.Revision == value.revision {
			c.mu.Unlock()
			response["unchanged"] = true
			result(w, 200, response, nil)
			return
		}
		modules := make([]agentcalls.Module, 0, len(p.Modules))
		for _, id := range p.Modules {
			entry := agentcalls.Module{ID: id, Calls: []agentcalls.Call{}}
			if available {
				if published, found := value.modules[id]; found {
					entry = published
					entry.ID = id
				}
			}
			modules = append(modules, entry)
		}
		c.mu.Unlock()
		response["modules"] = modules
		result(w, 200, response, nil)
	})
}

func agentCallNotificationRoutes(mux *http.ServeMux, store *identity.Store, sender voippush.AgentCallSender) {
	slots := make(chan struct{}, 32)
	mux.HandleFunc("POST /v1/agent-call-notifications", func(w http.ResponseWriter, r *http.Request) {
		var notice voippush.AgentCallNotification
		if !decode(w, r, &notice) {
			return
		}
		if !notice.Valid() {
			result(w, 0, nil, identity.ErrInvalid)
			return
		}
		token := identity.Bearer(r.Header.Get("Authorization"))
		p, err := store.Authenticate(r.Context(), token)
		if err != nil || p.Kind != "hub" {
			result(w, 0, nil, identity.ErrUnauthorized)
			return
		}
		if sender == nil {
			respond(w, http.StatusServiceUnavailable, map[string]string{"error": "agent_call_push_unavailable"})
			return
		}
		var endpoints []identity.PushEndpoint
		if notice.InstallationID != "" {
			endpoint, err := store.AlertPushEndpoint(r.Context(), token, notice.InstallationID, notice.ModuleID)
			if err != nil {
				result(w, 0, nil, err)
				return
			}
			endpoints = []identity.PushEndpoint{endpoint}
		} else {
			endpoints, err = store.AlertPushEndpointsForModule(r.Context(), token, notice.ModuleID)
			if err != nil {
				result(w, 0, nil, err)
				return
			}
		}
		if len(endpoints) == 0 {
			respond(w, http.StatusOK, map[string]any{"accepted": true, "delivered": 0})
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			result(w, 0, nil, identity.ErrCapacity)
			return
		}
		delivered := 0
		attempted := 0
		for _, endpoint := range endpoints {
			if endpoint.Environment != sender.Environment() {
				continue
			}
			attempted++
			perTarget := notice
			perTarget.HubID = p.ID
			perTarget.InstallationID = endpoint.IdentityID
			delivery, err := sender.SendAgentCall(r.Context(), endpoint.Token, perTarget)
			if delivery.InvalidToken {
				_ = store.InvalidatePushEndpoint(r.Context(), endpoint, delivery.InvalidatedAt)
			}
			if err == nil {
				delivered++
			}
		}
		if attempted > 0 && delivered == 0 {
			respond(w, http.StatusBadGateway, map[string]string{"error": "agent_call_push_failed"})
			return
		}
		respond(w, http.StatusOK, map[string]any{"accepted": true, "delivered": delivered})
	})
}
