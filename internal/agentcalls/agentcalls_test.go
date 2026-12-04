package agentcalls

import (
	"strings"
	"testing"
	"time"
)

func TestCleanBoundsOnRuneBoundaryAndStripsControls(t *testing.T) {
	if got := Clean("  你好\u200b\x07世界 ", 64); got != "你好世界" {
		t.Fatalf("clean=%q", got)
	}
	if got := Clean("你好世界", 7); got != "你好" {
		t.Fatalf("rune boundary=%q", got)
	}
}

func TestValidCallRejectsUnsafeValues(t *testing.T) {
	started := time.Now().UTC()
	good := Call{CallID: "1-1", Direction: "incoming", StartedAt: started, Messages: []Message{{Role: "ai", Text: "hi", At: started}}}
	if !ValidCall(good) {
		t.Fatal("good call rejected")
	}
	for _, mutate := range []func(*Call){
		func(c *Call) { c.CallID = "../x" },
		func(c *Call) { c.Direction = "sideways" },
		func(c *Call) { c.StartedAt = time.Time{} },
		func(c *Call) { c.Messages = []Message{{Role: "system", Text: "x"}} },
		func(c *Call) { c.Messages = []Message{{Role: "ai", Text: ""}} },
		func(c *Call) { c.Messages = []Message{{Role: "ai", Text: strings.Repeat("a", MaxMessageBytes+1)}} },
		func(c *Call) { c.Number = "\x1b[31m" },
	} {
		call := good
		mutate(&call)
		if ValidCall(call) {
			t.Fatalf("invalid call accepted: %+v", call)
		}
	}
}

func TestFitTrimsCallsToBudget(t *testing.T) {
	started := time.Now().UTC()
	calls := make([]Call, MaxCallsPerModule)
	for i := range calls {
		calls[i] = Call{CallID: "c" + strings.Repeat("1", i+1), Direction: "incoming", StartedAt: started,
			Messages: []Message{{Role: "caller", Text: strings.Repeat("长", 600), At: started}}}
	}
	modules := []Module{{ID: "a", Known: true, Total: len(calls), Calls: calls}, {ID: "b", Known: true, Total: len(calls), Calls: calls}}
	fitted := Fit(modules, 64<<10)
	if len(fitted[0].Calls) == 0 || len(fitted[0].Calls) >= len(calls) || len(fitted[1].Calls) == 0 {
		t.Fatalf("fit should keep newest calls on every line: %d %d", len(fitted[0].Calls), len(fitted[1].Calls))
	}
	if fitted[0].Calls[0].CallID != calls[0].CallID || fitted[0].Total != len(calls) {
		t.Fatal("fit must keep newest-first order and original total")
	}
	if len(modules[0].Calls) != len(calls) {
		t.Fatal("fit mutated input")
	}
	if Revision(fitted) == Revision(modules) || !ValidRevision(Revision(fitted)) {
		t.Fatal("revision should follow content")
	}
}
