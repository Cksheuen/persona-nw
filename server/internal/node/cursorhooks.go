package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/update"
)

// Persona's report-only entries in the Cursor CLI's user hooks file (docs/integrations/runtimes.md "Cursor CLI
// panes"). They tell the node which conversation a herdr pane runs, where its turn is and the exact command an
// approval asks about (nodeclient.RunCursorHook). Cursor's hooks file has no groups: each event is a list of entries,
// so Persona's entries are told from the person's own by their command (`<binary> hook --cursor <event>`), replaced
// in place and never reordered around the others.

// cursorHookTimeout is Cursor's limit for a Persona entry (seconds); the hook gives up sooner (nodeclient.RunCursorHook).
const cursorHookTimeout = 5

// cursorHooksOffFile, in the node's directory, says the person removed the entries and the node must not put them back.
const cursorHooksOffFile = "cursor-hooks.off"

// cursorHooksFile is the Cursor CLI's user hooks file: hooks.json in Cursor's data directory (~/.cursor).
func (n *Node) cursorHooksFile() string { return filepath.Join(cursorRoot(n.home), "hooks.json") }

// cursorInstalled says the Cursor CLI is on this computer: its data directory is there, or the program is found.
func (n *Node) cursorInstalled() bool {
	if st, err := os.Stat(cursorRoot(n.home)); err == nil && st.IsDir() {
		return true
	}
	_, err := exec.LookPath("cursor-agent")
	return err == nil
}

// cursorHookCommand is the command of one entry: this binary in report-only mode, with the node's directory named when
// it is not the default (Cursor runs the hook with the terminal's environment, which may have no PERSONA_HOME).
func cursorHookCommand(bin, dir, home, event string) string {
	cmd := shellQuote(bin) + " hook "
	if dir != "" && dir != identity.DataDir(home) {
		cmd += nodeclient.HomeFlag + " " + shellQuote(dir) + " "
	}
	return cmd + nodeclient.CursorFlag + " " + event
}

// isCursorPersonaEntry: one entry of the hooks file is Persona's (its command runs `hook --cursor`), whatever binary
// path an earlier node wrote.
func isCursorPersonaEntry(raw json.RawMessage) bool {
	var e struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return false
	}
	return strings.Contains(e.Command, " hook ") && strings.Contains(e.Command, " "+nodeclient.CursorFlag+" ")
}

// cursorHookBuild is what a program says to `version -v` (update.BuildOf; tests swap it).
var cursorHookBuild = update.BuildOf

// cursorHookBin is the program the hook entries run: the stable persona-node (~/.persona/bin) when it is this build,
// else this binary. The hub's computer keeps its node on personad, and a persona-node an earlier deploy left beside it
// is another build that does not know --cursor: its hook would say nothing (the hub picks the node's program the same
// way, update.SplitBeside).
func cursorHookBin(bin, dir, home string) string {
	stable := stableAgyHookBinIn(bin, dir, home)
	if stable == bin || bin == "" {
		return stable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	theirs, err := cursorHookBuild(ctx, stable)
	if err != nil || theirs == "" {
		return bin
	}
	if mine, err := cursorHookBuild(ctx, bin); err != nil || mine != theirs {
		return bin
	}
	return stable
}

// cursorHooksWanted is Persona's entry for each event, from cursorHookBin's program.
func cursorHooksWanted(bin, dir, home string) map[string]json.RawMessage {
	bin = cursorHookBin(bin, dir, home)
	out := make(map[string]json.RawMessage, len(nodeclient.CursorEvents))
	for _, ev := range nodeclient.CursorEvents {
		b, err := marshalPlain(struct {
			Command string `json:"command"`
			Timeout int    `json:"timeout"`
		}{cursorHookCommand(bin, dir, home, ev), cursorHookTimeout})
		if err == nil {
			out[ev] = b
		}
	}
	return out
}

// cursorEventEntries is one event's list of entries; none when it is not there.
func cursorEventEntries(hooks jsonObject, event string) ([]json.RawMessage, error) {
	raw, ok := hooks.get(event)
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return nil, nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("hooks.%s is not a list, left alone", event)
	}
	return list, nil
}

// editCursorHooks rewrites the hooks file so that each event has exactly want's entry of Persona's (none when want
// is nil) where its first Persona entry was, or last; every other entry stays as it was. The person's other events,
// keys and order are kept. A file that is not a JSON object with a "hooks" object is left alone.
func editCursorHooks(path string, want map[string]json.RawMessage) (bool, error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real // keep a dotfiles repository's link
	}
	return editSettings(path, want != nil, func(top *jsonObject) (bool, error) {
		var hooks jsonObject
		if raw, ok := top.get("hooks"); ok && string(bytes.TrimSpace(raw)) != "null" {
			if err := json.Unmarshal(raw, &hooks); err != nil {
				return false, fmt.Errorf("hooks is not an object, left alone: %w", err)
			}
		} else if want == nil {
			return false, nil
		}
		changed := false
		events := make([]string, 0, len(hooks)+len(want))
		for _, m := range hooks {
			events = append(events, m.Key)
		}
		for _, ev := range nodeclient.CursorEvents {
			if _, ok := hooks.get(ev); !ok && want[ev] != nil {
				events = append(events, ev)
			}
		}
		for _, ev := range events {
			list, err := cursorEventEntries(hooks, ev)
			if err != nil {
				return false, err
			}
			mine := want[ev]
			next := make([]json.RawMessage, 0, len(list)+1)
			placed := mine == nil
			for _, e := range list {
				if !isCursorPersonaEntry(e) {
					next = append(next, e)
					continue
				}
				if !placed {
					next = append(next, mine)
					placed = true
				}
			}
			if !placed {
				next = append(next, mine)
			}
			if _, had := hooks.get(ev); had && sameGroups(list, next) {
				continue
			}
			if len(next) == 0 {
				hooks.remove(ev)
			} else {
				hooks.set(ev, next)
			}
			changed = true
		}
		if !changed {
			return false, nil
		}
		if _, ok := top.get("version"); !ok {
			*top = append(jsonObject{{Key: "version", Val: json.RawMessage("1")}}, *top...)
		}
		body, err := marshalPlain(hooks)
		if err != nil {
			return false, err
		}
		top.set("hooks", json.RawMessage(body))
		return true, nil
	})
}

// cursorHooksState is what the CLI reports: "installed", "missing", or "stale" (entries that differ from what this
// node would write now: a binary that moved, an event added).
func cursorHooksState(path string, want map[string]json.RawMessage) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	var top jsonObject
	if err := json.Unmarshal(b, &top); err != nil {
		return "", fmt.Errorf("not a JSON object: %w", err)
	}
	var hooks jsonObject
	if raw, ok := top.get("hooks"); ok {
		_ = json.Unmarshal(raw, &hooks)
	}
	found, same := 0, true
	for _, ev := range nodeclient.CursorEvents {
		list, _ := cursorEventEntries(hooks, ev)
		var mine []json.RawMessage
		for _, e := range list {
			if isCursorPersonaEntry(e) {
				mine = append(mine, e)
			}
		}
		if len(mine) > 0 {
			found++
		}
		same = same && sameGroups(mine, []json.RawMessage{want[ev]})
	}
	switch {
	case found == 0:
		return "missing", nil
	case same:
		return "installed", nil
	}
	return "stale", nil
}

func (n *Node) cursorHooksOptedOut() bool {
	_, err := os.Stat(filepath.Join(n.dir, cursorHooksOffFile))
	return err == nil
}

// hasCursorLauncher reports whether the hub configured a Cursor managed launcher for this computer.
func (n *Node) hasCursorLauncher() bool {
	n.managed.mu.Lock()
	defer n.managed.mu.Unlock()
	for _, l := range n.managed.byID {
		if l.AgentType() == cursorAgent {
			return true
		}
	}
	return false
}

// cursorEnabled reports whether Cursor is enabled for this computer: Cursor CLI history is switched on
// (Settings › Discovered tools) or a Cursor launcher is configured for this node.
func (n *Node) cursorEnabled() bool {
	return n.cursor.on.Load() || n.hasCursorLauncher()
}

// ensureCursorHooks puts Persona's entries into Cursor's hooks file when Cursor is enabled for this computer
// (history is on or a Cursor launcher is configured), Cursor is installed, and the person has not removed them,
// so a Cursor the person starts in a pane themselves is linked too.
func (n *Node) ensureCursorHooks() {
	if !n.cursorEnabled() || !n.cursorInstalled() {
		return
	}
	n.ensureCursorHooksForLaunch()
}

// ensureCursorHooksAsync runs ensureCursorHooks in the background so node startup and RPC handlers
// (node.configure, launchers.catalog, launchers.managed) never block on cursorHookBin's version probe or disk IO.
func (n *Node) ensureCursorHooksAsync() {
	if n.sessionScope != nil || n.dir == "" || n.bin == "" || !n.cursorEnabled() || !n.cursorInstalled() || n.cursorHooksOptedOut() {
		return
	}
	n.cursor.hooksWait.Add(1)
	go func() {
		defer n.cursor.hooksWait.Done()
		n.ensureCursorHooks()
	}()
}

// ensureCursorHooksForLaunch ensures Persona's entries are in Cursor's hooks file right before Persona starts a
// Cursor Agent. The opt-out file and scoped or unconfigured nodes are respected.
func (n *Node) ensureCursorHooksForLaunch() {
	if n.sessionScope != nil || n.dir == "" || n.bin == "" || n.cursorHooksOptedOut() {
		return
	}
	n.cursor.hooksMu.Lock()
	defer n.cursor.hooksMu.Unlock()
	if n.cursorHooksOptedOut() {
		return
	}
	path := n.cursorHooksFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	switch changed, err := editCursorHooks(path, cursorHooksWanted(n.bin, n.dir, n.home)); {
	case err != nil:
		n.logf("cursor hooks (%s): %v", path, err)
	case changed:
		n.logf("cursor hooks installed in %s", path)
	}
}

// CursorHooksCommand is `personad node cursor-hooks [status|install|uninstall]`: Persona's entries in the Cursor CLI's
// hooks file. uninstall removes them and keeps the node from putting them back (cursorHooksOffFile); install undoes it.
func CursorHooksCommand(args []string, out interface{ Write([]byte) (int, error) }) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := identity.DataDir(home)
	_, bin, err := selfProgram(home, dir)
	if err != nil {
		return err
	}
	bin = nodeProgramForDir(context.Background(), nodeclient.SocketPath(), home, dir, bin)
	n := &Node{home: home, dir: dir, bin: bin}
	path := n.cursorHooksFile()
	say := func(format string, a ...any) { fmt.Fprintf(out, format+"\n", a...) }
	const usage = "usage: personad node cursor-hooks [status|install|uninstall]"
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	if len(args) > 1 {
		return errors.New(usage)
	}
	switch sub {
	case "status":
		st, err := cursorHooksState(path, cursorHooksWanted(bin, dir, home))
		if err != nil {
			return err
		}
		if st == "missing" && n.cursorHooksOptedOut() {
			st = "off"
		}
		say("cursor-hooks: %s (%s)", st, path)
	case "install":
		_ = os.Remove(filepath.Join(dir, cursorHooksOffFile))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if _, err := editCursorHooks(path, cursorHooksWanted(bin, dir, home)); err != nil {
			return err
		}
		say("cursor-hooks: installed in %s", path)
	case "uninstall":
		if err := os.WriteFile(filepath.Join(dir, cursorHooksOffFile), nil, 0o600); err != nil {
			return err
		}
		changed, err := editCursorHooks(path, nil)
		if err != nil {
			return err
		}
		say("cursor-hooks: %s (%s)", map[bool]string{true: "removed", false: "not installed"}[changed], path)
	default:
		return errors.New(usage)
	}
	return nil
}
