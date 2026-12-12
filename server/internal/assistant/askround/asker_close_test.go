package askround

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func TestIrreversible(t *testing.T) {
	past := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name     string
		deadline time.Time
		revers   bool
		source   string
		want     bool
	}{
		{"no deadline, no source", time.Time{}, false, "", false},
		{"a reversible deadline", past, true, "", false},
		{"an irreversible deadline", past, false, "", true},
		{"a zero deadline with the irreversible card source", time.Time{}, false, "decision_irreversible", true},
		{"a zero deadline with the money source", time.Time{}, false, "plan_money", true},
		{"a zero deadline with the outward source", time.Time{}, false, "decision_outward", true},
		{"another source", time.Time{}, false, "notify_scheduled", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Irreversible(tc.deadline, tc.revers, tc.source); got != tc.want {
				t.Fatalf("Irreversible = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestAskerToJudge(t *testing.T) {
	if got := AskerToJudge("s1", time.Time{}); got != "s1" {
		t.Fatalf("open question's judge = %q, want s1", got)
	}
	if got := AskerToJudge("s1", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)); got != "" {
		t.Fatalf("asker-closed question's judge = %q, want none", got)
	}
}

func TestPlanAskerClose(t *testing.T) {
	manual := db.TodoDecisionRow{ID: "dec_1", Source: db.DecisionManual, Question: "Reply?", Choice: "Later"}
	thread := db.TodoDecisionRow{ID: "dec_2", Source: db.DecisionThread}
	zero := time.Time{}
	some := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                                      string
		machine, self, askerMachine, askerSession string
		answeredAt, droppedAt, askerClosedAt      time.Time
		decisions                                 []db.TodoDecisionRow
		wantClose                                 bool
		wantDecision                              string
	}{
		{"the asker, open, nothing decided", "m", "s1", "m", "s1", zero, zero, zero, nil, true, ""},
		{"not this conversation", "m", "s2", "m", "s1", zero, zero, zero, nil, false, ""},
		{"another machine, same id", "m2", "s1", "m", "s1", zero, zero, zero, nil, false, ""},
		{"answered already", "m", "s1", "m", "s1", some, zero, zero, nil, false, ""},
		{"dropped already", "m", "s1", "m", "s1", zero, some, zero, nil, false, ""},
		{"the asker closed it before", "m", "s1", "m", "s1", zero, zero, some, nil, false, ""},
		{"an empty self is nobody", "m", "", "m", "s1", zero, zero, zero, nil, false, ""},
		{"the owner's decision is waiting", "m", "s1", "m", "s1", zero, zero, zero, []db.TodoDecisionRow{manual}, false, "dec_1"},
		{"a topic reply is not the manual one", "m", "s1", "m", "s1", zero, zero, zero, []db.TodoDecisionRow{thread}, true, ""},
		{"the latest manual decision wins", "m", "s1", "m", "s1", zero, zero, zero,
			[]db.TodoDecisionRow{manual, {ID: "dec_3", Source: db.DecisionManual}}, false, "dec_3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			close, decide := PlanAskerClose(tc.machine, tc.self, tc.askerMachine, tc.askerSession,
				tc.answeredAt, tc.droppedAt, tc.askerClosedAt, tc.decisions)
			if close != tc.wantClose {
				t.Fatalf("Close = %t, want %t", close, tc.wantClose)
			}
			got := ""
			if decide != nil {
				got = decide.ID
			}
			if got != tc.wantDecision {
				t.Fatalf("decision = %q, want %q", got, tc.wantDecision)
			}
		})
	}
}

func TestCloseMark(t *testing.T) {
	ctx, m := WithCloseMark(t.Context(), "todo_ask_1")
	if m.Closed() {
		t.Fatal("a fresh mark is closed")
	}
	if !MarkClosedIfMatch(ctx, "todo_ask_1") {
		t.Fatal("the mark's own id did not match")
	}
	if !m.Closed() {
		t.Fatal("the mark did not record the close")
	}
	if MarkClosedIfMatch(ctx, "todo_ask_2") {
		t.Fatal("another to-do's mark matched")
	}
	if CloseMarkFrom(t.Context(), "todo_ask_1") != nil {
		t.Fatal("a context without a mark reported one")
	}
}

func TestAskCloseNote(t *testing.T) {
	if AskCloseNote(true) != AskerDecisionNote || AskCloseNote(false) != AskerCloseNote {
		t.Fatal("the notes are swapped")
	}
}
