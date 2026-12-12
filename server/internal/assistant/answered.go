package assistant

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/cardanswer"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// answeredBody is the conversation's record of a task's card the user dealt with (feed kind "answered"): a line for
// the collapsed row, and every question with its answer in full for when the row is opened (#1231). Question and
// Answer stay one clipped line each: older apps draw only them, and older records have nothing else.
type answeredBody struct {
	Question string         `json:"question"`
	Answer   string         `json:"answer"`
	Items    []answeredItem `json:"items,omitempty"`
	// By is "assistant" when the assistant answered for the user (delegate.go), with Reason; Answer says so too, for
	// the apps that draw only it.
	By     string `json:"by,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// answeredItem is one question of a card and what the user answered, newlines kept. Answer is empty when there is
// nothing to say beyond the summary (a dismissed card's questions say "ignored" themselves).
type answeredItem struct {
	Question string `json:"question"`
	Answer   string `json:"answer,omitempty"`
}

const (
	answeredTextMax  = 4000  // one question or answer
	answeredTotalMax = 12000 // all of a record's items together
	answeredItemsMax = 20
)

// taskAnswered: the user dealt with a card of one of the task's agents; the conversation keeps a record of it.
func (s *Service) taskAnswered(ctx context.Context, ix proto.Interaction, r proto.Resolution, status string) {
	t, ok := s.taskOf(ctx, ix.MachineID, ix.SessionID)
	if !ok || status == "failed" {
		return
	}
	l := s.lang(ctx) // the record stays in the language the user had when they answered
	body := answeredBody{Question: cardanswer.Question(l, ix), Answer: cardanswer.Answer(l, ix, r), Items: answeredItems(l, ix, r)}
	if r.AnsweredBy == proto.AnsweredByAssistant {
		body.By, body.Reason = r.AnsweredBy, r.Reason
		if r.Reason != "" {
			body.Answer = clip(cardanswer.Text(l, "by_assistant_because", i18n.Args{"answer": body.Answer, "reason": oneLine(r.Reason)}), cardanswer.LineMax)
		} else {
			body.Answer = clip(cardanswer.Text(l, "by_assistant", i18n.Args{"answer": body.Answer}), cardanswer.LineMax)
		}
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := s.appendFeed(cctx, t.Origin, feedAnswered, t.ID, body); err != nil {
		s.logf("task %s: answered: %v", t.ID, err)
	}
}

// questionAnswers pairs a question card's questions with the answers, in the card's order (proto.QuestionAnswers).
func questionAnswers(ix proto.Interaction, r proto.Resolution) []answeredItem {
	var out []answeredItem
	for _, qa := range proto.QuestionAnswers(ix, r) {
		out = append(out, answeredItem{Question: qa.Question, Answer: qa.Answer})
	}
	return out
}

// answeredItems is the record in full: each question with its answer, newlines kept, within the length limits.
func answeredItems(l i18n.Lang, ix proto.Interaction, r proto.Resolution) []answeredItem {
	var items []answeredItem
	switch {
	case len(ix.Questions) > 0 || len(r.Answers) > 0:
		answers := questionAnswers(ix, r)
		got := map[string]string{}
		for _, a := range answers {
			got[a.Question] = a.Answer
		}
		for _, q := range ix.Questions {
			a, ok := got[q.Question]
			switch {
			case r.Dismiss:
				a = cardanswer.Text(l, "dismissed")
			case !ok:
				a = cardanswer.Text(l, "not_answered")
			}
			items = append(items, answeredItem{Question: q.Question, Answer: a})
		}
		for _, a := range answers[min(len(answers), countAnswered(ix, got)):] {
			items = append(items, a) // answers to questions the card does not list
		}
	case ix.Kind == proto.IxPlan:
		q := cardanswer.Text(l, "approve_plan")
		if p := strings.TrimSpace(ix.Plan); p != "" {
			q = cardanswer.Text(l, "approve_this_plan", i18n.Args{"plan": p})
		}
		items = append(items, answeredItem{Question: q, Answer: cardanswer.DecisionAnswer(l, ix, r)})
	case ix.Kind == proto.IxScreen:
		items = append(items, answeredItem{Question: cardanswer.ScreenQuestion(l, ix), Answer: cardanswer.ScreenAnswerText(l, ix, r)})
	case ix.Kind == proto.IxElicitation:
		items = append(items, answeredItem{Question: cardanswer.ElicitationQuestion(l, ix), Answer: cardanswer.ElicitationAnswer(l, ix, r)})
	default: // a permission, or anything else a card asks
		items = append(items, answeredItem{Question: cardanswer.PermissionQuestion(l, ix), Answer: cardanswer.DecisionAnswer(l, ix, r)})
	}
	return fitAnswered(items)
}

// countAnswered is how many of the card's own questions have an answer (they come first in questionAnswers).
func countAnswered(ix proto.Interaction, got map[string]string) int {
	n := 0
	for _, q := range ix.Questions {
		if _, ok := got[q.Question]; ok {
			n++
		}
	}
	return n
}

// fitAnswered keeps a record within its limits: each text clipped, the items stopping where the total runs out.
func fitAnswered(items []answeredItem) []answeredItem {
	left := answeredTotalMax
	var out []answeredItem
	for _, it := range items {
		if left <= 0 || len(out) == answeredItemsMax {
			break
		}
		q := clip(strings.TrimSpace(it.Question), min(answeredTextMax, left))
		left -= utf8.RuneCountInString(q)
		a := clip(strings.TrimSpace(it.Answer), max(0, min(answeredTextMax, left)))
		if a == "…" {
			a = ""
		}
		left -= utf8.RuneCountInString(a)
		out = append(out, answeredItem{Question: q, Answer: a})
	}
	return out
}
