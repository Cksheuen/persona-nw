package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/evawatch"
	"github.com/nwverse/persona/server/internal/i18n"
)

// RETIRED as a setting: eva_mode is now the user's visible on/off switch (eva_context.go) and a stored "shadow" reads as
// off, so the worker below never enables and nothing is posted to Eva's shadow route. The breaker, loopback client, URL
// check, error classes and telemetry writer are what injection reuses.
//
// Eva shadow (Eva × Persona Phase 0a, eva repo .eva/context-backtest/optimization/persona-integration-fable.md
// "v3 Phase 0a" and "v3.1"): measure what Eva's memory would add to main-chat messages without changing anything
// Persona sends. With assistant settings eva_mode "shadow" and eva_url set, each main-conversation message is offered
// to ONE background worker that asks Eva for a shadow compile and writes the outcome to $PERSONA_HOME/eva-shadow.jsonl.
//
// Invariants:
//   - The message path (Context → evaShadowOffer) does no I/O and never waits: atomics, a bounded pure-string gate
//     and a non-blocking send on a capacity-8 channel (full: dropped and counted). It never changes ContextResult.
//     It never initialises anything either: with the shadow off (the default) it reads one atomic and returns.
//   - Everything else runs under Service.Run's ctx (evaShadowRun): a refresher (settings every 30 s, re-validated
//     URL, Eva's /health for its shadow config) and ONE worker (authorization re-check, session state ≤ 64 sessions LRU,
//     the foreground wait, the HTTP call, the circuit breaker, the JSONL ≤ 4 KiB a line, 64 MiB × 7). Both stop with ctx.
//   - Deadlines have one source: Eva's shadow config, read from its /health (shadow.hubTimeoutMs/coreDeadlineMs). The
//     hub refuses to enable the shadow until it has read one with hubTimeoutMs ≥ coreDeadlineMs + 1 s.
//   - Eva is reached only on loopback: the URL is checked with net/url (http, 127.0.0.1/localhost/::1, a port, no
//     userinfo/path/query), the dialer refuses any non-loopback address and redirects are never followed.
//   - Foreground first (v3.1 #3): nodes report foreground activity with a sequence number and a heartbeat
//     (assistant.eva_activity, node/eva_shadow.go), and every assistant.context carries the node's count too. The
//     worker lets the selector run only when every known machine reported recently (stale or no report = not allowed),
//     none has a turn in flight and none started one in the last evaFgIdle; it waits at most evaFgMaxWait, then asks
//     for RRF only. A foreground start while a compile is in flight cancels it. With Eva's selector off there is
//     nothing to protect: no wait.

const (
	evaShadowQueueCap      = 8
	evaShadowDialTimeout   = 2 * time.Second
	evaShadowReadLimit     = 256 << 10
	evaShadowBreakerTrips  = 3
	evaShadowBreakerOpen   = 120 * time.Second
	evaShadowLogMax        = 64 << 20
	evaShadowLogKeep       = 7
	evaShadowLineMax       = 4 << 10
	evaShadowSessionsMax   = 64
	evaShadowSessionTerms  = 96 // bigram/word set kept per session for the topic-shift test (≤ 2 KiB)
	evaShadowQueryMax      = 4096
	evaShadowMinInterval   = 20 * time.Second
	evaShadowEveryN        = 10
	evaShadowSettingsEvery = 30 * time.Second
	evaFgIdle              = 20 * time.Second
	evaFgMaxWait           = 60 * time.Second
	evaFgStale             = 30 * time.Second // 3 node heartbeats: older = the machine's state is unknown
	evaFgForget            = 10 * time.Minute // a machine silent this long is gone (disconnected)
	evaShadowTimeoutMin    = 5 * time.Second
	evaShadowTimeoutMax    = 10 * time.Minute
	evaShadowMachinesMax   = 64
	// evaShadowPrincipal is the principal of Eva's frozen shadow store (its memories were imported under it).
	evaShadowPrincipal = "eval-backtest-1120"
	// EvaActivityMethod is the node → hub request reporting foreground activity (no session params, no DB).
	EvaActivityMethod = "assistant.eva_activity"
)

// evaShadowOffer is what the message path hands the worker: plain values, computed without I/O.
type evaShadowOffer struct {
	SessionID, MachineID, Cwd, Query, Source string
	Seq                                      uint64
	FgInFlight                               int
	FgLastStartMs                            int64
	CleanRound, Background                   bool
	At                                       time.Time
	Anchor, Short, NonUser                   bool
}

type evaSessionState struct {
	lastCompileAt  time.Time
	lastTerms      map[string]struct{}
	sinceCompile   int
	lastUsed       time.Time
	lastCompileSeq uint64
}

type evaFgState struct {
	inFlight    int
	lastStartAt time.Time
	reportedAt  time.Time // when the hub last heard this machine's count (an activity report or an assistant.context)
	boot        string    // the node process's report stream; a new one restarts the sequence
	seq         uint64    // the last activity report's sequence number (older ones are ignored)
}

// evaShadowConfig is Eva's shadow config as its /health reports it (the one source of the deadlines).
type evaShadowConfig struct {
	SelectorMode   string `json:"selectorMode"`
	Route          string `json:"route"`
	HubTimeoutMs   int64  `json:"hubTimeoutMs"`
	CoreDeadlineMs int64  `json:"coreDeadlineMs"`
}

type evaShadowState struct {
	ch       atomic.Pointer[chan evaShadowOffer] // set once evaShadowRun started; nil: offers are not taken
	enabled  atomic.Bool                         // eva_mode == shadow, a valid loopback eva_url and a consistent Eva config
	url      atomic.Value                        // string
	timeout  atomic.Int64                        // the per-task deadline (ns) from Eva's config
	selOff   atomic.Bool                         // Eva's selector is off: RRF only, no foreground wait
	openNano atomic.Int64                        // breaker closed until this time (unix nano); 0 = open for traffic
	disabled atomic.Value                        // string: why the shadow is not enabled (for the log)

	droppedFull, skippedBreaker, skippedNotMain, writeErrors atomic.Uint64

	initOnce sync.Once // evaShadowInit, from the worker or the first injection (eva_context.go)

	mu           sync.Mutex
	sessions     map[string]*evaSessionState
	fg           map[string]*evaFgState // machine → foreground
	cancelActive context.CancelFunc     // the in-flight compile's cancel, while one runs with the selector allowed
	cancelled    bool
	fails        int

	logMu   sync.Mutex
	logPath string
	client  *http.Client
	now     func() time.Time
	// hooks for tests
	fgMaxWait time.Duration // 0: evaFgMaxWait
	authorize func(ctx context.Context, o evaShadowOffer) bool
	settings  func(ctx context.Context) (mode, url string)
}

var (
	evaShortConfirm = regexp.MustCompile(`(?i)^(继续|好|ok|okay|嗯|行|可以|go|yes|继续吧|做吧|好的|收到)[。.!！~]*$`)
	evaLatinWord    = regexp.MustCompile(`[A-Za-z][A-Za-z0-9]*`)
	evaDigits       = regexp.MustCompile(`[0-9]{4,}`)
	evaIdentifier   = regexp.MustCompile(`[A-Za-z0-9]+[/._\-][A-Za-z0-9/._\-]*[A-Za-z0-9]`)
	evaStopwords    = map[string]bool{"this": true, "that": true, "with": true, "from": true, "have": true, "what": true, "when": true, "where": true, "which": true, "will": true, "would": true, "should": true, "could": true, "there": true, "their": true, "about": true, "into": true, "then": true, "than": true, "them": true, "they": true, "were": true, "been": true, "your": true, "just": true, "like": true, "also": true, "some": true, "only": true, "please": true, "thanks": true, "here": true, "does": true, "make": true, "need": true, "want": true}
)

// evaGateString is the message path's pure-string part of the gate (§C.3): non-user source, short confirmation, anchor.
func evaGateString(query, source string) (anchor, short, nonUser bool) {
	nonUser = source != "user" // an old node sends none: "unknown", recorded but not gated in
	q := strings.TrimSpace(query)
	short = utf8.RuneCountInString(strings.Join(strings.Fields(q), "")) < 8 || evaShortConfirm.MatchString(q)
	if evaDigits.MatchString(q) || evaIdentifier.MatchString(q) {
		anchor = true
	} else {
		for _, w := range evaLatinWord.FindAllString(q, 64) {
			if len(w) >= 4 && !evaStopwords[strings.ToLower(w)] {
				anchor = true
				break
			}
		}
	}
	return
}

// evaShadowOffer hands one main-conversation message to the shadow worker. Message path: no I/O, no waiting, no
// initialisation: off (the default) is one atomic load.
func (s *Service) evaShadowOffer(p ContextParams, isMain, cleanRound, background bool) {
	e := &s.evaShadow
	if !e.enabled.Load() || p.Query == "" {
		return
	}
	ch := e.ch.Load()
	if ch == nil {
		return
	}
	if !isMain {
		e.skippedNotMain.Add(1)
		return
	}
	if open := e.openNano.Load(); open != 0 && time.Now().UnixNano() < open {
		e.skippedBreaker.Add(1)
		return
	}
	q := p.Query
	if len(q) > evaShadowQueryMax {
		q = q[:evaShadowQueryMax]
		for len(q) > 0 && !utf8.ValidString(q) {
			q = q[:len(q)-1]
		}
	}
	source := p.Source
	if source == "" {
		source = "unknown"
	}
	anchor, short, nonUser := evaGateString(q, source)
	o := evaShadowOffer{SessionID: p.SessionID, MachineID: p.MachineID, Cwd: p.Cwd, Query: q, Source: source, Seq: p.Seq,
		FgInFlight: p.FgInFlight, FgLastStartMs: p.FgLastStartMs, CleanRound: cleanRound, Background: background, At: time.Now(),
		Anchor: anchor, Short: short, NonUser: nonUser}
	select {
	case *ch <- o:
	default:
		e.droppedFull.Add(1)
	}
}

// evaShadowActivity records a node's foreground report (assistant.eva_activity): in memory only. Reports carry the
// node's boot id and a sequence number; one older than the last one heard is ignored (it was overtaken). A new
// foreground start while a selector-allowed compile is in flight cancels that compile.
func (s *Service) evaShadowActivity(machine string, params json.RawMessage) {
	var a struct {
		InFlight       int    `json:"in_flight"`
		LastStartMsAgo int64  `json:"last_start_ms_ago"`
		Started        bool   `json:"started"`
		Boot           string `json:"boot"`
		Seq            uint64 `json:"seq"`
	}
	if json.Unmarshal(params, &a) != nil || machine == "" {
		return
	}
	e := &s.evaShadow
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.fgStateLocked(machine)
	if st == nil {
		return
	}
	if a.Boot != "" && a.Boot == st.boot && a.Seq != 0 && a.Seq <= st.seq {
		return // overtaken by a newer report
	}
	st.boot, st.seq = a.Boot, a.Seq
	st.inFlight, st.reportedAt = a.InFlight, now
	if a.LastStartMsAgo >= 0 {
		if at := now.Add(-time.Duration(a.LastStartMsAgo) * time.Millisecond); at.After(st.lastStartAt) {
			st.lastStartAt = at
		}
	}
	if a.Started && e.cancelActive != nil {
		e.cancelled = true
		e.cancelActive()
		e.cancelActive = nil
	}
}

// fgStateLocked returns machine's foreground state, creating it (≤ evaShadowMachinesMax); e.mu held.
func (e *evaShadowState) fgStateLocked(machine string) *evaFgState {
	if e.fg == nil {
		e.fg = map[string]*evaFgState{}
	}
	st := e.fg[machine]
	if st == nil {
		if len(e.fg) >= evaShadowMachinesMax {
			return nil
		}
		st = &evaFgState{}
		e.fg[machine] = st
	}
	return st
}

// observeOffer consumes the foreground fields an assistant.context carried (a node that sends seq sends them): they
// are as of the offer's time, so they only count when newer than what the machine last reported.
func (e *evaShadowState) observeOffer(o evaShadowOffer) {
	if o.MachineID == "" || o.Seq == 0 {
		return // an old node: no foreground fields
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.fgStateLocked(o.MachineID)
	if st == nil || !o.At.After(st.reportedAt) {
		return
	}
	st.inFlight, st.reportedAt = o.FgInFlight, o.At
	if o.FgLastStartMs > 0 {
		if at := o.At.Add(-time.Duration(o.FgLastStartMs) * time.Millisecond); at.After(st.lastStartAt) {
			st.lastStartAt = at
		}
	}
}

// foregroundIdle: the selector may run only when the hub knows every machine's foreground (no machine known = unknown;
// a report older than evaFgStale = stale), none has a turn in flight, and the last start anywhere was ≥ evaFgIdle ago.
// A machine silent for evaFgForget is forgotten (disconnected). why is "" when idle, else unknown|stale|busy|recent_start.
func (e *evaShadowState) foregroundIdle(now time.Time) (idle bool, inFlight int, why string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	sinceStart := time.Duration(1<<62 - 1)
	stale := false
	for m, st := range e.fg {
		age := now.Sub(st.reportedAt)
		if age >= evaFgForget {
			delete(e.fg, m)
			continue
		}
		if age > evaFgStale {
			stale = true
		}
		inFlight += st.inFlight
		if !st.lastStartAt.IsZero() && now.Sub(st.lastStartAt) < sinceStart {
			sinceStart = now.Sub(st.lastStartAt)
		}
	}
	switch {
	case len(e.fg) == 0:
		why = "unknown"
	case stale:
		why = "stale"
	case inFlight > 0:
		why = "busy"
	case sinceStart < evaFgIdle:
		why = "recent_start"
	}
	return why == "", inFlight, why
}

// evaShadowRun is the shadow's lifecycle, under Service.Run's ctx: it sets up the state, then runs the refresher and
// the one worker until ctx ends. Nothing here runs on the message path.
func (s *Service) evaShadowRun(ctx context.Context) {
	e := &s.evaShadow
	e.initOnce.Do(s.evaShadowInit)
	ch := make(chan evaShadowOffer, evaShadowQueueCap)
	e.refresh(ctx)
	e.ch.Store(&ch)
	go func() {
		tick := time.NewTicker(evaShadowSettingsEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				e.refresh(ctx)
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			e.enabled.Store(false)
			return
		case o := <-ch:
			e.handle(ctx, o)
		}
	}
}

func (s *Service) evaShadowInit() {
	e := &s.evaShadow
	if e.now == nil {
		e.now = time.Now
	}
	if e.client == nil {
		e.client = evaLoopbackClient()
	}
	if e.logPath == "" {
		home := os.Getenv("PERSONA_HOME")
		if home == "" {
			if h, err := os.UserHomeDir(); err == nil {
				home = filepath.Join(h, ".persona")
			}
		}
		e.logPath = filepath.Join(home, "eva-shadow.jsonl")
	}
	if e.settings == nil {
		e.settings = func(ctx context.Context) (string, string) {
			v, _ := s.settingsLastGood(ctx)
			// evaModeOf: "on" or "off", never "shadow" (retired, eva_context.go): the worker below never enables
			return evaModeOf(v), derefString(v.EvaURL)
		}
	}
	if e.authorize == nil {
		e.authorize = func(ctx context.Context, o evaShadowOffer) bool {
			return s.isMain(ctx, o.SessionID) && s.ownersPersonal(ctx, o.MachineID, o.SessionID)
		}
	}
}

// evaLoopbackClient is the strict loopback client owned by evawatch (no non-loopback dial, proxy, redirects).
func evaLoopbackClient() *http.Client { return evawatch.LoopbackHTTPClient() }
func evaLoopbackOnly(network, address string, conn syscall.RawConn) error {
	return evawatch.LoopbackOnly(network, address, conn)
}
func evaLoopbackURL(raw string) (string, error) { return evawatch.LoopbackURL(raw) }

// evaWatchNew wires a fresh Watch per call (the loop goroutine and each briefing build one), so no shared instance or Service field.
func evaWatchNew(s *Service) *evawatch.Watch {
	return evawatch.New(
		evawatch.WithPrincipal(evaShadowPrincipal),
		evawatch.WithBaseURLFunc(func(ctx context.Context) string { return evaURLOf(s.settings(ctx)) }),
		evawatch.WithStoreFunc(func() evawatch.SettingStore { return s.store() }),
		evawatch.WithLang(func(ctx context.Context) i18n.Lang { return s.lang(ctx) }),
		evawatch.WithLogger(s.logf),
		evawatch.WithSender(func(ctx context.Context, p evawatch.Push) error {
			_, err := s.pushResult(withCard(ctx, cardEvaWatch), Notification{ID: p.ID(), Title: p.Title(), Body: p.Body(), Level: evawatch.PushLevelP1})
			return err
		}),
	)
}

// EvaBriefLines implements modules/briefing.evaBriefSource; nil omits the section.
func (p briefTaskPort) EvaBriefLines(ctx context.Context, lang string, now time.Time, loc *time.Location) []string {
	s := p.s
	if loc == nil {
		loc = s.location(ctx)
	}
	// Same brief_digest checkpoint as the task briefing (store, else the in-memory book); BriefWindowStart adds the Monday rule.
	lines := evaWatchNew(s).BriefLines(ctx, i18n.Lang(lang), evawatch.BriefWindowStart(s.briefDigestSince(ctx, now), now, loc), now)
	if personal := s.evaPersonalBriefingLines(ctx); len(personal) > 0 {
		lines = append(lines, personal...)
	}
	return lines
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (e *evaShadowState) setDisabled(why string) {
	e.enabled.Store(false)
	e.disabled.Store(why)
}

// refresh re-reads the settings and Eva's shadow config (off the message path). Off → disabled at once, without
// touching Eva. On → enabled only with a loopback URL and a consistent config (hub ≥ core + 1 s).
func (e *evaShadowState) refresh(ctx context.Context) {
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	mode, raw := e.settings(sctx)
	if mode != "shadow" || raw == "" {
		e.setDisabled("off")
		return
	}
	base, err := evaLoopbackURL(raw)
	if err != nil {
		e.setDisabled("bad_url")
		return
	}
	e.url.Store(base)
	cfg, err := e.fetchConfig(ctx)
	if err != nil {
		if e.timeout.Load() > 0 { // a config was read before: keep it (Eva down is the breaker's business)
			e.enabled.Store(true)
			return
		}
		e.setDisabled("eva_config_unknown")
		return
	}
	if why := evaConfigProblem(cfg); why != "" {
		e.setDisabled(why)
		return
	}
	e.timeout.Store(int64(time.Duration(cfg.HubTimeoutMs) * time.Millisecond))
	e.selOff.Store(cfg.SelectorMode != "on")
	e.disabled.Store("")
	e.enabled.Store(true)
}

// evaConfigProblem: why Eva's shadow config cannot be used ("" = it can).
func evaConfigProblem(c evaShadowConfig) string {
	hub := time.Duration(c.HubTimeoutMs) * time.Millisecond
	core := time.Duration(c.CoreDeadlineMs) * time.Millisecond
	switch {
	case c.SelectorMode != "on" && c.SelectorMode != "off":
		return "eva_config_mode"
	case hub < evaShadowTimeoutMin || hub > evaShadowTimeoutMax:
		return "eva_config_hub_timeout"
	case core <= 0 || hub < core+time.Second:
		return "eva_config_deadlines_inconsistent"
	}
	return ""
}

func (e *evaShadowState) fetchConfig(ctx context.Context) (evaShadowConfig, error) {
	h, err := e.health(ctx)
	if err != nil {
		return evaShadowConfig{}, err
	}
	if h.Shadow == nil {
		return evaShadowConfig{}, errors.New("eva /health has no shadow config")
	}
	return *h.Shadow, nil
}

type evaHealth struct {
	Status        string `json:"status"`
	SelectorRoute *struct {
		CircuitOpen bool `json:"circuitOpen"`
	} `json:"selectorRoute"`
	Shadow *evaShadowConfig `json:"shadow"`
}

func (e *evaShadowState) health(ctx context.Context) (evaHealth, error) {
	var h evaHealth
	base, _ := e.url.Load().(string)
	hctx, cancel := context.WithTimeout(ctx, evaShadowDialTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(hctx, http.MethodGet, base+"/health", nil)
	if err != nil {
		return h, err
	}
	res, err := e.client.Do(req)
	if err != nil {
		return h, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return h, fmt.Errorf("eva /health: %d", res.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&h)
	return h, err
}

func (e *evaShadowState) taskTimeout() time.Duration {
	if d := time.Duration(e.timeout.Load()); d > 0 {
		return d
	}
	return evaShadowTimeoutMin
}

// evaTerms: CJK bigrams and lower-case Latin words, for the topic-shift test (Dice).
func evaTerms(q string) map[string]struct{} {
	out := map[string]struct{}{}
	var prev rune
	for _, r := range q {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			if prev != 0 {
				out[string([]rune{prev, r})] = struct{}{}
			}
			prev = r
		} else {
			prev = 0
		}
		if len(out) >= evaShadowSessionTerms {
			return out
		}
	}
	for _, w := range evaLatinWord.FindAllString(q, -1) {
		if len(out) >= evaShadowSessionTerms {
			break
		}
		out[strings.ToLower(w)] = struct{}{}
	}
	return out
}

func evaDice(a, b map[string]struct{}) float64 {
	if len(a)+len(b) == 0 {
		return 1
	}
	n := 0
	for k := range a {
		if _, ok := b[k]; ok {
			n++
		}
	}
	return 2 * float64(n) / float64(len(a)+len(b))
}

// sessionGate applies the stateful part of the gate (shift / every10 / interval) and returns the decisions.
func (e *evaShadowState) sessionGate(o evaShadowOffer, now time.Time) (shift, every10, interval bool, terms map[string]struct{}) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sessions == nil {
		e.sessions = map[string]*evaSessionState{}
	}
	st := e.sessions[o.SessionID]
	if st == nil {
		if len(e.sessions) >= evaShadowSessionsMax { // LRU: forget the least recently used session
			var oldest string
			var at time.Time
			for id, v := range e.sessions {
				if oldest == "" || v.lastUsed.Before(at) {
					oldest, at = id, v.lastUsed
				}
			}
			delete(e.sessions, oldest)
		}
		st = &evaSessionState{}
		e.sessions[o.SessionID] = st
	}
	st.lastUsed = now
	if !o.NonUser {
		st.sinceCompile++
	}
	terms = evaTerms(o.Query)
	shift = st.lastTerms == nil || evaDice(terms, st.lastTerms) < 0.5
	every10 = st.sinceCompile >= evaShadowEveryN
	interval = st.lastCompileAt.IsZero() || now.Sub(st.lastCompileAt) >= evaShadowMinInterval
	return
}

func (e *evaShadowState) noteCompiled(o evaShadowOffer, terms map[string]struct{}, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if st := e.sessions[o.SessionID]; st != nil {
		st.lastCompileAt, st.lastTerms, st.sinceCompile, st.lastCompileSeq = now, terms, 0, o.Seq
	}
}

// evaShadowLine is one JSONL record; ≤ evaShadowLineMax.
type evaShadowLine struct {
	At              string            `json:"at"`
	Event           string            `json:"event"` // gate | compile | skipped
	Session         string            `json:"session"`
	Machine         string            `json:"machine,omitempty"`
	Seq             uint64            `json:"seq,omitempty"`
	Source          string            `json:"source"`
	QueryLen        int               `json:"query_len"`
	Gate            map[string]bool   `json:"gate"`
	Pass            bool              `json:"pass"`
	Reason          string            `json:"reason,omitempty"`
	FgWaitMs        int64             `json:"fg_wait_ms,omitempty"`
	FgInFlight      int               `json:"fg_in_flight"`
	FgWhy           string            `json:"fg_why,omitempty"` // why the selector was not allowed: unknown|stale|busy|recent_start|selector_off
	SelectorAllowed *bool             `json:"selector_allowed,omitempty"`
	E2EMs           int64             `json:"e2e_ms,omitempty"`
	QueueMs         int64             `json:"queue_ms,omitempty"`
	Status          int               `json:"status,omitempty"`
	ErrorKind       string            `json:"error_kind,omitempty"`
	ErrorClass      string            `json:"error_class,omitempty"`
	Cancelled       string            `json:"cancelled,omitempty"`
	Shadow          json.RawMessage   `json:"eva,omitempty"`
	WouldInject     []evaInjectRow    `json:"would_inject,omitempty"`
	Counters        map[string]uint64 `json:"counters,omitempty"`
	Breaker         string            `json:"breaker,omitempty"`
	// event "inject" (eva_context.go): what went into the message
	Items  int `json:"items,omitempty"`
	Tokens int `json:"tokens,omitempty"`
}

type evaInjectRow struct {
	ID   string `json:"id"`
	Len  int    `json:"len"`
	Head string `json:"head"`
}

func (e *evaShadowState) counters() map[string]uint64 {
	return map[string]uint64{"dropped_full": e.droppedFull.Load(), "skipped_breaker": e.skippedBreaker.Load(), "skipped_not_main": e.skippedNotMain.Load(), "write_errors": e.writeErrors.Load()}
}

func (e *evaShadowState) handle(ctx context.Context, o evaShadowOffer) {
	now := e.now()
	e.observeOffer(o)
	shift, every10, interval, terms := e.sessionGate(o, now)
	line := evaShadowLine{At: now.UTC().Format(time.RFC3339Nano), Event: "gate", Session: o.SessionID, Machine: o.MachineID, Seq: o.Seq, Source: o.Source,
		QueryLen: len(o.Query), FgInFlight: o.FgInFlight, QueueMs: now.Sub(o.At).Milliseconds(), Counters: e.counters(),
		Gate: map[string]bool{"anchor": o.Anchor, "shift": shift, "every10": every10, "short": o.Short, "nonuser": o.NonUser, "interval": interval}}
	line.Pass = !o.NonUser && !o.Short && (o.Anchor || shift || every10) && interval && !o.CleanRound
	if !line.Pass || !e.enabled.Load() {
		e.write(line)
		return
	}
	line.Event = "compile"
	actx, acancel := context.WithTimeout(ctx, e.taskTimeout())
	defer acancel()
	// authorization again, off the message path (settings, guest): a different answer drops the task
	if !e.authorize(actx, o) {
		line.Event, line.Reason = "skipped", "authorization_changed"
		e.write(line)
		return
	}
	if !e.breakerReady(actx) {
		line.Event, line.Reason, line.Breaker = "skipped", "breaker", "open"
		e.write(line)
		return
	}
	// foreground first: wait (bounded) until every known machine reported recently with no turn in flight and no start
	// in the last evaFgIdle; Eva's selector off → nothing to wait for (RRF only either way)
	waitStart := e.now()
	allowed := false
	if e.selOff.Load() {
		line.FgWhy = "selector_off"
	} else {
		maxWait := e.fgMaxWait
		if maxWait == 0 {
			maxWait = evaFgMaxWait
		}
		waitUntil := time.Now().Add(maxWait) // real time: the bound holds whatever e.now says
		for {
			idle, inFlight, why := e.foregroundIdle(e.now())
			line.FgInFlight, line.FgWhy = inFlight, why
			if idle {
				allowed = true
				break
			}
			if !time.Now().Before(waitUntil) {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(min(500*time.Millisecond, maxWait)):
			}
		}
	}
	line.FgWaitMs = e.now().Sub(waitStart).Milliseconds()
	line.SelectorAllowed = &allowed
	// the task deadline starts after the foreground wait
	cctx, ccancel := context.WithTimeout(ctx, e.taskTimeout())
	defer ccancel()
	if allowed {
		e.mu.Lock()
		e.cancelActive, e.cancelled = ccancel, false
		e.mu.Unlock()
	}
	started := e.now()
	status, body, err := e.post(cctx, o, allowed)
	line.E2EMs = e.now().Sub(started).Milliseconds()
	e.mu.Lock()
	byForeground := e.cancelled
	e.cancelActive, e.cancelled = nil, false
	e.mu.Unlock()
	e.noteCompiled(o, terms, now)
	switch {
	case byForeground:
		line.Cancelled, line.ErrorKind, line.ErrorClass = "foreground", "aborted", "cancelled"
	case ctx.Err() != nil:
		line.Cancelled, line.ErrorKind, line.ErrorClass = "shutdown", "aborted", "cancelled"
	case err != nil:
		line.ErrorKind, line.ErrorClass = classifyEvaTransport(cctx, err), "infra"
		e.trip()
	case status == http.StatusOK:
		var res struct {
			HotItems []struct {
				ItemID  string `json:"itemId"`
				Layer   string `json:"layer"`
				Content string `json:"content"`
			} `json:"hotItems"`
			Shadow json.RawMessage `json:"shadow"`
		}
		if json.Unmarshal(body, &res) != nil {
			line.ErrorKind, line.ErrorClass = "bad_output", "quality"
			break
		}
		line.Status, line.Shadow = status, res.Shadow
		for _, it := range res.HotItems {
			if it.Layer != "durable_memory" && it.Layer != "rules" {
				continue
			}
			head := it.Content
			if utf8.RuneCountInString(head) > 80 {
				head = string([]rune(head)[:80])
			}
			line.WouldInject = append(line.WouldInject, evaInjectRow{ID: it.ItemID, Len: len(it.Content), Head: head})
		}
		e.reset()
	default:
		line.Status = status
		var res struct {
			Error struct {
				Code  string `json:"code"`
				Class string `json:"class"`
			} `json:"error"`
			Shadow json.RawMessage `json:"shadow"`
		}
		_ = json.Unmarshal(body, &res)
		line.ErrorKind, line.ErrorClass, line.Shadow = res.Error.Code, res.Error.Class, res.Shadow
		if line.ErrorKind == "" {
			line.ErrorKind = fmt.Sprintf("http_%d", status)
		}
		// infra failures (and any 5xx/429 without a class) count toward the breaker; a selection result does not
		if line.ErrorClass == "infra" || (line.ErrorClass == "" && (status >= 500 || status == 429)) {
			e.trip()
		}
	}
	if o := e.openNano.Load(); o != 0 {
		line.Breaker = "closed_until:" + time.Unix(0, o).UTC().Format(time.RFC3339)
	}
	e.write(line)
}

func classifyEvaTransport(ctx context.Context, err error) string {
	switch {
	case errors.Is(err, errEvaTooLarge):
		return "bad_output:too_large"
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return "timeout"
		}
		return "unreachable"
	}
}

var errEvaTooLarge = errors.New("eva response over the read limit")

func (e *evaShadowState) post(ctx context.Context, o evaShadowOffer, selectorAllowed bool) (int, []byte, error) {
	base, _ := e.url.Load().(string)
	// x-deadline-ms: what Eva may spend on this compile (Eva caps it at its own coreDeadlineMs ≤ hub − 1 s)
	return e.postTo(ctx, base, o, selectorAllowed, 500*time.Millisecond)
}

func (e *evaShadowState) trip() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.fails++
	if e.fails >= evaShadowBreakerTrips {
		e.openNano.Store(e.now().Add(evaShadowBreakerOpen).UnixNano())
		e.fails = 0
	}
}

func (e *evaShadowState) reset() {
	e.mu.Lock()
	e.fails = 0
	e.mu.Unlock()
}

// breakerReady: traffic may flow; after the closed period it first asks Eva's /health whether the selector may run.
func (e *evaShadowState) breakerReady(ctx context.Context) bool {
	open := e.openNano.Load()
	if open == 0 {
		return true
	}
	if e.now().UnixNano() < open {
		return false
	}
	if h, err := e.health(ctx); err == nil && h.Status == "ok" && (h.SelectorRoute == nil || !h.SelectorRoute.CircuitOpen) {
		e.openNano.Store(0)
		return true
	}
	e.openNano.Store(e.now().Add(evaShadowBreakerOpen).UnixNano())
	return false
}

// write appends one line (≤ evaShadowLineMax: would_inject heads and the eva block are cut first), rotating at 64 MiB.
func (e *evaShadowState) write(line evaShadowLine) {
	e.logMu.Lock()
	defer e.logMu.Unlock()
	b, err := json.Marshal(line)
	if err == nil && len(b) > evaShadowLineMax {
		for i := range line.WouldInject {
			line.WouldInject[i].Head = ""
		}
		if b, err = json.Marshal(line); err == nil && len(b) > evaShadowLineMax {
			line.Shadow = nil
			b, err = json.Marshal(line)
		}
		if err == nil && len(b) > evaShadowLineMax {
			line.WouldInject = nil
			b, err = json.Marshal(line)
		}
	}
	if err != nil {
		e.writeErrors.Add(1)
		return
	}
	if fi, statErr := os.Stat(e.logPath); statErr == nil && fi.Size() >= evaShadowLogMax {
		_ = os.Remove(fmt.Sprintf("%s.%d", e.logPath, evaShadowLogKeep))
		for i := evaShadowLogKeep - 1; i >= 1; i-- {
			_ = os.Rename(fmt.Sprintf("%s.%d", e.logPath, i), fmt.Sprintf("%s.%d", e.logPath, i+1))
		}
		_ = os.Rename(e.logPath, e.logPath+".1")
	}
	f, err := os.OpenFile(e.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		e.writeErrors.Add(1)
		return
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		e.writeErrors.Add(1)
	}
	_ = f.Close()
}
