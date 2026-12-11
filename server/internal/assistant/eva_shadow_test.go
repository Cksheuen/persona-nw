package assistant

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Eva × Persona Phase 0a (persona-integration-fable.md "v3 Phase 0a" §2/§5/§6, "v3.1" #3/#5/#6/#7).

// shadowReady makes s's shadow enabled with no worker running: offers stay in the channel for the test to read.
func shadowReady(s *Service, url string) *evaShadowState {
	e := &s.evaShadow
	ch := make(chan evaShadowOffer, evaShadowQueueCap)
	e.ch.Store(&ch)
	e.url.Store(url)
	e.enabled.Store(true)
	return e
}

// shadowWorker is a worker state for handle(): a real HTTP client against url, a temp log, everything allowed.
func shadowWorker(t *testing.T, url string) *evaShadowState {
	t.Helper()
	e := &evaShadowState{}
	initShadowWorker(t, e, url)
	return e
}

func initShadowWorker(t *testing.T, e *evaShadowState, url string) {
	e.now, e.client, e.logPath = time.Now, evaLoopbackClient(), filepath.Join(t.TempDir(), "eva-shadow.jsonl")
	e.timeout.Store(int64(12 * time.Second))
	e.authorize, e.fgMaxWait = func(context.Context, evaShadowOffer) bool { return true }, 10*time.Millisecond
	e.url.Store(url)
	e.enabled.Store(true)
}

func shadowLines(t *testing.T, path string) []evaShadowLine {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []evaShadowLine
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if len(sc.Bytes()) > evaShadowLineMax {
			t.Fatalf("line over %d bytes: %d", evaShadowLineMax, len(sc.Bytes()))
		}
		var l evaShadowLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		out = append(out, l)
	}
	return out
}

var anchoredOffer = evaShadowOffer{SessionID: "main", MachineID: "m1", Query: "what is outreach experiment 72538703 now", Source: "user", Seq: 1, Anchor: true}

// #6: Context answers exactly the same with the shadow on and off, field by field; the shadow only queues an offer.
func TestEvaShadowLeavesContextResultUnchanged(t *testing.T) {
	s, _ := scopeFixture(t)
	params := ContextParams{SessionID: "main", MachineID: "m1", Query: "check experiment 72538703", Source: "user", Seq: 7}
	e := shadowReady(s, "http://127.0.0.1:1") // before any Context: no real worker is started
	for attempt := 0; ; attempt++ {
		e.enabled.Store(false)
		off1 := s.Context(context.Background(), params)
		e.enabled.Store(true)
		on := s.Context(context.Background(), params)
		e.enabled.Store(false)
		off2 := s.Context(context.Background(), params)
		// Upstream numbers every live read with a fresh clock (contextRevisions.readLive): Revision moves on every
		// Context call, shadow or not, so it is a read-order marker, not context content the shadow may change.
		off1.Revision, on.Revision, off2.Revision = 0, 0, 0
		if !reflect.DeepEqual(off1, off2) { // the snapshot's clock moved between the reads: read again
			if attempt < 3 {
				continue
			}
			t.Fatal("the context never held still")
		}
		if !reflect.DeepEqual(on, off1) {
			t.Fatalf("shadow changed the context:\noff %+v\non  %+v", off1, on)
		}
		select {
		case o := <-*e.ch.Load():
			if o.SessionID != "main" || o.Seq != 7 || o.Source != "user" || !o.Anchor || o.Short || o.NonUser {
				t.Fatalf("offer %+v", o)
			}
		default:
			t.Fatal("no offer queued for the main conversation")
		}
		return
	}
}

// §2: the message path never blocks: a full queue drops and counts; a side conversation is not offered.
func TestEvaShadowOfferNeverBlocks(t *testing.T) {
	s := &Service{}
	e := shadowReady(s, "http://127.0.0.1:1")
	start := time.Now()
	for i := range evaShadowQueueCap + 5 {
		s.evaShadowOffer(ContextParams{SessionID: "main", Query: "message 72538703", Source: "user", Seq: uint64(i)}, true, false, false)
	}
	s.evaShadowOffer(ContextParams{SessionID: "side", Query: "message 72538703"}, false, false, false)
	if time.Since(start) > 50*time.Millisecond {
		t.Fatalf("offers took %v", time.Since(start))
	}
	if len(*e.ch.Load()) != evaShadowQueueCap || e.droppedFull.Load() != 5 || e.skippedNotMain.Load() != 1 {
		t.Fatalf("queued %d dropped %d not-main %d", len(*e.ch.Load()), e.droppedFull.Load(), e.skippedNotMain.Load())
	}
	e.openNano.Store(time.Now().Add(time.Minute).UnixNano())
	s.evaShadowOffer(ContextParams{SessionID: "main", Query: "message 72538703"}, true, false, false)
	if e.skippedBreaker.Load() != 1 {
		t.Fatal("an open breaker must skip at admission")
	}
}

func TestEvaShadowGateDecisions(t *testing.T) {
	for _, c := range []struct {
		q, source              string
		anchor, short, nonUser bool
	}{
		{"继续", "user", false, true, false},
		{"ok.", "user", false, true, false},
		{"帮我看一下这个实验现在是什么状态", "user", false, false, false},
		{"看下 72538703 的分组", "user", true, false, false},
		{"改 latam_homepage_community 的配置", "user", true, false, false},
		{"please check the deployment", "user", true, false, false},
		{"what is this about then", "user", false, false, false},
		{"看下 72538703 的分组", "notification", true, false, true},
		{"看下 72538703 的分组", "unknown", true, false, true},
	} {
		a, sh, nu := evaGateString(c.q, c.source)
		if a != c.anchor || sh != c.short || nu != c.nonUser {
			t.Errorf("%q/%s: anchor %v short %v nonuser %v", c.q, c.source, a, sh, nu)
		}
	}
}

// A successful shadow compile: the request is the shadow contract, the line carries ids/lengths/80-char heads.
func TestEvaShadowCompileLogsWouldInject(t *testing.T) {
	var got map[string]any
	var hdr http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr = r.Header.Clone()
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"hotItems": []map[string]any{{"itemId": "durable_memory:abc", "layer": "durable_memory", "content": strings.Repeat("记", 200)}},
			"shadow":   map[string]any{"selectorStatus": "selected", "timings": map[string]any{"totalMs": 1200}},
		})
	}))
	defer srv.Close()
	s := &Service{}
	e := &s.evaShadow
	initShadowWorker(t, e, srv.URL)
	s.evaShadowActivity("m1", json.RawMessage(`{"in_flight":0,"last_start_ms_ago":600000}`)) // a known, idle foreground
	e.handle(context.Background(), anchoredOffer)
	lines := shadowLines(t, e.logPath)
	if len(lines) != 1 || lines[0].Event != "compile" || !lines[0].Pass || lines[0].Status != 200 {
		t.Fatalf("lines %+v", lines)
	}
	if w := lines[0].WouldInject; len(w) != 1 || w[0].ID != "durable_memory:abc" || len([]rune(w[0].Head)) != 80 {
		t.Fatalf("would_inject %+v", lines[0].WouldInject)
	}
	if got["deliveryMode"] != "shadow" || got["purpose"] != "external_agent" || got["principalId"] != evaShadowPrincipal || got["latestUserMessage"] != anchoredOffer.Query {
		t.Fatalf("request %v", got)
	}
	if hdr.Get("x-deadline-ms") == "" || hdr.Get("x-selector-allowed") != "" {
		t.Fatalf("headers %v", hdr)
	}
	// the same session again within 20 s: gated out by the interval, no request
	got = nil
	e.handle(context.Background(), evaShadowOffer{SessionID: "main", Query: "another question about deploy_service", Source: "user", Anchor: true})
	if lines := shadowLines(t, e.logPath); got != nil || lines[1].Pass || lines[1].Gate["interval"] {
		t.Fatalf("second offer %+v", lines[1])
	}
}

// §4/v3.1 #7: infra errors trip the breaker after 3; a selection result (200) does not; recovery needs /health.
func TestEvaShadowBreaker(t *testing.T) {
	var status atomic.Int32
	status.Store(503)
	var circuitOpen atomic.Bool
	circuitOpen.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "selectorRoute": map[string]any{"circuitOpen": circuitOpen.Load()}})
			return
		}
		w.WriteHeader(int(status.Load()))
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "busy", "class": "infra"}})
	}))
	defer srv.Close()
	e := shadowWorker(t, srv.URL)
	clock := time.Now()
	e.now = func() time.Time { return clock }
	for i := range 3 {
		o := anchoredOffer
		o.SessionID = "s" + string(rune('a'+i)) // fresh sessions: the interval gate does not apply
		e.handle(context.Background(), o)
	}
	if e.openNano.Load() == 0 {
		t.Fatal("3 infra failures did not open the breaker")
	}
	o := anchoredOffer
	o.SessionID = "sd"
	e.handle(context.Background(), o)
	lines := shadowLines(t, e.logPath)
	if l := lines[len(lines)-1]; l.Reason != "breaker" || l.ErrorKind != "" {
		t.Fatalf("while open %+v", l)
	}
	clock = clock.Add(evaShadowBreakerOpen + time.Second)
	o.SessionID = "se"
	e.handle(context.Background(), o) // /health says the selector is still unavailable: stays closed
	if l := shadowLines(t, e.logPath); l[len(l)-1].Reason != "breaker" {
		t.Fatalf("reopened while Eva reports circuitOpen: %+v", l[len(l)-1])
	}
	circuitOpen.Store(false)
	status.Store(200)
	clock = clock.Add(evaShadowBreakerOpen + time.Second)
	o.SessionID = "sf"
	e.handle(context.Background(), o)
	if l := shadowLines(t, e.logPath); l[len(l)-1].Status != 200 || e.openNano.Load() != 0 {
		t.Fatalf("not recovered: %+v", l[len(l)-1])
	}
}

// v3.1 #3: a busy foreground → the compile goes with x-selector-allowed: 0; a foreground start during a
// selector-allowed compile cancels it (the HTTP request is dropped).
func TestEvaShadowForeground(t *testing.T) {
	var allowed atomic.Value
	release := make(chan struct{})
	var sawCancel atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body) // a read body lets the server notice the client going away
		allowed.Store(r.Header.Get("x-selector-allowed"))
		if r.Header.Get("x-selector-allowed") == "0" {
			_, _ = w.Write([]byte(`{"hotItems":[],"shadow":{"selectorStatus":"deferred_foreground"}}`))
			return
		}
		select {
		case <-r.Context().Done():
			sawCancel.Store(true)
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release) // before Close: never leave the handler blocked
	s := &Service{}
	e := &s.evaShadow
	initShadowWorker(t, e, srv.URL)
	s.evaShadowActivity("m1", json.RawMessage(`{"in_flight":1,"last_start_ms_ago":100,"started":true}`))
	e.handle(context.Background(), anchoredOffer)
	if allowed.Load() != "0" {
		t.Fatalf("busy foreground sent x-selector-allowed=%v", allowed.Load())
	}
	// idle now: the next compile is selector-allowed and hangs until a foreground start cancels it
	s.evaShadowActivity("m1", json.RawMessage(`{"in_flight":0,"last_start_ms_ago":600000}`))
	e.mu.Lock()
	e.fg["m1"].lastStartAt = time.Now().Add(-time.Hour)
	e.mu.Unlock()
	done := make(chan struct{})
	o := anchoredOffer
	o.SessionID = "other"
	go func() { e.handle(context.Background(), o); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for allowed.Load() != "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	s.evaShadowActivity("m1", json.RawMessage(`{"in_flight":1,"last_start_ms_ago":0,"started":true}`))
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a foreground start did not cancel the compile")
	}
	lines := shadowLines(t, e.logPath)
	if l := lines[len(lines)-1]; l.Cancelled != "foreground" || l.SelectorAllowed == nil || !*l.SelectorAllowed {
		t.Fatalf("line %+v", l)
	}
	if !sawCancel.Load() {
		t.Fatal("Eva's side never saw the request cancelled")
	}
}

// §2: a body over 256 KiB is not read past the limit.
func TestEvaShadowReadLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"hotItems":"` + strings.Repeat("x", evaShadowReadLimit+10) + `"}`))
	}))
	defer srv.Close()
	e := shadowWorker(t, srv.URL)
	e.handle(context.Background(), anchoredOffer)
	if l := shadowLines(t, e.logPath); l[0].ErrorKind != "bad_output:too_large" {
		t.Fatalf("line %+v", l[0])
	}
}

// Phase 0a fixes #2: settings init/refresh live in Service.Run's lifecycle; the message path reads atomics only — with
// the shadow off (or not started) it neither initialises anything nor waits for a slow settings read.
func TestEvaShadowOfferNeverInitialisesOrWaits(t *testing.T) {
	s := &Service{}
	start := time.Now()
	s.evaShadowOffer(ContextParams{SessionID: "main", Query: "message 72538703", Source: "user"}, true, false, false)
	if s.evaShadow.ch.Load() != nil || s.evaShadow.client != nil || time.Since(start) > 10*time.Millisecond {
		t.Fatal("the message path initialised the shadow")
	}
	release := make(chan struct{})
	var reads atomic.Int32
	e := &s.evaShadow
	e.logPath = filepath.Join(t.TempDir(), "eva-shadow.jsonl")
	e.settings = func(ctx context.Context) (string, string) {
		reads.Add(1)
		select { // a stuck settings read (DB down)
		case <-release:
		case <-ctx.Done():
		}
		return "off", ""
	}
	e.authorize = func(context.Context, evaShadowOffer) bool { return true }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.evaShadowRun(ctx); close(done) }()
	waitFor(t, "the first settings read", func() bool { return reads.Load() == 1 })
	start = time.Now()
	for range 100 {
		s.evaShadowOffer(ContextParams{SessionID: "main", Query: "message 72538703", Source: "user"}, true, false, false)
	}
	if time.Since(start) > 20*time.Millisecond {
		t.Fatalf("offers waited for the settings read: %v", time.Since(start))
	}
	close(release)
	waitFor(t, "the shadow started", func() bool { return e.ch.Load() != nil })
	if e.enabled.Load() {
		t.Fatal("eva_mode off must leave the shadow disabled")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("evaShadowRun did not stop with its ctx")
	}
}

// #8: the deadlines come from Eva's shadow config (/health); an inconsistent or missing one keeps the shadow off.
func TestEvaShadowTakesDeadlinesFromEvaConfig(t *testing.T) {
	var cfg atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{"status": "ok"}
		if c := cfg.Load(); c != nil && c.(map[string]any) != nil {
			body["shadow"] = c
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	defer srv.Close()
	e := &evaShadowState{client: evaLoopbackClient(), settings: func(context.Context) (string, string) { return "shadow", srv.URL }}
	cfg.Store(map[string]any(nil))
	e.refresh(context.Background())
	if e.enabled.Load() || e.disabled.Load() != "eva_config_unknown" {
		t.Fatalf("no config: enabled %v (%v)", e.enabled.Load(), e.disabled.Load())
	}
	cfg.Store(map[string]any{"selectorMode": "on", "route": "agy", "hubTimeoutMs": 12000, "coreDeadlineMs": 120000})
	e.refresh(context.Background())
	if e.enabled.Load() || e.disabled.Load() != "eva_config_deadlines_inconsistent" {
		t.Fatalf("hub 12 s < core 120 s: enabled %v (%v)", e.enabled.Load(), e.disabled.Load())
	}
	cfg.Store(map[string]any{"selectorMode": "off", "hubTimeoutMs": 12000, "coreDeadlineMs": 10000})
	e.refresh(context.Background())
	if !e.enabled.Load() || e.taskTimeout() != 12*time.Second || !e.selOff.Load() {
		t.Fatalf("consistent config: enabled %v timeout %v selOff %v", e.enabled.Load(), e.taskTimeout(), e.selOff.Load())
	}
	e.settings = func(context.Context) (string, string) { return "shadow", "http://127.0.0.1:8788@outside.example" }
	e.refresh(context.Background())
	if e.enabled.Load() || e.disabled.Load() != "bad_url" {
		t.Fatal("a stored non-loopback URL must disable the shadow")
	}
}

// #3: unknown or stale foreground state forbids the selector; reports carry a sequence (an overtaken one is ignored);
// the foreground fields an assistant.context carried count when newer.
func TestEvaShadowForegroundUnknownStaleAndSequenced(t *testing.T) {
	s := &Service{}
	e := &s.evaShadow
	now := time.Now()
	if idle, _, why := e.foregroundIdle(now); idle || why != "unknown" {
		t.Fatalf("no report: idle %v %q", idle, why)
	}
	s.evaShadowActivity("m1", json.RawMessage(`{"in_flight":1,"last_start_ms_ago":600000,"boot":"b1","seq":5}`))
	s.evaShadowActivity("m1", json.RawMessage(`{"in_flight":0,"last_start_ms_ago":600000,"boot":"b1","seq":4}`)) // overtaken
	if idle, n, why := e.foregroundIdle(time.Now()); idle || n != 1 || why != "busy" {
		t.Fatalf("an older report replaced a newer one: idle %v n %d %q", idle, n, why)
	}
	s.evaShadowActivity("m1", json.RawMessage(`{"in_flight":0,"last_start_ms_ago":600000,"boot":"b2","seq":1}`)) // node restarted
	if idle, _, why := e.foregroundIdle(time.Now()); !idle {
		t.Fatalf("a new boot's first report was ignored: %q", why)
	}
	if idle, _, why := e.foregroundIdle(time.Now().Add(evaFgStale + time.Second)); idle || why != "stale" {
		t.Fatalf("a report older than %v must be stale: idle %v %q", evaFgStale, idle, why)
	}
	if idle, _, why := e.foregroundIdle(time.Now().Add(evaFgForget)); idle || why != "unknown" {
		t.Fatalf("a machine silent for %v is forgotten (unknown): idle %v %q", evaFgForget, idle, why)
	}
	// the context-carried fields: a newer offer saying 1 in flight makes the machine busy
	s.evaShadowActivity("m1", json.RawMessage(`{"in_flight":0,"last_start_ms_ago":600000,"boot":"b2","seq":2}`))
	e.observeOffer(evaShadowOffer{MachineID: "m1", Seq: 9, FgInFlight: 1, At: time.Now().Add(time.Millisecond)})
	if idle, _, why := e.foregroundIdle(time.Now().Add(2 * time.Millisecond)); idle || why != "busy" {
		t.Fatalf("context-carried in-flight ignored: idle %v %q", idle, why)
	}
	// an old node (no seq) carries no foreground fields: nothing changes
	e.observeOffer(evaShadowOffer{MachineID: "m2", At: time.Now()})
	e.mu.Lock()
	_, known := e.fg["m2"]
	e.mu.Unlock()
	if known {
		t.Fatal("an offer without seq must not create foreground state")
	}
}

// #7: eva_url is parsed (net/url), not prefix-matched; the client dials loopback only and never follows a redirect.
func TestEvaShadowLoopbackOnly(t *testing.T) {
	for raw, ok := range map[string]bool{
		"http://127.0.0.1:8788":                   true,
		"http://localhost:8788/":                  true,
		"http://[::1]:8788":                       true,
		"http://127.0.0.1:8788@outside.example":   false,
		"http://user:pw@127.0.0.1:8788":           false,
		"https://127.0.0.1:8788":                  false,
		"http://127.0.0.1":                        false,
		"http://127.0.0.1:0":                      false,
		"http://127.0.0.1.outside.example:8788":   false,
		"http://127.0.0.1:8788/v1?x=1":            false,
		"http://203.0.113.5:8788":                 false,
		"http://localhost:8788#frag":              false,
		"http://127.0.0.1:8788/../../etc":         false,
		"http://localhost:99999":                  false,
		"http://localhost:8788\\@outside.example": false,
	} {
		if _, err := evaLoopbackURL(raw); (err == nil) != ok {
			t.Errorf("%q: accepted %v, want %v", raw, err == nil, ok)
		}
	}
	if err := evaLoopbackOnly("tcp", "93.184.216.34:80", nil); err == nil {
		t.Fatal("the dialer accepted a non-loopback address")
	}
	if err := evaLoopbackOnly("tcp", "127.0.0.1:80", nil); err != nil {
		t.Fatal(err)
	}
	var followed atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed.Store(true)
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer srv.Close()
	res, err := evaLoopbackClient().Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if followed.Load() || res.StatusCode != http.StatusFound {
		t.Fatalf("redirect followed (%v, %d)", followed.Load(), res.StatusCode)
	}
}

// #9: a compile in flight is bound to the run's ctx: cancelling it (shutdown) drops the request at once.
func TestEvaShadowWorkerBoundToRunCtx(t *testing.T) {
	release := make(chan struct{})
	var sawCancel atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		select {
		case <-r.Context().Done():
			sawCancel.Store(true)
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	e := shadowWorker(t, srv.URL)
	e.selOff.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.handle(ctx, anchoredOffer); close(done) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the in-flight compile outlived the run ctx")
	}
	waitFor(t, "Eva seeing the cancel", sawCancel.Load)
	if l := shadowLines(t, e.logPath); l[len(l)-1].Cancelled != "shutdown" || l[len(l)-1].FgWhy != "selector_off" {
		t.Fatalf("line %+v", l[len(l)-1])
	}
}
