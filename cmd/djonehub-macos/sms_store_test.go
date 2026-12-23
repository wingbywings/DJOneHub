package main

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iniwex5/vohive/pkg/smscodec"
)

const testSMSDeliverPDU = "079144872000302320048102020000625061028204401AD9775D0E72D7DBE2B21C949E8360B75A4E7683D16AB71B"

func TestParseUSBATCMGLCapturesIndexAndStatus(t *testing.T) {
	resp := "\r\n+CMGL: 4,0,,38\r\n" + testSMSDeliverPDU + "\r\n+CMGL: 7,1,,38\r\n" + testSMSDeliverPDU + "\r\nOK\r\n"
	got := parseUSBATCMGL(resp)
	if len(got) != 2 {
		t.Fatalf("len=%d want 2", len(got))
	}
	if got[0].index != 4 || got[0].status != 0 || got[1].index != 7 || got[1].status != 1 {
		t.Fatalf("parsed = %+v", got)
	}
}

func TestAssembleUSBATSMSKeepsIncompleteAndDeletesCompleted(t *testing.T) {
	now := time.Date(2026, 12, 23, 19, 31, 0, 0, time.UTC)
	complete := assembleUSBATSMS([]smsStoredPDU{
		{Memory: "SM", Index: 1, Status: 1, Sender: "giffgaff", Content: "hello ", Timestamp: now.Add(-48 * time.Hour), Concat: concatPart(28, 2, 1)},
		{Memory: "ME", Index: 3, Status: 1, Sender: "giffgaff", Content: "world", Timestamp: now.Add(-48 * time.Hour), Concat: concatPart(28, 2, 2)},
		{Memory: "SM", Index: 0, Status: 1, Sender: "giffgaff", Content: "orphan", Timestamp: now.Add(-2 * time.Hour), Concat: concatPart(60, 2, 2)},
		{Memory: "SM", Index: 4, Status: 0, Sender: "10086", Content: "验证码 1234", Timestamp: now},
	}, now)
	if len(complete.Messages) != 2 {
		t.Fatalf("messages=%d want 2", len(complete.Messages))
	}
	if complete.Messages[0].Content != "验证码 1234" || complete.Messages[0].alreadyRead {
		t.Fatalf("unread single SMS = %+v", complete.Messages[0])
	}
	if complete.Messages[1].Content != "hello world" || !complete.Messages[1].alreadyRead {
		t.Fatalf("concat SMS = %+v", complete.Messages[1])
	}
	if got := refsKey(complete.DeleteRefs); got != "SM:1,SM:4,ME:3" {
		t.Fatalf("delete refs = %s", got)
	}

	stale := assembleUSBATSMS([]smsStoredPDU{
		{Memory: "SM", Index: 0, Status: 1, Sender: "giffgaff", Content: "orphan", Timestamp: now.Add(-48 * time.Hour), Concat: concatPart(60, 2, 2)},
	}, now)
	if len(stale.Messages) != 0 {
		t.Fatalf("stale incomplete produced messages: %+v", stale.Messages)
	}
	if got := refsKey(stale.DeleteRefs); got != "SM:0" {
		t.Fatalf("stale delete refs = %s", got)
	}
}

func TestAssembleUSBATSMSSeparatesReusedConcatReference(t *testing.T) {
	now := time.Date(2026, 12, 23, 19, 31, 0, 0, time.UTC)
	firstAt := now.Add(-48 * time.Hour)
	secondAt := now.Add(-2 * time.Hour)
	batch := assembleUSBATSMS([]smsStoredPDU{
		{Memory: "SM", Index: 1, Status: 1, Sender: "giffgaff", Content: "first-", Timestamp: firstAt, Concat: concatPart(28, 2, 1)},
		{Memory: "SM", Index: 2, Status: 1, Sender: "giffgaff", Content: "one", Timestamp: firstAt, Concat: concatPart(28, 2, 2)},
		{Memory: "SM", Index: 3, Status: 0, Sender: "giffgaff", Content: "second-", Timestamp: secondAt, Concat: concatPart(28, 2, 1)},
		{Memory: "SM", Index: 4, Status: 0, Sender: "giffgaff", Content: "two", Timestamp: secondAt, Concat: concatPart(28, 2, 2)},
		{Memory: "ME", Index: 1, Status: 1, Sender: "giffgaff", Content: "first-", Timestamp: firstAt, Concat: concatPart(28, 2, 1)},
		{Memory: "ME", Index: 2, Status: 1, Sender: "giffgaff", Content: "one", Timestamp: firstAt, Concat: concatPart(28, 2, 2)},
	}, now)
	if len(batch.Messages) != 2 {
		t.Fatalf("messages=%d want 2: %+v", len(batch.Messages), batch.Messages)
	}
	got := map[string]bool{}
	for _, message := range batch.Messages {
		got[message.Content] = true
	}
	if !got["first-one"] || !got["second-two"] {
		t.Fatalf("assembled contents = %v", got)
	}
	if refs := refsKey(batch.DeleteRefs); refs != "SM:1,SM:2,SM:3,SM:4,ME:1,ME:2" {
		t.Fatalf("delete refs = %s", refs)
	}
}

func TestMergeSMSSkipsPersistedNotificationsAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sms-notified.json")
	received := make(chan string, 4)
	first := barkSMSApp(received)
	first.smsNotifiedPath = path
	message := receivedSMS{Sender: "10086", Content: "验证码 4321", Timestamp: time.Date(2026, 12, 13, 1, 14, 13, 0, time.UTC)}
	if newCount, _ := first.mergeSMS([]receivedSMS{message}); newCount != 1 {
		t.Fatalf("first merge newCount = %d, want 1", newCount)
	}
	waitBarkPath(t, received, "/验证码 4321")

	restarted := barkSMSApp(received)
	restarted.smsNotifiedPath = path
	if newCount, total := restarted.mergeSMS([]receivedSMS{message}); newCount != 1 || total != 1 {
		t.Fatalf("restart merge newCount=%d total=%d, want inbox restore without a second notify", newCount, total)
	}
	assertNoBarkRequest(t, received)

	fresh := receivedSMS{Sender: "10010", Content: "新短信", Timestamp: time.Date(2026, 12, 23, 11, 25, 17, 0, time.UTC)}
	if newCount, _ := restarted.mergeSMS([]receivedSMS{fresh}); newCount != 1 {
		t.Fatalf("fresh merge newCount = %d, want 1", newCount)
	}
	waitBarkPath(t, received, "/新短信")
}

func TestMergeSMSSeedsAlreadyReadMessagesWithoutNotify(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sms-notified.json")
	received := make(chan string, 4)
	instance := barkSMSApp(received)
	instance.smsNotifiedPath = path
	leftover := receivedSMS{
		Sender: "giffgaff", Content: "历史短信", Timestamp: time.Date(2026, 12, 13, 1, 14, 13, 0, time.UTC),
		alreadyRead: true,
	}
	if newCount, _ := instance.mergeSMS([]receivedSMS{leftover}); newCount != 1 {
		t.Fatalf("seed merge newCount = %d, want 1", newCount)
	}
	assertNoBarkRequest(t, received)

	unread := receivedSMS{
		Sender: "10086", Content: "停机期间新短信", Timestamp: time.Date(2026, 12, 23, 11, 25, 17, 0, time.UTC),
	}
	if newCount, _ := instance.mergeSMS([]receivedSMS{unread}); newCount != 1 {
		t.Fatalf("unread merge newCount = %d, want 1", newCount)
	}
	waitBarkPath(t, received, "/停机期间新短信")
}

func TestMergeSMSSeedsEntireInitialBatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sms-notified.json")
	received := make(chan string, 4)
	instance := barkSMSApp(received)
	instance.smsNotifiedPath = path
	unread := receivedSMS{
		Sender: "10086", Content: "停机期间新短信", Timestamp: time.Date(2026, 12, 23, 11, 25, 17, 0, time.UTC),
	}
	firstRead := receivedSMS{
		Sender: "giffgaff", Content: "历史短信一", Timestamp: time.Date(2026, 12, 13, 1, 14, 13, 0, time.UTC),
		alreadyRead: true,
	}
	secondRead := receivedSMS{
		Sender: "giffgaff", Content: "历史短信二", Timestamp: time.Date(2026, 12, 14, 1, 14, 13, 0, time.UTC),
		alreadyRead: true,
	}
	if newCount, _ := instance.mergeSMS([]receivedSMS{unread, firstRead, secondRead}); newCount != 3 {
		t.Fatalf("mixed seed merge newCount = %d, want 3", newCount)
	}
	waitBarkPath(t, received, "/停机期间新短信")
	assertNoBarkRequest(t, received)
}

func TestPollSMSOnceDeletesSIMLeftoversAndDoesNotRenotify(t *testing.T) {
	modem := newFakeSMSModem()
	modem.put("SM", 1, 1, testSMSDeliverPDU)
	path := filepath.Join(t.TempDir(), "sms-notified.json")
	received := make(chan string, 4)
	instance := barkSMSApp(received)
	instance.smsNotifiedPath = path
	instance.smsAutoCleanupME = true
	instance.smsCommand = modem.command

	if err := instance.pollSMSOnce(); err != nil {
		t.Fatal(err)
	}
	if modem.count("SM") != 0 || modem.count("ME") != 0 {
		t.Fatalf("storage after poll SM=%d ME=%d, want empty", modem.count("SM"), modem.count("ME"))
	}
	if len(instance.sms) != 1 {
		t.Fatalf("cached SMS = %d, want 1", len(instance.sms))
	}
	assertNoBarkRequest(t, received)

	restarted := barkSMSApp(received)
	restarted.smsNotifiedPath = path
	restarted.smsAutoCleanupME = true
	restarted.smsCommand = modem.command
	modem.put("SM", 1, 1, testSMSDeliverPDU)
	if err := restarted.pollSMSOnce(); err != nil {
		t.Fatal(err)
	}
	if modem.count("SM") != 0 {
		t.Fatalf("restart left SIM SMS: %d", modem.count("SM"))
	}
	assertNoBarkRequest(t, received)
}

func TestPollSMSOnceNotifiesUnreadSMSArrivedWhileStopped(t *testing.T) {
	modem := newFakeSMSModem()
	modem.put("ME", 2, 0, testSMSDeliverPDU)
	received := make(chan string, 2)
	instance := barkSMSApp(received)
	instance.smsNotifiedPath = filepath.Join(t.TempDir(), "sms-notified.json")
	instance.smsAutoCleanupME = true
	instance.smsCommand = modem.command
	if err := instance.pollSMSOnce(); err != nil {
		t.Fatal(err)
	}
	if modem.count("ME") != 0 {
		t.Fatalf("unread ME SMS was not cleaned: %d", modem.count("ME"))
	}
	select {
	case <-received:
	case <-time.After(time.Second):
		t.Fatal("unread SMS that arrived while stopped was not notified")
	}
}

func concatPart(ref, total, seq int) smscodec.ConcatInfo {
	return smscodec.ConcatInfo{IsConcat: true, Ref: ref, RefBits: 8, Total: total, Seq: seq}
}

func refsKey(refs []smsStorageRef) string {
	refs = uniqueSMSStorageRefs(refs)
	parts := make([]string, 0, len(refs))
	for i := len(refs) - 1; i >= 0; i-- {
		parts = append(parts, fmt.Sprintf("%s:%d", refs[i].Memory, refs[i].Index))
	}
	return strings.Join(parts, ",")
}

func barkSMSApp(received chan string) *app {
	return &app{
		barkSettingsLoaded: true,
		barkSettings: normalizeBarkSettings(barkSettings{SMS: barkChannelSettings{
			Enabled: true, APIURL: "https://example.invalid/{message}",
			MessageTemplate: "{content}",
		}}),
		barkHTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			received <- r.URL.Path
			return barkSuccessResponse(r), nil
		})},
	}
}

func waitBarkPath(t *testing.T, received <-chan string, want string) {
	t.Helper()
	select {
	case path := <-received:
		if path != want {
			t.Fatalf("forwarded path = %q, want %q", path, want)
		}
	case <-time.After(time.Second):
		t.Fatal("SMS notification was not forwarded")
	}
}

type fakeSMSEntry struct {
	status int
	pdu    string
}

type fakeSMSModem struct {
	mu     sync.Mutex
	memory string
	stores map[string]map[int]fakeSMSEntry
}

func newFakeSMSModem() *fakeSMSModem {
	return &fakeSMSModem{
		memory: "ME",
		stores: map[string]map[int]fakeSMSEntry{
			"SM": {},
			"ME": {},
		},
	}
}

func (m *fakeSMSModem) put(memory string, index, status int, pdu string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stores[memory][index] = fakeSMSEntry{status: status, pdu: pdu}
}

func (m *fakeSMSModem) count(memory string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.stores[memory])
}

func (m *fakeSMSModem) command(command string, _ time.Duration) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case command == "AT+CMGF=0":
		return "OK", nil
	case strings.HasPrefix(command, "AT+CPMS="):
		switch {
		case strings.Contains(command, `"SM"`):
			m.memory = "SM"
		case strings.Contains(command, `"ME"`):
			m.memory = "ME"
		}
		used := len(m.stores[m.memory])
		return fmt.Sprintf("+CPMS: %d,10,%d,10,%d,10\r\nOK", used, used, used), nil
	case command == "AT+CMGL=4":
		var b strings.Builder
		for index, item := range m.stores[m.memory] {
			fmt.Fprintf(&b, "+CMGL: %d,%d,,38\r\n%s\r\n", index, item.status, item.pdu)
		}
		b.WriteString("OK")
		return b.String(), nil
	case strings.HasPrefix(command, "AT+CMGD="):
		var index int
		if _, err := fmt.Sscanf(command, "AT+CMGD=%d", &index); err != nil {
			return "", err
		}
		delete(m.stores[m.memory], index)
		return "OK", nil
	default:
		return "", fmt.Errorf("unexpected AT command %s", command)
	}
}
