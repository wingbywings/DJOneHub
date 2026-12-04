// Package agentcalls defines the Hub→Relay→App snapshot of AI Voice Agent call
// records (transcripts and metadata). Audio recordings never leave the Mac.
package agentcalls

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxCallsPerModule bounds every module list published to the Relay.
	MaxCallsPerModule = 50
	// MaxMessagesPerCall bounds a single transcript; extra turns set Truncated.
	MaxMessagesPerCall = 300
	// MaxMessageBytes bounds a single transcript turn (UTF-8 bytes).
	MaxMessageBytes = 2000
	// MaxModules mirrors the installation scope limit.
	MaxModules = 32
	// MaxBodyBytes is the Relay request limit for a full publication.
	MaxBodyBytes = 1 << 20
	// PublishBudget keeps Hub publications safely below MaxBodyBytes.
	PublishBudget = 900 << 10
)

// Message is one final transcript turn. Role is "caller" or "ai".
type Message struct {
	Role string    `json:"role"`
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// Call is the display-only projection of one AI handled call.
type Call struct {
	CallID             string     `json:"call_id"`
	Number             string     `json:"number,omitempty"`
	Direction          string     `json:"direction"`
	Provider           string     `json:"provider,omitempty"`
	StartedAt          time.Time  `json:"started_at"`
	EndedAt            *time.Time `json:"ended_at,omitempty"`
	Messages           []Message  `json:"messages"`
	RecordingAvailable bool       `json:"recording_available"`
	Truncated          bool       `json:"truncated,omitempty"`
}

// Module carries one line's newest-first records. Known=false means the Hub
// could not read the line (offline/unplugged); Apps keep their local cache.
type Module struct {
	ID    string `json:"id"`
	Known bool   `json:"known"`
	Total int    `json:"total"`
	Calls []Call `json:"calls"`
}

// ID reports whether value is a Relay-safe identifier.
func ID(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, ch := range value {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_') {
			return false
		}
	}
	return true
}

func displayText(value string, limit int) bool {
	if len(value) > limit || !utf8.ValidString(value) {
		return false
	}
	for _, ch := range value {
		if ch != '\n' && ch != '\t' && (unicode.IsControl(ch) || unicode.Is(unicode.Cf, ch)) {
			return false
		}
	}
	return true
}

// Clean strips control/format characters and bounds value to limit bytes on a
// rune boundary. It is used by the Hub before publication.
func Clean(value string, limit int) string {
	value = strings.Map(func(r rune) rune {
		if r == utf8.RuneError {
			return -1
		}
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(value, ""))
	value = strings.TrimSpace(value)
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}

// ValidCall verifies a call before the Relay stores it.
func ValidCall(c Call) bool {
	if !ID(c.CallID) || c.StartedAt.IsZero() || len(c.Messages) > MaxMessagesPerCall {
		return false
	}
	if c.Direction != "incoming" && c.Direction != "outgoing" {
		return false
	}
	if !displayText(c.Number, 64) || !displayText(c.Provider, 64) {
		return false
	}
	if c.EndedAt != nil && c.EndedAt.Before(c.StartedAt.Add(-time.Minute)) {
		return false
	}
	for _, m := range c.Messages {
		if (m.Role != "caller" && m.Role != "ai") || m.Text == "" || !displayText(m.Text, MaxMessageBytes) {
			return false
		}
	}
	return true
}

// ValidModule verifies a module entry; unknown modules carry no calls.
func ValidModule(m Module) bool {
	if !ID(m.ID) || m.Total < 0 || len(m.Calls) > MaxCallsPerModule {
		return false
	}
	if !m.Known {
		return m.Total == 0 && len(m.Calls) == 0
	}
	if m.Total < len(m.Calls) {
		return false
	}
	seen := make(map[string]struct{}, len(m.Calls))
	for _, c := range m.Calls {
		if !ValidCall(c) {
			return false
		}
		if _, dup := seen[c.CallID]; dup {
			return false
		}
		seen[c.CallID] = struct{}{}
	}
	return true
}

// Revision is a content fingerprint used for keepalive and conditional reads.
func Revision(modules []Module) string {
	data, _ := json.Marshal(modules)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ValidRevision reports whether value is a lowercase hex SHA-256 digest.
func ValidRevision(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, ch := range value {
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			return false
		}
	}
	return true
}

// Fit trims newest-first module lists until the encoded publication fits
// budget bytes. Fewer calls per line are preferred over silently dropping a
// line; truncated transcripts are the final fallback.
func Fit(modules []Module, budget int) []Module {
	size := func(value []Module) int {
		data, _ := json.Marshal(map[string]any{"revision": strings.Repeat("0", 64), "modules": value})
		return len(data)
	}
	if size(modules) <= budget {
		return modules
	}
	limit := 0
	for _, m := range modules {
		limit = max(limit, len(m.Calls))
	}
	trimmed := modules
	for limit > 1 {
		limit = max(1, limit*2/3)
		trimmed = make([]Module, len(modules))
		for i, m := range modules {
			trimmed[i] = m
			if len(m.Calls) > limit {
				trimmed[i].Calls = m.Calls[:limit]
			}
		}
		if size(trimmed) <= budget {
			return trimmed
		}
	}
	for keep := 50; keep >= 0; keep -= 10 {
		next := make([]Module, len(trimmed))
		for i, m := range trimmed {
			next[i] = m
			next[i].Calls = make([]Call, len(m.Calls))
			for j, c := range m.Calls {
				next[i].Calls[j] = c
				if len(c.Messages) > keep {
					next[i].Calls[j].Messages = c.Messages[:keep]
					next[i].Calls[j].Truncated = true
				}
			}
		}
		if size(next) <= budget || keep == 0 {
			return next
		}
	}
	return trimmed
}
