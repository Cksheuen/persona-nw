package evawatch

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

// Loop timing per spec: first run after one minute, then every five minutes.
const (
	FirstDelay = time.Minute
	Interval   = 5 * time.Minute
	// fetchFailLogEvery throttles "eva unreachable" logs to once an hour.
	fetchFailLogEvery = time.Hour
)

// Sender delivers one coalesced push. The assistant root adapts it to
// Service.pushResult; tests supply a fake.
type Sender func(ctx context.Context, p Push) error

// Push is one ready-to-send notification intent.
type Push struct {
	id      string
	title   string
	body    string
	level   string
	notices []Notice
	at      time.Time
}

// ID is the stable collapse/dedup id.
func (p Push) ID() string { return p.id }

// Title is the push title ("eva").
func (p Push) Title() string { return p.title }

// Body is the localized Chinese-line(s) body.
func (p Push) Body() string { return p.body }

// Level is the P1 level.
func (p Push) Level() string { return p.level }

// At is the group's oldest event time.
func (p Push) At() time.Time { return p.at }

// options are unexported: an exported Config struct with exported fields would
// add an app-exported-record to this zero-baseline package.
type options struct {
	baseURL     string
	baseURLFunc func(context.Context) string
	principal   string
	store       SettingStore
	storeFunc   func() SettingStore
	sender      Sender
	lang        func(context.Context) i18n.Lang
	now         func() time.Time
	logf        func(string, ...any)
	firstDelay  time.Duration
	interval    time.Duration
	httpClient  *http.Client
}

// Option configures a Watch.
type Option func(*options)

// WithBaseURL sets the loopback eva base URL.
func WithBaseURL(raw string) Option {
	return func(o *options) { o.baseURL = raw }
}

// WithBaseURLFunc resolves the URL per tick (the assistant reads its setting
// each time, so a settings change needs no restart).
func WithBaseURLFunc(f func(context.Context) string) Option {
	return func(o *options) { o.baseURLFunc = f }
}

// WithPrincipal sets the eva principal id.
func WithPrincipal(p string) Option {
	return func(o *options) { o.principal = p }
}

// WithStore sets the durable receipt store.
func WithStore(st SettingStore) Option {
	return func(o *options) { o.store = st }
}

// WithStoreFunc resolves the store per tick (the Service's store accessor may
// be installed after construction).
func WithStoreFunc(f func() SettingStore) Option {
	return func(o *options) { o.storeFunc = f }
}

// WithSender sets the push delivery function.
func WithSender(s Sender) Option {
	return func(o *options) { o.sender = s }
}

// WithLang sets the language provider for rendered bodies.
func WithLang(f func(context.Context) i18n.Lang) Option {
	return func(o *options) { o.lang = f }
}

// WithClock overrides the clock (tests).
func WithClock(now func() time.Time) Option {
	return func(o *options) { o.now = now }
}

// WithLogger sets the throttled failure logger.
func WithLogger(logf func(string, ...any)) Option {
	return func(o *options) { o.logf = logf }
}

// WithTiming overrides the first delay and interval (tests).
func WithTiming(firstDelay, interval time.Duration) Option {
	return func(o *options) { o.firstDelay, o.interval = firstDelay, interval }
}

// WithHTTPClient overrides the eva HTTP client (tests use an httptest server).
func WithHTTPClient(h *http.Client) Option {
	return func(o *options) { o.httpClient = h }
}

// Watch owns the gate and the loop configuration.
type Watch struct {
	opts options
	gate *Gate

	// needLoad gates the per-tick reload from the store. It is true for the
	// first tick (the start load) and again after a successful Save, when the
	// store and memory agree. A failed Save leaves it false so the next tick
	// keeps the in-memory book instead of clobbering it with the stale store.
	needLoad bool

	logMu       sync.Mutex
	lastFailLog time.Time
}

// New builds a Watch. The URL is validated on each fetch, so construction does
// not fail on a temporarily empty setting.
func New(opts ...Option) *Watch {
	o := options{
		now:        time.Now,
		logf:       func(string, ...any) {},
		firstDelay: FirstDelay,
		interval:   Interval,
	}
	for _, fn := range opts {
		fn(&o)
	}
	if o.now == nil {
		o.now = time.Now
	}
	if o.logf == nil {
		o.logf = func(string, ...any) {}
	}
	if o.firstDelay <= 0 {
		o.firstDelay = FirstDelay
	}
	if o.interval <= 0 {
		o.interval = Interval
	}
	return &Watch{opts: o, gate: NewGate(o.now), needLoad: true}
}

func (w *Watch) baseURL(ctx context.Context) string {
	if w.opts.baseURLFunc != nil {
		return w.opts.baseURLFunc(ctx)
	}
	return w.opts.baseURL
}

func (w *Watch) store() SettingStore {
	if w.opts.storeFunc != nil {
		return w.opts.storeFunc()
	}
	return w.opts.store
}

func (w *Watch) language(ctx context.Context) i18n.Lang {
	if w.opts.lang != nil {
		return w.opts.lang(ctx)
	}
	return i18n.ZhHans
}

// Report summarizes one tick for tests and logs. All fields are unexported so
// the type adds no app-exported-record finding to the new package.
type Report struct {
	tasks      int
	notices    int
	pushed     int
	suppressed int
}

// Tasks is the number of task rows fetched.
func (r Report) Tasks() int { return r.tasks }

// Notices is the number of derived notices.
func (r Report) Notices() int { return r.notices }

// Pushed is the number of groups delivered.
func (r Report) Pushed() int { return r.pushed }

// Suppressed is the number of groups dropped by the caps.
func (r Report) Suppressed() int { return r.suppressed }

// Tick fetches tasks, derives notices, and pushes the high ones through the
// gate. A fetch error is returned without pushing anything about eva itself.
func (w *Watch) Tick(ctx context.Context, l i18n.Lang) (Report, error) {
	now := w.opts.now()
	base := w.baseURL(ctx)
	client, err := NewClient(base, w.opts.principal)
	if err != nil {
		return Report{}, err
	}
	if w.opts.httpClient != nil {
		client.http = w.opts.httpClient
	}
	// s3-18 low #1: fetch a 7 d window even though the rules cut at 24 h.
	// The core filters `since` on the task's last_activity_at, so a run stuck
	// running on a quiet task (no other op for >24 h) must still be returned;
	// the rules' MaxAge cut keeps the backlog bounded.
	tasks, err := client.FetchTasks(ctx, now.Add(-TaskFetchWindow))
	if err != nil {
		return Report{}, err
	}
	notices := Notices(tasks, now)
	highs := make([]Notice, 0, len(notices))
	for _, n := range notices {
		if n.High() {
			highs = append(highs, n)
		}
	}
	st := w.store()
	if w.needLoad {
		if err := w.gate.Load(ctx, st); err != nil {
			w.opts.logf("eva watch: load gate: %v", err)
			// Fail closed: planning against an empty book would re-push
			// every unsettled (and even previously settled) notice, and the
			// Save below would overwrite the durable receipts with the
			// empty-derived book. Return before Plan/push/Save and keep
			// needLoad set so the next tick retries the load.
			return Report{}, err
		}
		w.needLoad = false
	}
	pushGroups, dropped := w.gate.Plan(highs, now)
	rep := Report{tasks: len(tasks), notices: len(notices)}
	deliveriesComplete := w.opts.sender != nil
	for _, g := range pushGroups {
		body := RenderGroup(l, g)
		p := Push{id: g.ID(), title: PushTitle, body: body, level: PushLevelP1, notices: g.Notices(), at: g.At()}
		if w.opts.sender == nil {
			// No sender configured: settle nothing so a later wiring can send.
			deliveriesComplete = false
			continue
		}
		if err := w.opts.sender(ctx, p); err != nil {
			// Delivery failed: leave the ids unsettled for the next tick.
			deliveriesComplete = false
			continue
		}
		w.gate.CommitPushed(g, now)
		rep.pushed++
	}
	if deliveriesComplete {
		// Decide suppression against the committed push times, not Plan's
		// provisional cap snapshot. When any delivery failed (or no sender is
		// wired) the tick settles nothing as suppressed: the failed pushes
		// left cap headroom and must be retried together with the dropped
		// groups next tick.
		stillDropped := w.gate.SuppressibleAfterDelivery(dropped, now)
		w.gate.CommitSuppressed(stillDropped, now)
		rep.suppressed = len(stillDropped)
	}
	if err := w.gate.Save(ctx, st); err != nil {
		w.opts.logf("eva watch: save gate: %v", err)
		// Save failed: the store still holds the old book. Keep the in-memory
		// one and skip the reload next tick, otherwise the stale store would
		// undo the receipts and re-push the same group.
		w.needLoad = false
	} else {
		// Memory and store agree; the next tick may reload.
		w.needLoad = true
	}
	return rep, nil
}

// Run is the background loop: first tick after FirstDelay, then every Interval.
func (w *Watch) Run(ctx context.Context) {
	timer := time.NewTimer(w.opts.firstDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
	}
	w.runOnce(ctx)
	ticker := time.NewTicker(w.opts.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.runOnce(ctx)
		}
	}
}

func (w *Watch) runOnce(ctx context.Context) {
	_, err := w.Tick(ctx, w.language(ctx))
	if err != nil {
		now := w.opts.now()
		w.logMu.Lock()
		shouldLog := w.lastFailLog.IsZero() || now.Sub(w.lastFailLog) >= fetchFailLogEvery
		if shouldLog {
			w.lastFailLog = now
		}
		w.logMu.Unlock()
		if shouldLog {
			w.opts.logf("eva watch: fetch failed; eva notices off: %v", err)
		}
	}
}

// BriefLines builds the briefing section for [since, now]: task lines capped
// at five plus the digest summary/examples. Any fetch failure omits the part
// it belongs to; the whole result is nil when nothing is sayable.
func (w *Watch) BriefLines(ctx context.Context, l i18n.Lang, since, now time.Time) []string {
	if now.IsZero() {
		now = w.opts.now()
	}
	if since.IsZero() || since.After(now) {
		since = now.Add(-MaxAgeDefault)
	}
	base := w.baseURL(ctx)
	client, err := NewClient(base, w.opts.principal)
	if err != nil {
		return nil
	}
	if w.opts.httpClient != nil {
		client.http = w.opts.httpClient
	}
	var lines []string
	if tasks, err := client.FetchTasks(ctx, since); err == nil {
		cfg := rulesConfig{Now: now, StallMin: StallMinDefault, NoReportMin: NoReportMinDefault,
			MaxAge: now.Sub(since), IncludeRunning: true}
		notices := derive(tasks, cfg)
		lines = append(lines, briefTaskLines(l, notices, now)...)
	}
	if digest, err := client.FetchDigest(ctx, since); err == nil {
		lines = append(lines, digestLines(l, digest)...)
	}
	return lines
}
