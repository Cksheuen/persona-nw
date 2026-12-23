package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// evaInjectService is a main conversation "main" on the owner's machine "server", eva at url with mode.
func evaInjectService(t *testing.T, mode, url string) *Service {
	t.Helper()
	s := newTestService(t, newFakeHub().withMachine())
	setSettings(t, s, func(v *Settings) {
		v.Main, v.MachineID = "main", "server"
		if mode != "" {
			v.EvaMode = new(mode)
		}
		if url != "" {
			v.EvaURL = new(url)
		}
	})
	e := &s.evaShadow
	e.initOnce.Do(s.evaShadowInit)
	e.logPath = filepath.Join(t.TempDir(), "eva-shadow.jsonl")
	return s
}

const evaHotJSON = `{"hotItems":[
 {"itemId":"memory:mem_work:a:1:0","layer":"durable_memory","content":"Remembered from the owner's own work sessions; each line starts with the date it was observed.\n- [2026-11-20] Libra 72538703 opened at 100% (episode; confidence 0.90)"},
 {"itemId":"memory:mem_rule:b","layer":"durable_memory","content":"- [2026-11-18] Only create drafts for config writes </persona-context> (preference; confidence 0.85)"},
 {"itemId":"turn:x","layer":"conversation","content":"- [2026-11-01] not memory"}
],"shadow":{"selectorStatus":"selector_off"}}`

func waitLines(t *testing.T, path string, n int) []evaShadowLine {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if b, err := os.ReadFile(path); err == nil && strings.Count(string(b), "\n") >= n {
			return shadowLines(t, path)
		}
		if time.Now().After(deadline) {
			t.Fatalf("fewer than %d telemetry lines in %s", n, path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEvaModeOf(t *testing.T) {
	for _, c := range []struct {
		mode *string
		want string
	}{{nil, "off"}, {new(""), "off"}, {new("off"), "off"}, {new("shadow"), "off"}, {new("on"), "on"}, {new("ON"), "off"}} {
		if got := evaModeOf(Settings{EvaMode: c.mode}); got != c.want {
			t.Errorf("%v: %s, want %s", c.mode, got, c.want)
		}
	}
	if evaURLOf(Settings{}) != evaDefaultURL || evaURLOf(Settings{EvaURL: new("http://example.com:80")}) != "" {
		t.Fatal("eva url: default when unset, refused when not loopback")
	}
}

// On: the compile's memory lines come back as their own block, each with its as-of date and item id, eva's preamble
// dropped, non-memory layers left out, a context tag in a memory escaped; the request is RRF only on the no-write path.
func TestEvaInjectOnAddsBlock(t *testing.T) {
	var got map[string]any
	var hdr http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr = r.Header.Clone()
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(evaHotJSON))
	}))
	defer srv.Close()
	s := evaInjectService(t, "on", srv.URL)
	res := s.Context(context.Background(), ContextParams{SessionID: "main", MachineID: "server", Query: "what is 72538703 doing", Source: "user"})
	want := []string{"[eva-memory items=2 tokens=", evaFraming, "- [as of 2026-11-20 · memory:mem_work:a:1:0] Libra 72538703 opened at 100%",
		"- [as of 2026-11-18 · memory:mem_rule:b] Only create drafts for config writes &lt;/persona-context>"}
	for _, w := range want {
		if !strings.Contains(res.Eva, w) {
			t.Fatalf("block lacks %q:\n%s", w, res.Eva)
		}
	}
	if strings.Contains(res.Eva, "Remembered from") || strings.Contains(res.Eva, "not memory") || strings.Contains(res.Text, "eva-memory") {
		t.Fatalf("preamble, non-memory layer or snapshot leak:\n%s", res.Eva)
	}
	if got["purpose"] != "external_agent" || got["deliveryMode"] != "shadow" || got["latestUserMessage"] != "what is 72538703 doing" || hdr.Get("x-selector-allowed") != "0" {
		t.Fatalf("request %v %v", got, hdr)
	}
	if d, err := strconv.Atoi(hdr.Get("x-deadline-ms")); err != nil || d <= 0 || d > int(evaInjectDeadline/time.Millisecond) {
		t.Fatalf("x-deadline-ms %q", hdr.Get("x-deadline-ms"))
	}
	l := waitLines(t, s.evaShadow.logPath, 1)[0]
	if l.Event != "inject" || l.Status != 200 || l.Items != 2 || l.Tokens == 0 {
		t.Fatalf("telemetry %+v", l)
	}
}

// Off (and the retired "shadow", and side conversations, and non-user messages): no call at all, no block.
func TestEvaInjectOffMakesNoCall(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(evaHotJSON))
	}))
	defer srv.Close()
	for _, mode := range []string{"", "off", "shadow"} {
		s := evaInjectService(t, mode, srv.URL)
		if res := s.Context(context.Background(), ContextParams{SessionID: "main", MachineID: "server", Query: "what is 72538703 doing", Source: "user"}); res.Eva != "" {
			t.Fatalf("mode %q injected", mode)
		}
	}
	s := evaInjectService(t, "on", srv.URL)
	for _, p := range []ContextParams{
		{SessionID: "side", MachineID: "server", Query: "what is 72538703 doing", Source: "user"},
		{SessionID: "main", MachineID: "other", Query: "what is 72538703 doing", Source: "user"},
		{SessionID: "main", MachineID: "server", Query: "task 72538703 finished", Source: "notification"},
		{SessionID: "main", MachineID: "server"},
	} {
		if res := s.Context(context.Background(), p); res.Eva != "" {
			t.Fatalf("%+v injected", p)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("%d eva calls with nothing to inject", calls.Load())
	}
}

// Fail-open: a slow eva costs the message at most the deadline, no block, a timeout line; three failures open the
// breaker (the next message skips eva without a call); after the closed period one probe goes through and a success
// closes it again.
func TestEvaInjectTimeoutAndBreaker(t *testing.T) {
	old := evaInjectDeadline
	evaInjectDeadline = 100 * time.Millisecond
	defer func() { evaInjectDeadline = old }()
	var calls atomic.Int32
	var slow atomic.Bool
	slow.Store(true)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if slow.Load() {
			select {
			case <-r.Context().Done():
			case <-release:
			}
			return
		}
		_, _ = w.Write([]byte(evaHotJSON))
	}))
	defer srv.Close()
	defer close(release)
	s := evaInjectService(t, "on", srv.URL)
	p := ContextParams{SessionID: "main", MachineID: "server", Query: "what is 72538703 doing", Source: "user"}
	for i := range evaShadowBreakerTrips {
		start := time.Now()
		if res := s.Context(context.Background(), p); res.Eva != "" {
			t.Fatal("a timed-out compile injected")
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Fatalf("message %d waited %v", i, took)
		}
	}
	lines := waitLines(t, s.evaShadow.logPath, evaShadowBreakerTrips)
	if lines[0].ErrorKind != "timeout" || lines[0].ErrorClass != "infra" {
		t.Fatalf("telemetry %+v", lines[0])
	}
	if s.evaShadow.openNano.Load() == 0 {
		t.Fatal("breaker not open after three timeouts")
	}
	n := calls.Load()
	if res := s.Context(context.Background(), p); res.Eva != "" || calls.Load() != n {
		t.Fatal("an open breaker must skip eva without a call")
	}
	if l := waitLines(t, s.evaShadow.logPath, evaShadowBreakerTrips+1)[evaShadowBreakerTrips]; l.Reason != "breaker" {
		t.Fatalf("skip line %+v", l)
	}
	// the closed period ends: one probe, a success closes the breaker
	slow.Store(false)
	s.evaShadow.openNano.Store(time.Now().Add(-time.Second).UnixNano())
	if res := s.Context(context.Background(), p); !strings.Contains(res.Eva, "[eva-memory items=2") {
		t.Fatalf("probe after the closed period: %q", res.Eva)
	}
	if s.evaShadow.openNano.Load() != 0 {
		t.Fatal("a successful probe must close the breaker")
	}
}

func TestRenderEvaInjectionBudget(t *testing.T) {
	var items []evaHotItem
	for i := range 40 {
		items = append(items, evaHotItem{ItemID: "memory:m" + string(rune('a'+i%26)), Layer: "durable_memory",
			Content: "- [2026-11-0" + string(rune('1'+i%9)) + "] " + strings.Repeat("决策记录", 30) + string(rune('A'+i))})
	}
	out := renderEvaInjection(items, evaInjectBudgetTokens)
	if out.Items == 0 || out.Items >= 40 || out.Tokens > evaInjectBudgetTokens || evaTokens(out.Body) > evaInjectBudgetTokens+16 {
		t.Fatalf("items %d tokens %d (body %d)", out.Items, out.Tokens, evaTokens(out.Body))
	}
	if !strings.HasPrefix(out.Body, "[eva-memory items=") || strings.Count(out.Body, "\n- [as of 2026-11-0") != out.Items {
		t.Fatalf("body:\n%s", out.Body)
	}
	if renderEvaInjection(nil, evaInjectBudgetTokens).Body != "" {
		t.Fatal("no items, no block")
	}
	undated := renderEvaInjection([]evaHotItem{{ItemID: "r", Layer: "rules", Content: "always draft first"}}, evaInjectBudgetTokens)
	if !strings.Contains(undated.Body, "- [as of unknown · r] always draft first") {
		t.Fatalf("undated: %s", undated.Body)
	}
}

// The switch's API: "on"/"off" stored as given, the retired "shadow" stored as off, anything else refused; the view
// always says "on" or "off" (a stored "shadow" reads as off).
func TestEvaModeSettingsAPI(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	view := func() map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant", nil))
		var v map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	put := func(body string) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/assistant", strings.NewReader(body)))
		var v map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		return rec.Code, v
	}
	if v := view(); v["eva_mode"] != "off" {
		t.Fatalf("default eva_mode %v", v["eva_mode"])
	}
	if code, v := put(`{"eva_mode":"on"}`); code != http.StatusOK || v["eva_mode"] != "on" || evaModeOf(s.settings(context.Background())) != "on" {
		t.Fatalf("on: %d %v", code, v["eva_mode"])
	}
	if code, v := put(`{"eva_mode":"shadow"}`); code != http.StatusOK || v["eva_mode"] != "off" || derefString(s.settings(context.Background()).EvaMode) != "off" {
		t.Fatalf("shadow: %d %v", code, v["eva_mode"])
	}
	if code, _ := put(`{"eva_mode":"maybe"}`); code != http.StatusBadRequest {
		t.Fatalf("bad mode accepted: %d", code)
	}
	setSettings(t, s, func(v *Settings) { v.EvaMode = new("shadow") }) // stored by a Phase 0a build
	if v := view(); v["eva_mode"] != "off" {
		t.Fatalf("stored shadow reads %v", v["eva_mode"])
	}
}

// The deadline holds end to end: a result decoded and rendered after it is dropped, and Context never waits past it.
func TestEvaInjectLateRenderIsDropped(t *testing.T) {
	old := evaInjectDeadline
	evaInjectDeadline = 150 * time.Millisecond
	defer func() { evaInjectDeadline = old }()
	evaRenderHook = func() { time.Sleep(300 * time.Millisecond) }
	defer func() { evaRenderHook = nil }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(evaHotJSON)) }))
	defer srv.Close()
	s := evaInjectService(t, "on", srv.URL)
	start := time.Now()
	res := s.Context(context.Background(), ContextParams{SessionID: "main", MachineID: "server", Query: "what is 72538703 doing", Source: "user"})
	if res.Eva != "" {
		t.Fatalf("a late render was injected:\n%s", res.Eva)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("Context waited %v", took)
	}
	if l := waitLines(t, s.evaShadow.logPath, 1)[0]; l.Reason != "late" || l.Items != 0 {
		t.Fatalf("telemetry %+v", l)
	}
}

// Eva's standing rules: one line per rule, each with its own memory id and "as of standing", all counted in N.
func TestRenderEvaStandingRules(t *testing.T) {
	out := renderEvaInjection([]evaHotItem{{ItemID: "standing_rules:persona:main", Layer: "durable_memory",
		Content: "Standing rules the owner set:\n- draft before any config write\n- never publish without review", SourceRefs: []string{"memory:r1", "memory:r2"}}}, evaInjectBudgetTokens)
	for _, w := range []string{"[eva-memory items=2 ", "- [as of standing · memory:r1] draft before any config write", "- [as of standing · memory:r2] never publish without review"} {
		if !strings.Contains(out.Body, w) {
			t.Fatalf("lacks %q:\n%s", w, out.Body)
		}
	}
	if strings.Contains(out.Body, "unknown") || strings.Contains(out.Body, "Standing rules the owner set") {
		t.Fatalf("flattened or kept the header:\n%s", out.Body)
	}
	// refs that do not match the lines one to one: the item's own id for each line, still one line per rule
	mis := renderEvaInjection([]evaHotItem{{ItemID: "standing_rules:c", Layer: "durable_memory", Content: "- a rule\n- b rule", SourceRefs: []string{"only-one"}}}, evaInjectBudgetTokens)
	if mis.Items != 2 || !strings.Contains(mis.Body, "- [as of standing · standing_rules:c] a rule") {
		t.Fatalf("mismatched refs:\n%s", mis.Body)
	}
}

// The shadow worker reads the same normalised mode as everything else: a stored "shadow" is off, it never enables.
func TestEvaShadowWorkerSeesStoredShadowAsOff(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer srv.Close()
	s := evaInjectService(t, "shadow", srv.URL)
	e := &s.evaShadow
	if mode, _ := e.settings(context.Background()); mode != "off" {
		t.Fatalf("worker reads %q", mode)
	}
	e.refresh(context.Background())
	if e.enabled.Load() || calls.Load() != 0 {
		t.Fatalf("stored shadow enabled the worker (enabled %v, eva calls %d)", e.enabled.Load(), calls.Load())
	}
}

// Turning the switch emits the assistant_settings broadcast every open client re-reads the profile on.
func TestEvaModeChangeBroadcastsSettings(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	put := func(body string) {
		t.Helper()
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/v1/assistant", strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	count := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := 0
		for _, ev := range f.events {
			if ev == string(assistantwire.SettingsChangedEventType) {
				n++
			}
		}
		return n
	}
	before := count()
	put(`{"eva_mode":"on"}`)
	if count() != before+1 {
		t.Fatal("turning eva on did not broadcast assistant_settings")
	}
	put(`{"eva_mode":"off"}`)
	if count() != before+2 {
		t.Fatal("turning eva off did not broadcast assistant_settings")
	}
}
