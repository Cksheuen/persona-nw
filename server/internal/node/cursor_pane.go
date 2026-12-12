package node

// Cursor CLI panes (docs/integrations/runtimes.md "Cursor CLI panes"). herdr runs cursor-agent in a pane and the node
// lists it under its native conversation id (cursor-cli-<uuid>) once known, falling back to cursor-<pane> until then
// (matching Claude Code / Codex / omp's single-ID model). Which Cursor conversation the pane runs comes from:
//  1. Persona's report-only hooks (cursorhooks.go, nodeclient.RunCursorHook): sessionStart and beforeSubmitPrompt name
//     the conversation, the turn runs from beforeSubmitPrompt to stop.
//  2. The foreground process's open Cursor files (chats/<ws>/<uuid>/store.db or agent-transcripts/<uuid>.jsonl), which
//     survives node restarts, manual starts, and --resume without hooks.
//  3. The pane's persisted binding (n.panes, restored from n.state on restart).
//  4. A unique guess for a pane Persona started: a conversation in chats/<md5(cwd)>/ created after Persona started
//     the pane whose title is the pane's terminal title. More than one candidate links none.
//
// A linked pane reads that conversation's transcript like a stored one (cursor_history.go), whether or not Cursor's
// history is switched on: Persona started it or the person runs it in a pane Persona shows. Because the live pane uses
// cursor-cli-<uuid> directly (and also marks it in seen / linked), the conversation is one row in the live list and
// in sessions.history.

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	// cursorReportBytes bounds one report's input; the command in it is at most 4 KiB.
	cursorReportBytes = 16 << 10
	// cursorGuessEvery is how often an unlinked pane's guess is tried again.
	cursorGuessEvery = 3 * time.Second
	// cursorLaunchSlack is how far before the node's record of a start a conversation's creation may be (the record of
	// a start the node took over is written once herdr reports the agent, after Cursor created it).
	cursorLaunchSlack = 2 * time.Minute
	// cursorTurnStale bounds how long a reported turn with no further event and an idle screen counts as running.
	cursorTurnStale = 30 * time.Minute
	// cursorWriteFresh is how recently an unfinished transcript must have been written to read as a running turn when
	// no hook reports the pane.
	cursorWriteFresh = 20 * time.Second
	// cursorCommandFresh is how long a hook's command stays the one an approval on screen is about.
	cursorCommandFresh = 10 * time.Minute
	// cursorOpenFilesTimeout bounds one open-file probe of a Cursor foreground process.
	cursorOpenFilesTimeout = 2 * time.Second
)

// cursorOpenFiles reads the file paths a process currently has open; tests may swap it.
// Uses agyOpenFiles, which inspects /proc/<pid>/fd on Linux and /usr/sbin/lsof on macOS (no-op on Windows/other).
// Because idle cursor-agent processes do not keep conversation files open, this is a supplementary signal (useful
// during active I/O); persisted pane bindings in n.state are the primary restart-recovery path.
var cursorOpenFiles = agyOpenFiles

// isCursorSessionID reports whether id is a canonical Cursor CLI conversation id (cursor-cli-<uuid>).
func isCursorSessionID(id string) bool {
	_, ok := cursorNativeID(id)
	return ok
}

// cursorNativeID extracts the lowercased native UUID from a canonical Cursor CLI session id (cursor-cli-<uuid>).
func cursorNativeID(id string) (string, bool) {
	native, ok := strings.CutPrefix(id, cursorIDPrefix)
	if !ok || !cursorUUID.MatchString(native) {
		return "", false
	}
	return strings.ToLower(native), true
}

// cursorPaneReport is what a pane's Cursor hooks last said.
type cursorPaneReport struct {
	conversation string // the conversation's uuid
	path         string // its transcript, once a hook named it
	event        string
	at           time.Time
	turnAt       time.Time // when the running turn began; zero when none runs
	command      string    // the shell command or MCP tool a before*Execution is about, until postToolUse
	commandAt    time.Time
}

// cursorLaunch is a Cursor start Persona typed into a pane: where and when.
type cursorLaunch struct {
	cwd string
	at  time.Time
}

// cursorGuess is an unlinked pane's last guess.
type cursorGuess struct {
	native  string
	checked time.Time
}

// cursorProcProbe is the last open-file probe of a Cursor pane's foreground process.
type cursorProcProbe struct {
	pid     int
	native  string
	checked time.Time
}

// cursorTail is whether a transcript's last record ends a turn, for one size and mtime.
type cursorTail struct {
	size  int64
	mtime time.Time
	ended bool
}

// cursorPanes is the node's knowledge of its Cursor panes. Its own lock: liveStatus reads it with or without n.mu.
type cursorPanes struct {
	mu       sync.Mutex
	reports  map[string]cursorPaneReport // pane -> what its hooks last said
	launches map[string]cursorLaunch     // pane -> Persona's last start there
	guesses  map[string]cursorGuess      // pane -> its last guess
	procs    map[string]cursorProcProbe  // pane -> its foreground pid's open-file probe
	paths    map[string]string           // uuid -> transcript path
	missing  map[string]time.Time        // uuid -> when its transcript was last looked for in vain
	tails    map[string]cursorTail       // transcript path -> its tail
	linked   map[string]string           // cursor-cli-<uuid> -> the pane row that runs it, from the last list
}

func (c *cursorPanes) hasLaunch(pane string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.launches[pane]
	return ok
}

func (c *cursorPanes) linkedIDs() map[string]bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]bool, len(c.linked))
	for id := range c.linked {
		out[id] = true
	}
	return out
}

// noteCursorLaunch records a Cursor start in pane, before its command is typed: a guess only takes conversations
// created after it, and reports from an earlier Cursor in the same pane no longer count.
func (n *Node) noteCursorLaunch(pane, cwd string, at time.Time) {
	c := &n.cursorPanes
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.launches == nil {
		c.launches = map[string]cursorLaunch{}
	}
	c.launches[pane] = cursorLaunch{cwd: cwd, at: at}
	delete(c.reports, pane)
	delete(c.guesses, pane)
	delete(c.procs, pane)
}

// cursorHookKind handles a cursor.hook request: what the pane's Cursor said. A report without a pane or a valid
// conversation, or with a transcript outside Cursor's data directory, is dropped.
func (n *Node) cursorHookKind(req sockRequest) map[string]any {
	var rep struct { // nodeclient.CursorReportJSON
		Event          string `json:"event"`
		Conversation   string `json:"conversation"`
		TranscriptPath string `json:"transcript_path"`
		Command        string `json:"command"`
	}
	if len(req.Input) > cursorReportBytes || json.Unmarshal(req.Input, &rep) != nil || req.Pane == "" ||
		!cursorUUID.MatchString(rep.Conversation) || !slices.Contains(nodeclient.CursorEvents, rep.Event) {
		return map[string]any{"ok": false}
	}
	if rep.TranscriptPath != "" && (!filepath.IsAbs(rep.TranscriptPath) || !pathUnder(cursorRoot(n.home), rep.TranscriptPath) ||
		!strings.HasSuffix(rep.TranscriptPath, rep.Conversation+".jsonl")) {
		rep.TranscriptPath = ""
	}
	pane := n.ownPane(req.Pane)
	now := time.Now()
	conv := strings.ToLower(rep.Conversation)
	c := &n.cursorPanes
	c.mu.Lock()
	if c.reports == nil {
		c.reports = map[string]cursorPaneReport{}
	}
	prev, had := c.reports[pane]
	next := prev
	switch rep.Event {
	case "sessionStart":
		next = cursorPaneReport{conversation: conv}
	case "beforeSubmitPrompt":
		if conv != prev.conversation {
			next = cursorPaneReport{conversation: conv}
		}
		next.turnAt, next.command = now, ""
	default:
		// A tool event or a stop of another conversation (a subagent's) does not move the pane's link.
		if had && prev.conversation != "" && conv != prev.conversation {
			c.mu.Unlock()
			return map[string]any{"ok": true}
		}
		next.conversation = conv
		switch rep.Event {
		case "beforeShellExecution", "beforeMCPExecution":
			next.command, next.commandAt = rep.Command, now
			if next.turnAt.IsZero() {
				next.turnAt = now
			}
		case "postToolUse":
			next.command = ""
			if next.turnAt.IsZero() {
				next.turnAt = now
			}
		case "stop", "sessionEnd":
			next.turnAt, next.command = time.Time{}, ""
		}
	}
	if rep.TranscriptPath != "" {
		next.path = rep.TranscriptPath
	}
	next.event, next.at = rep.Event, now
	c.reports[pane] = next
	delete(c.guesses, pane)
	delete(c.procs, pane)
	c.mu.Unlock()
	if prev.conversation != next.conversation || prev.turnAt.IsZero() != next.turnAt.IsZero() || prev.command != next.command {
		if sig, ok := n.watcherSignal(host.ParsePane(pane).Kind); ok {
			sig.poke(false)
		}
		n.notifySessionsSoon()
	}
	return map[string]any{"ok": true}
}

// cursorReport is the pane's report, when one was made since Persona last started Cursor there.
func (c *cursorPanes) report(pane string) (cursorPaneReport, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.reports[pane]
	if !ok || r.conversation == "" {
		return cursorPaneReport{}, false
	}
	if l, ok := c.launches[pane]; ok && r.at.Before(l.at) {
		return cursorPaneReport{}, false
	}
	return r, true
}

// cursorTranscriptOf is where conversation native's transcript is: projects/<slug>/agent-transcripts/<uuid>/<uuid>.jsonl
// (or <uuid>.jsonl), "" while Cursor has not written one. Found paths are kept; a miss is looked for again after a
// moment.
func (n *Node) cursorTranscriptOf(native string) string {
	c := &n.cursorPanes
	c.mu.Lock()
	if p, ok := c.paths[native]; ok {
		c.mu.Unlock()
		if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
		c.mu.Lock()
		delete(c.paths, native)
	}
	if at, ok := c.missing[native]; ok && time.Since(at) < cursorGuessEvery {
		c.mu.Unlock()
		return ""
	}
	c.mu.Unlock()
	found := ""
	projects := filepath.Join(cursorRoot(n.home), "projects")
	for _, project := range cursorDirs(projects) {
		folder := filepath.Join(projects, project, "agent-transcripts")
		for _, p := range []string{filepath.Join(folder, native, native+".jsonl"), filepath.Join(folder, native+".jsonl")} {
			if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() && st.Size() <= cursorTranscriptMax {
				found = p
				break
			}
		}
		if found != "" {
			break
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if found == "" {
		if c.missing == nil {
			c.missing = map[string]time.Time{}
		}
		c.missing[native] = time.Now()
		return ""
	}
	if c.paths == nil {
		c.paths = map[string]string{}
	}
	c.paths[native] = found
	delete(c.missing, native)
	return found
}

// cursorOpenConversation extracts the single Cursor CLI conversation UUID open in files under root:
//   - <root>/chats/<workspace>/<uuid>/... (e.g. store.db, store.db-wal, meta.json)
//   - <root>/projects/<slug>/agent-transcripts/<uuid>/<uuid>.jsonl or .../<uuid>.jsonl
//
// Returns "" when none or more than one distinct UUID is open.
func cursorOpenConversation(root string, files []string) string {
	if root == "" || len(files) == 0 {
		return ""
	}
	roots := []string{filepath.Clean(root)}
	if real, err := filepath.EvalSymlinks(root); err == nil {
		if clean := filepath.Clean(real); !slices.Contains(roots, clean) {
			roots = append(roots, clean)
		}
	}
	found := ""
	for _, raw := range files {
		p := strings.TrimSuffix(strings.TrimSpace(raw), " (deleted)")
		if !filepath.IsAbs(p) {
			continue
		}
		p = filepath.Clean(p)
		native := ""
		for _, r := range roots {
			rel, err := filepath.Rel(r, p)
			if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
				continue
			}
			parts := strings.Split(filepath.ToSlash(rel), "/")
			switch {
			case len(parts) >= 3 && parts[0] == "chats" && cursorUUID.MatchString(parts[2]):
				native = strings.ToLower(parts[2])
			case len(parts) >= 4 && parts[0] == "projects" && parts[2] == "agent-transcripts":
				cand := strings.TrimSuffix(parts[3], ".jsonl")
				if cursorUUID.MatchString(cand) {
					native = strings.ToLower(cand)
				}
			}
			if native != "" {
				break
			}
		}
		if native == "" {
			continue
		}
		if found != "" && found != native {
			return ""
		}
		found = native
	}
	return found
}

// cursorProcessConversation inspects the open files of a's foreground process (Linux /proc/<pid>/fd, macOS lsof;
// no-op on Windows) to identify its Cursor conversation when hooks have not reported yet. Because idle cursor-agent
// processes do not keep conversation files open, this supplements the persisted pane binding rather than replacing it.
// Cached per (pane, pid) for cursorGuessEvery.
func (n *Node) cursorProcessConversation(a host.Agent) string {
	if a.ForegroundPID <= 0 || a.PaneID == "" {
		return ""
	}
	c := &n.cursorPanes
	c.mu.Lock()
	p, ok := c.procs[a.PaneID]
	c.mu.Unlock()
	if ok && p.pid == a.ForegroundPID && time.Since(p.checked) < cursorGuessEvery {
		return p.native
	}
	ctx, cancel := context.WithTimeout(context.Background(), cursorOpenFilesTimeout)
	files, readable := cursorOpenFiles(ctx, a.ForegroundPID)
	cancel()
	native := ""
	if readable {
		native = cursorOpenConversation(cursorRoot(n.home), files)
	}
	c.mu.Lock()
	if c.procs == nil {
		c.procs = map[string]cursorProcProbe{}
	}
	c.procs[a.PaneID] = cursorProcProbe{pid: a.ForegroundPID, native: native, checked: time.Now()}
	c.mu.Unlock()
	return native
}

// cursorPaneSessionID resolves the canonical single session id (cursor-cli-<uuid>) for a live Cursor pane during
// setAgentsAtGen. bound is n.panes[a.PaneID] read under n.mu by the caller. Returns "" when unlinked (placement.go
// falls back to otherSession(a), i.e. cursor-<pane>, until linked).
func (n *Node) cursorPaneSessionID(a host.Agent, bound string) string {
	if r, ok := n.cursorPanes.report(a.PaneID); ok {
		return cursorIDPrefix + r.conversation
	}
	taken := n.cursorClaimedElsewhere(a.PaneID)
	if native := n.cursorProcessConversation(a); native != "" && !taken[native] {
		return cursorIDPrefix + native
	}
	if native, ok := cursorNativeID(bound); ok && !n.cursorPanes.hasLaunch(a.PaneID) && !taken[native] {
		return cursorIDPrefix + native
	}
	if native := n.cursorGuess(otherSession(a), a); native != "" {
		return cursorIDPrefix + native
	}
	return ""
}

// cursorPaneLink is the conversation pane row id (agent a) runs and its transcript ("" until Cursor wrote it): from
// the pane's hooks, its canonical single id, its foreground process's open files, else a unique guess. ok false when
// none links one. Never acquires n.mu (liveStatus may call it with n.mu held).
func (n *Node) cursorPaneLink(id string, a host.Agent) (native, path string, ok bool) {
	if r, ok := n.cursorPanes.report(a.PaneID); ok {
		path := r.path
		if path == "" {
			path = n.cursorTranscriptOf(r.conversation)
		}
		return r.conversation, path, true
	}
	if native, ok := cursorNativeID(id); ok {
		return native, n.cursorTranscriptOf(native), true
	}
	if native := n.cursorProcessConversation(a); native != "" && !n.cursorClaimedElsewhere(a.PaneID)[native] {
		return native, n.cursorTranscriptOf(native), true
	}
	native = n.cursorGuess(id, a)
	if native == "" {
		return "", "", false
	}
	return native, n.cursorTranscriptOf(native), true
}

// cursorStartOf is when and where Persona started Cursor in the pane, as the node remembers it (in memory, else the
// row's record). ok false for a Cursor the person started themselves.
func (n *Node) cursorStartOf(id string, a host.Agent) (cursorLaunch, bool) {
	c := &n.cursorPanes
	c.mu.Lock()
	l, ok := c.launches[a.PaneID]
	c.mu.Unlock()
	if ok {
		return l, true
	}
	if n.state == nil {
		return cursorLaunch{}, false
	}
	for _, key := range []string{id, otherSession(a)} {
		if key == "" {
			continue
		}
		st, ok := n.state.get(key)
		if ok && !st.StartedAt.IsZero() && (st.Pane == "" || st.Pane == a.PaneID) {
			return cursorLaunch{cwd: st.Cwd, at: st.StartedAt.Add(-cursorLaunchSlack)}, true
		}
	}
	return cursorLaunch{}, false
}

// cursorWorkspaceDir is Cursor's chats directory of a working directory: chats/<md5(cwd)>.
func cursorWorkspaceDir(root, cwd string) string {
	sum := md5.Sum([]byte(cwd))
	return filepath.Join(root, "chats", hex.EncodeToString(sum[:]))
}

type cursorChatMeta struct {
	CreatedAtMs int64  `json:"createdAtMs"`
	Title       string `json:"title"`
	Cwd         string `json:"cwd"`
}

// cursorGuess is the conversation an unhooked pane Persona started runs, when exactly one fits: created in the
// pane's working directory after the start, titled as the pane's terminal, and not linked to another pane. "" when
// none or more than one fit (or the guess was tried a moment ago and found none).
func (n *Node) cursorGuess(id string, a host.Agent) string {
	c := &n.cursorPanes
	c.mu.Lock()
	g, tried := c.guesses[a.PaneID]
	c.mu.Unlock()
	if tried && time.Since(g.checked) < cursorGuessEvery {
		return g.native
	}
	launch, ok := n.cursorStartOf(id, a)
	title := strings.TrimSpace(a.Title)
	guess := ""
	if ok && title != "" {
		var cwds []string
		addCwd := func(d string) {
			if d == "" {
				return
			}
			for _, cand := range []string{d, filepath.Clean(d)} {
				if cand != "" && !slices.Contains(cwds, cand) {
					cwds = append(cwds, cand)
				}
			}
			if real, err := filepath.EvalSymlinks(d); err == nil {
				if clean := filepath.Clean(real); clean != "" && !slices.Contains(cwds, clean) {
					cwds = append(cwds, clean)
				}
			}
		}
		addCwd(launch.cwd)
		addCwd(a.Cwd)
		taken := n.cursorClaimedElsewhere(a.PaneID)
		var hits []string
		for _, cwd := range cwds {
			dir := cursorWorkspaceDir(cursorRoot(n.home), cwd)
			for _, native := range cursorDirs(dir) {
				lower := strings.ToLower(native)
				if !cursorUUID.MatchString(native) || slices.Contains(hits, lower) {
					continue
				}
				m, ok := readCursorChatMeta(filepath.Join(dir, native, "meta.json"))
				if !ok || m.CreatedAtMs < launch.at.UnixMilli() {
					continue
				}
				chatTitle := strings.TrimSpace(m.Title)
				if chatTitle == "" {
					if tp := n.cursorTranscriptOf(lower); tp != "" {
						chatTitle = strings.TrimSpace(cursorTranscriptTitle(tp))
					}
				}
				if chatTitle != title {
					continue
				}
				hits = append(hits, lower)
			}
		}
		if len(hits) == 1 && !taken[hits[0]] {
			guess = hits[0]
		}
	}
	c.mu.Lock()
	if c.guesses == nil {
		c.guesses = map[string]cursorGuess{}
	}
	c.guesses[a.PaneID] = cursorGuess{native: guess, checked: time.Now()}
	c.mu.Unlock()
	return guess
}

// cursorClaimedElsewhere are the conversations other panes' hooks, process probes or guesses name.
func (n *Node) cursorClaimedElsewhere(pane string) map[string]bool {
	c := &n.cursorPanes
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]bool{}
	for p, r := range c.reports {
		if p != pane && r.conversation != "" {
			out[r.conversation] = true
		}
	}
	for p, pr := range c.procs {
		if p != pane && pr.native != "" {
			out[pr.native] = true
		}
	}
	for p, g := range c.guesses {
		if p != pane && g.native != "" {
			out[g.native] = true
		}
	}
	return out
}

func readCursorChatMeta(path string) (cursorChatMeta, bool) {
	var m cursorChatMeta
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > cursorMetaMax {
		return m, false
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &m) != nil {
		return m, false
	}
	return m, true
}

// cursorPaneSnapshot is the transcript the pane row id runs, read: not found while the pane is unlinked or Cursor has
// not written the transcript yet.
func (n *Node) cursorPaneSnapshot(id string, a host.Agent) (*cursorSnapshot, error) {
	native, path, ok := n.cursorPaneLink(id, a)
	if !ok || path == "" {
		return nil, &rpc.Error{Code: codeNotFound, Message: "Cursor CLI conversation not linked yet"}
	}
	return n.cursorSnapshotAt(id, cursorIDPrefix+native, path)
}

// cursorPaneCall serves the reading calls of a Cursor pane's row from its linked transcript; a pane not linked yet
// reads as a notice. Everything else (send, keys, interrupt) is the pane's (workAgentCalls).
func (n *Node) cursorPaneCall(ctx context.Context, method, id string, a host.Agent, params json.RawMessage) (any, error, bool) {
	snap := func() (*cursorSnapshot, error) {
		cur, ok := n.agent(id)
		if !ok {
			cur = a
		}
		return n.cursorPaneSnapshot(id, cur)
	}
	info := func() map[string]any {
		native, path, _ := n.cursorPaneLink(id, a)
		cwd := a.Cwd
		res := map[string]any{"session_id": id, "agent": cursorAgent, "cwd": cwd, "transcript_path": path,
			"context_tokens": 0, "output_tokens": 0, "compactions": 0, "turns": 0, "usage_unknown": true}
		if native != "" {
			res["native_session_id"] = native
		}
		return res
	}
	if _, err := snap(); err != nil && method == "session.items" {
		var p cursorItemsParams
		_ = json.Unmarshal(params, &p)
		notice := i18n.T(i18n.From(ctx), "node-cursor.pane_unlinked")
		items := []proto.Item{{ID: cursorAgent + "#0", Seq: 1, Role: "system", Kind: "notice", Text: notice, TS: time.Now().UTC()}}
		if p.UserInputs {
			items = []proto.Item{}
		}
		return map[string]any{"items": items, "has_more": false, "history": cursorAgent + "-pane:" + id, "to_seq": 1}, nil, true
	}
	return n.cursorReadCalls(ctx, method, id, params, snap, info, false)
}

// decorateCursorPane fills a Cursor pane's row from its linked conversation: the conversation's stored row is seen (so
// not listed twice), and the row's revision, preview and time follow the transcript.
func (n *Node) decorateCursorPane(s *proto.Session, id string, a host.Agent, seen map[string]bool, linked map[string]string) {
	native, path, ok := n.cursorPaneLink(id, a)
	if !ok {
		return
	}
	seen[cursorIDPrefix+native] = true
	linked[cursorIDPrefix+native] = id
	if path == "" {
		return
	}
	snap, err := n.cursorSnapshotAt(id, cursorIDPrefix+native, path)
	if err != nil {
		return
	}
	if rev := snap.size; rev > s.Rev {
		s.Rev = rev
	}
	if s.UpdatedAt.IsZero() || snap.mtime.After(s.UpdatedAt) {
		s.UpdatedAt = snap.mtime.UTC()
	}
	if s.LastText == "" {
		for i := len(snap.items) - 1; i >= 0; i-- {
			if it := snap.items[i]; it.Role == "assistant" && it.Kind == "text" {
				s.LastText = snippet(it.Text)
				break
			}
		}
	}
}

// setCursorLinked keeps the list's links for the history (cursorHistory leaves those rows out).
func (c *cursorPanes) setLinked(linked map[string]string) {
	c.mu.Lock()
	c.linked = linked
	c.mu.Unlock()
}

// cursorTranscriptEnded says whether the transcript's last committed record ends a turn (Cursor's turn_ended).
func (n *Node) cursorTranscriptEnded(path string) (ended bool, mtime time.Time, ok bool) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return false, time.Time{}, false
	}
	c := &n.cursorPanes
	c.mu.Lock()
	t, had := c.tails[path]
	c.mu.Unlock()
	if had && t.size == st.Size() && t.mtime.Equal(st.ModTime()) {
		return t.ended, t.mtime, true
	}
	f, err := os.Open(path)
	if err != nil {
		return false, time.Time{}, false
	}
	defer f.Close()
	const tail = 8 << 10
	off := max(st.Size()-tail, 0)
	buf := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil && err != io.EOF {
		return false, time.Time{}, false
	}
	buf = bytes.TrimRight(buf, "\n")
	if i := bytes.LastIndexByte(buf, '\n'); i >= 0 {
		buf = buf[i+1:]
	}
	var rec struct {
		Type string `json:"type"`
	}
	ended = json.Unmarshal(buf, &rec) == nil && rec.Type == "turn_ended"
	c.mu.Lock()
	if c.tails == nil {
		c.tails = map[string]cursorTail{}
	}
	if len(c.tails) > 64 {
		clear(c.tails)
	}
	c.tails[path] = cursorTail{size: st.Size(), mtime: st.ModTime(), ended: ended}
	c.mu.Unlock()
	return ended, st.ModTime(), true
}

// cursorStatus is a Cursor pane's status: herdr's screen reading (with the send grace, workAgentStatus) corrected by
// the turn its hooks report, or without hooks by its transcript.
//
//   - A blocked screen while the hooks say no turn runs is an old approval's words still on screen: Cursor asks only
//     within a turn. It reads as idle.
//   - An idle screen while a reported turn runs (and the transcript has not ended it since) is working; so is one
//     whose transcript, with no hooks, was written a moment ago without ending its turn.
func (n *Node) cursorStatus(id string, a host.Agent, now time.Time) string {
	st := n.workAgentStatus(a, now)
	r, hooked := n.cursorPanes.report(a.PaneID)
	switch st {
	case proto.StatusWorking:
		return st
	case proto.StatusBlocked:
		if hooked && r.turnAt.IsZero() && (r.event == "stop" || r.event == "sessionEnd" || r.event == "sessionStart") {
			return proto.StatusIdle
		}
		return st
	}
	if hooked {
		if r.turnAt.IsZero() || now.Sub(r.at) > cursorTurnStale {
			return st
		}
		path := r.path
		if path == "" {
			path = n.cursorTranscriptOf(r.conversation)
		}
		if path != "" {
			if ended, mtime, ok := n.cursorTranscriptEnded(path); ok && ended && mtime.After(r.turnAt) {
				return st
			}
		}
		return proto.StatusWorking
	}
	if _, path, ok := n.cursorPaneLink(id, a); ok && path != "" {
		if ended, mtime, ok := n.cursorTranscriptEnded(path); ok && !ended && now.Sub(mtime) < cursorWriteFresh {
			return proto.StatusWorking
		}
	}
	return st
}

// cursorPaneCommand is the command the pane's hooks say Cursor is about to run, while that is fresh.
func (n *Node) cursorPaneCommand(pane string, now time.Time) string {
	r, ok := n.cursorPanes.report(pane)
	if !ok || r.command == "" || now.Sub(r.commandAt) > cursorCommandFresh {
		return ""
	}
	return r.command
}
