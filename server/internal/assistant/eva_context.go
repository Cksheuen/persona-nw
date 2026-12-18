package assistant

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/evawatch"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Eva in the main chat (Eva × Persona Phase 1, the user's visible switch). Assistant setting eva_mode is "on" or "off"
// (nil, "", and the retired "shadow" all read as off: nothing about Eva runs that the user cannot see). The web shows
// the switch next to the model pill of the main conversation's composer and writes it through PUT /api/v1/assistant.
//
// On: each user message to the main conversation asks Eva (loopback only, eva_url or evaDefaultURL) for an
// external_agent compile, RRF only (x-selector-allowed: 0, and Eva's own selector stays off: no model calls), with a
// hard deadline of evaInjectDeadline, started in parallel with the rest of Context. What comes back within the deadline
// is rendered into a separate bare <persona-context> block (ContextResult.Eva; the node puts it after the snapshot) of at
// most evaInjectBudgetTokens, each line with its as-of date and its Eva item id, under a one-line framing that it is
// background memory which may be outdated and that the conversation wins. Its first line carries the count and the
// token estimate, which the transcript reader turns into Item.Eva so the reply shows "eva · N".
// Off, a timeout, an error or an open breaker: no block, the turn goes on unchanged (fail-open); each outcome is one
// telemetry line in $PERSONA_HOME/eva-shadow.jsonl (event "inject"), written off the message path.
//
// The compile uses Eva's deliveryMode "shadow": that is Eva's no-write compile (its store is frozen read-only; a normal
// compile would write ledgers). Privacy: purpose external_agent makes Eva drop private memories; nothing leaves loopback.

const (
	evaModeOn  = "on"
	evaModeOff = "off"
	// evaDefaultURL is the local core-service when the settings name none.
	evaDefaultURL = "http://127.0.0.1:8787"
	// evaInjectBudgetTokens caps the block (framing included), by evaTokens' estimate.
	evaInjectBudgetTokens = 1500
	// evaInjectLineRunes caps one memory line.
	evaInjectLineRunes = 600
)

// evaInjectDeadline is the whole compile's budget on the message path (a var: tests shorten it).
var evaInjectDeadline = 800 * time.Millisecond

// evaRenderHook runs after the HTTP answer, before decode's result is rendered (tests: a slow render).
var evaRenderHook func()

// evaModeOf is the mode in effect: defaults to "on" when unset (nil or "");
// explicit "off" or the retired "shadow" disables Eva calls.
func evaModeOf(v Settings) string {
	if v.EvaMode == nil || strings.TrimSpace(*v.EvaMode) == "" {
		return evaModeOn
	}
	if *v.EvaMode == evaModeOn {
		return evaModeOn
	}
	return evaModeOff
}

// evaURLOf is the loopback base URL injection uses ("" when the stored one is not a loopback URL).
func evaURLOf(v Settings) string {
	base, err := evawatch.LoopbackURL(cmp.Or(strings.TrimSpace(derefString(v.EvaURL)), evaDefaultURL))
	if err != nil {
		return ""
	}
	return base
}

// evaInjection is one message's injection in flight: started at the top of Context, collected at its end.
type evaInjection struct {
	done     chan evaInjected
	cancel   context.CancelFunc
	deadline time.Time // the whole injection's end: HTTP, decode and render; wait never waits past it
}

// evaInjected is what Context adds: the block's body ("" for none) and what it holds.
type evaInjected struct {
	Body          string
	Items, Tokens int
}

// evaInjectStart starts the compile for a main-conversation user message when eva is on; nil when nothing is to run.
// Only cheap checks here; the HTTP call runs in its own goroutine under evaInjectDeadline.
func (s *Service) evaInjectStart(ctx context.Context, p ContextParams, cleanRound, background bool) *evaInjection {
	if p.Query == "" || cleanRound || background || (p.Source != "" && p.Source != "user") {
		return nil
	}
	v := s.settings(ctx)
	if evaModeOf(v) != evaModeOn || !s.isMain(ctx, p.SessionID) || !s.ownersPersonal(ctx, p.MachineID, p.SessionID) {
		return nil
	}
	e := &s.evaShadow
	e.initOnce.Do(s.evaShadowInit)
	line := evaShadowLine{At: time.Now().UTC().Format(time.RFC3339Nano), Event: "inject", Session: p.SessionID, Machine: p.MachineID, Seq: p.Seq,
		Source: cmp.Or(p.Source, "unknown"), QueryLen: len(p.Query)}
	base := evaURLOf(v)
	if base == "" {
		line.Reason = "bad_url"
		go e.write(line)
		return nil
	}
	if !e.injectBreakerReady() {
		e.skippedBreaker.Add(1)
		line.Reason, line.Breaker = "breaker", "open"
		go e.write(line)
		return nil
	}
	// the deadline holds from here, whatever the parent ctx does; a Context that returns early cancels it
	deadline := time.Now().Add(evaInjectDeadline)
	cctx, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
	in := &evaInjection{done: make(chan evaInjected, 1), cancel: cancel, deadline: deadline}
	q := p.Query
	if len(q) > evaShadowQueryMax {
		q = q[:evaShadowQueryMax]
		for len(q) > 0 && !utf8.ValidString(q) {
			q = q[:len(q)-1]
		}
	}
	o := evaShadowOffer{SessionID: p.SessionID, MachineID: p.MachineID, Cwd: p.Cwd, Query: q, Source: line.Source, Seq: p.Seq, At: time.Now()}
	go func() {
		defer cancel()
		started := time.Now()
		status, body, err := e.postTo(cctx, base, o, false, 50*time.Millisecond)
		line.E2EMs = time.Since(started).Milliseconds()
		var out evaInjected
		switch {
		case err != nil:
			line.ErrorKind, line.ErrorClass = classifyEvaTransport(cctx, err), "infra"
			if cctx.Err() != context.Canceled { // stopped by Context itself (stop): not Eva's fault
				e.trip()
			}
		case status == http.StatusOK:
			var res evaCompileResult
			if json.Unmarshal(body, &res) != nil {
				line.ErrorKind, line.ErrorClass = "bad_output", "quality"
				break
			}
			line.Status = status
			if evaRenderHook != nil {
				evaRenderHook()
			}
			out = renderEvaInjection(res.HotItems, evaInjectBudgetTokens)
			for _, it := range res.HotItems {
				line.WouldInject = append(line.WouldInject, evaInjectRow{ID: it.ItemID, Len: len(it.Content)})
			}
			e.reset()
			e.openNano.Store(0)
		default:
			line.Status = status
			var res struct {
				Error struct {
					Code  string `json:"code"`
					Class string `json:"class"`
				} `json:"error"`
			}
			_ = json.Unmarshal(body, &res)
			line.ErrorKind, line.ErrorClass = cmp.Or(res.Error.Code, fmt.Sprintf("http_%d", status)), res.Error.Class
			if line.ErrorClass == "infra" || (line.ErrorClass == "" && (status >= 500 || status == 429)) {
				e.trip()
			}
		}
		if out.Body != "" && time.Now().After(deadline) { // decoded and rendered too late: the message went on without it
			line.Reason, out = "late", evaInjected{}
		}
		line.Items, line.Tokens = out.Items, out.Tokens
		if o := e.openNano.Load(); o != 0 {
			line.Breaker = "closed_until:" + time.Unix(0, o).UTC().Format(time.RFC3339)
		}
		in.done <- out
		e.write(line) // after the answer is handed over: the message never waits on the log
	}()
	return in
}

// wait is the injection's result if it is in by the injection's deadline (HTTP, decode and render all count), else
// nothing: it never waits past the deadline, and a later result is dropped. A nil or failed injection is the zero value.
func (in *evaInjection) wait() evaInjected {
	if in == nil {
		return evaInjected{}
	}
	t := time.NewTimer(max(time.Until(in.deadline), 0))
	defer t.Stop()
	select {
	case out := <-in.done:
		if time.Now().After(in.deadline) {
			return evaInjected{}
		}
		return out
	case <-t.C:
		// not cancelled here: the call ends on its own deadline (now), so a timeout still counts toward the breaker
		return evaInjected{}
	}
}

// stop gives the injection up (Context answered without the main snapshot).
func (in *evaInjection) stop() {
	if in != nil {
		in.cancel()
	}
}

// injectBreakerReady: the shadow's breaker (trip/reset/openNano, eva_shadow.go) without its /health probe, which the
// message path cannot wait on. Closed for traffic until openNano; then one message is let through as the probe (the
// next ones see the breaker closed again until it answers): success opens it, failure trips it again.
func (e *evaShadowState) injectBreakerReady() bool {
	open := e.openNano.Load()
	if open == 0 {
		return true
	}
	now := e.now()
	if now.UnixNano() < open {
		return false
	}
	return e.openNano.CompareAndSwap(open, now.Add(evaShadowBreakerOpen).UnixNano())
}

type evaCompileResult struct {
	HotItems []evaHotItem `json:"hotItems"`
}

type evaHotItem struct {
	ItemID  string `json:"itemId"`
	Layer   string `json:"layer"`
	Content string `json:"content"`
	// SourceRefs: one memory id per "- " line, in order, for an item that holds several (Eva's standing rules)
	SourceRefs []string `json:"sourceRefs,omitempty"`
}

// evaDatedLine is one memory line as Eva renders it: "- [2026-11-20] text (kind; confidence 0.90)".
var evaDatedLine = regexp.MustCompile(`^-\s*\[(\d{4}-\d{2}-\d{2})\]\s*(.+)$`)

// evaListLine is an undated list line ("- text"): one standing rule each in Eva's standing-rules item.
var evaListLine = regexp.MustCompile(`^-\s+(.+)$`)

// evaFraming is the block's one line of framing, right after the marker (transcript.EvaMarker); the transcript reader
// reads the marker only when this line follows it exactly (transcript/eva.go).
const evaFraming = transcript.EvaFraming

// evaEntry is one line of the block: its as-of date ("standing" for a standing rule), source ref and text.
type evaEntry struct{ asOf, ref, text string }

// evaEntries splits one of Eva's items into lines: its dated memory lines; else its "- " lines (a standing-rules item:
// each rule with its own ref from SourceRefs when they match one to one); else the whole content.
func evaEntries(it evaHotItem) []evaEntry {
	var dated []evaEntry
	var listed []string
	for _, raw := range strings.Split(it.Content, "\n") {
		line := strings.TrimSpace(raw)
		if m := evaDatedLine.FindStringSubmatch(line); m != nil {
			dated = append(dated, evaEntry{m[1], it.ItemID, m[2]})
		} else if m := evaListLine.FindStringSubmatch(line); m != nil {
			listed = append(listed, m[1])
		}
	}
	if len(dated) > 0 {
		return dated
	}
	asOf := "unknown"
	if strings.HasPrefix(it.ItemID, "standing_rules:") {
		asOf = "standing"
	}
	var out []evaEntry
	for i, text := range listed {
		ref := it.ItemID
		if len(it.SourceRefs) == len(listed) && it.SourceRefs[i] != "" {
			ref = it.SourceRefs[i]
		}
		out = append(out, evaEntry{asOf, ref, text})
	}
	if len(out) == 0 && strings.TrimSpace(it.Content) != "" {
		out = append(out, evaEntry{asOf, it.ItemID, it.Content})
	}
	return out
}

// renderEvaInjection renders Eva's memory items into the block's body within budget tokens: the marker line, the
// framing, then one line per memory "- [as of DATE · REF] text" (a standing rule: "as of standing", its own memory id).
// Eva's own preamble (an item's lines that are not memory lines) is dropped: the framing says it. Items other than
// durable memory and rules are left out.
func renderEvaInjection(items []evaHotItem, budget int) evaInjected {
	var lines []string
	used := evaTokens(evaFraming) + evaTokens(transcript.EvaMarker(99, 9999))
	seen := map[string]bool{}
	for _, it := range items {
		if it.Layer != "durable_memory" && it.Layer != "rules" {
			continue
		}
		for _, en := range evaEntries(it) {
			text := oneLine(prompts.ContextBody(en.text))
			if utf8.RuneCountInString(text) > evaInjectLineRunes {
				text = string([]rune(text)[:evaInjectLineRunes]) + "…"
			}
			if text == "" || seen[text] {
				continue
			}
			ref := prompts.ContextBody(oneLine(en.ref))
			line := fmt.Sprintf("- [as of %s · %s] %s", en.asOf, cmp.Or(ref, "eva"), text)
			cost := evaTokens(line)
			if used+cost > budget {
				continue
			}
			seen[text] = true
			used += cost
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return evaInjected{}
	}
	body := transcript.EvaMarker(len(lines), used) + "\n" + evaFraming + "\n" + strings.Join(lines, "\n")
	return evaInjected{Body: body, Items: len(lines), Tokens: used}
}

// evaTokens estimates tokens without a tokenizer: a CJK character is about one, other text about four bytes each.
func evaTokens(s string) int {
	cjk, other := 0, 0
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			cjk++
		} else {
			other += utf8.RuneLen(r)
		}
	}
	return cjk + (other+3)/4
}

// postTo asks Eva at base for one compile (the shadow worker's post and injection alike): purpose external_agent, Eva's
// no-write "shadow" delivery, the frozen store's principal, the read limit. x-deadline-ms is what is left of ctx's
// deadline less margin (Eva gives up then too); selectorAllowed false asks for RRF only.
func (e *evaShadowState) postTo(ctx context.Context, base string, o evaShadowOffer, selectorAllowed bool, margin time.Duration) (int, []byte, error) {
	project := ""
	if o.Cwd != "" {
		project = filepath.Base(o.Cwd)
	}
	reqBody, _ := json.Marshal(map[string]any{
		"conversationId": "persona:" + o.SessionID, "turnId": fmt.Sprintf("persona:%s:%d:%d", o.SessionID, o.Seq, o.At.UnixMilli()),
		"latestUserMessage": o.Query, "messageAt": o.At.UTC().Format(time.RFC3339), "purpose": "external_agent", "deliveryMode": "shadow",
		"memoryRecallMode": "auto", "principalId": evaShadowPrincipal, "project": project,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/context/compile", bytes.NewReader(reqBody))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("content-type", "application/json")
	deadline := e.taskTimeout() - time.Second
	if d, ok := ctx.Deadline(); ok {
		deadline = time.Until(d) - margin
	}
	req.Header.Set("x-deadline-ms", fmt.Sprint(max(deadline.Milliseconds(), 1)))
	if !selectorAllowed {
		req.Header.Set("x-selector-allowed", "0")
	}
	res, err := e.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, evaShadowReadLimit+1))
	if err != nil {
		return 0, nil, err
	}
	if len(body) > evaShadowReadLimit {
		return 0, nil, errEvaTooLarge
	}
	return res.StatusCode, body, nil
}
