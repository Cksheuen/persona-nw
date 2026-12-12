package notifygate

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The card sources and run lead the tests hand to New, as the root hands card_layers.go's and fleet_push.go's.
const (
	testScheduledCard  = "test_scheduled"
	testOwnerAskedCard = "test_owner_asked"
	testRunLead        = 30 * time.Second
)

// fakeHost is the gate's Host for its tests: the platform's fake base, a schedule on no store, and what the root
// answers set field by field.
type fakeHost struct {
	*platformtest.FakeBase
	sched *schedule.Component

	mu            sync.Mutex
	pushCaps      map[string]string // session -> its track's push_cap
	attention     assistantwire.Attention
	inbox         map[string]bool // session -> opened for the Inbox's AI twin
	originsUnread bool
	main          string
	supervisor    string
	watching      map[string]bool   // session -> running an owner-created external watch's wake
	taskOrigins   map[string]string // session -> the task it was opened for
	consumed      map[string]bool   // owner quote tokens used up
}

var _ Host = (*fakeHost)(nil)

func newFakeHost(t *testing.T) *fakeHost {
	return &fakeHost{
		FakeBase:    platformtest.NewBase(t),
		sched:       schedule.New(scheduleOnly{}),
		pushCaps:    map[string]string{},
		inbox:       map[string]bool{},
		watching:    map[string]bool{},
		taskOrigins: map[string]string{},
		consumed:    map[string]bool{},
	}
}

func (h *fakeHost) gate() *Component {
	return New(h, testScheduledCard, testOwnerAskedCard, testRunLead)
}

func (h *fakeHost) AnyTrackCapped(context.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.pushCaps) > 0
}

func (h *fakeHost) AttentionNow(context.Context) assistantwire.Attention {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.attention
}

// CappedLevel holds a notify push to its track's cap as the root's rule (track_attention.go) does: a level ("" is P1)
// louder than a P1 or P2 cap becomes the cap; no cap, or a P0 one, keeps it.
func (h *fakeHost) CappedLevel(kind, level, limit string) string {
	quiet := map[string]int{assistantwire.LevelP1: 1, assistantwire.LevelP2: 2}
	implied := level
	if implied == "" {
		implied = assistantwire.LevelP1
	}
	if kind != assistantwire.NotifyPush || quiet[limit] == 0 || quiet[implied] >= quiet[limit] {
		return level
	}
	return limit
}

func (h *fakeHost) InboxOrigin(_ context.Context, _, id string) (inbox, known bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.inbox[id], !h.originsUnread
}

func (h *fakeHost) IsMain(_ context.Context, id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return id != "" && id == h.main
}

func (h *fakeHost) MainAndSupervisor(context.Context) (main, supervisor string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.main, h.supervisor
}

func (h *fakeHost) OwnerSubscribedExternalWatch(_ context.Context, _, session string, _ time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.watching[session]
}

func (h *fakeHost) QuoteConsumed(_ context.Context, token string, _ time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.consumed[token]
}

func (h *fakeHost) consume(token string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.consumed[token] = true
}

func (h *fakeHost) Schedule() *schedule.Component { return h.sched }

func (h *fakeHost) TaskOrigin(_, session string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.taskOrigins[session]
}

func (h *fakeHost) TrackPushCap(_ context.Context, sid string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pushCaps[sid]
}

// scheduleOnly is the schedule's Host for the gate's tests: no store, so the schedule reads as its default routines,
// which a test replaces. The gate reads only the schedule's tasks, live rounds and runs; any other method the embedded
// nil Host would answer panics.
type scheduleOnly struct{ schedule.Host }

func (scheduleOnly) Store() platform.Store { return nil }

func (scheduleOnly) Lang(context.Context) i18n.Lang { return i18n.En }

// setTasks replaces the schedule's tasks and runs.
func (h *fakeHost) setTasks(t *testing.T, tasks []schedule.Task, runs []schedule.ScheduleRun) {
	t.Helper()
	sc, err := h.sched.LockedSchedule(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sc.Tasks, sc.Runs = tasks, runs
	sc.Mu.Unlock()
}
