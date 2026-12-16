package manager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/update"
)

func TestInstallBuiltinSystemdRestartsOnBinaryChange(t *testing.T) {
	e, f, data := splitManager(t, "linux", "persona 1.0 abc")
	pm := filepath.Join(data, "bin", "persona-manager")
	unit := managerconf.BuiltinService + ".service"

	// Initial install writes the unit, starts the service, and records the binary stamp.
	out := installOut(t, e)
	if !f.called("systemctl --user restart "+unit) || !strings.Contains(out, ", started.") {
		t.Fatalf("initial install: calls %v\n%s", f.calls, out)
	}
	if _, err := os.Stat(managerconf.BuiltinServiceStamp(data)); err != nil {
		t.Fatalf("missing binary stamp after initial install: %v", err)
	}

	// Unchanged binary while active and live PID unavailable: left alone.
	f.active, f.calls = true, nil
	out = installOut(t, e)
	if f.called("systemctl --user restart") || !strings.Contains(out, "running already, left as it was") {
		t.Fatalf("unchanged rerun restarted: calls %v\n%s", f.calls, out)
	}

	// Binary hash changed on disk while live PID unavailable: restarts and says new version.
	if err := os.WriteFile(pm, []byte("#!/bin/sh\n# v2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	out = installOut(t, e)
	if !f.called("systemctl --user restart "+unit) || !strings.Contains(out, managerconf.BuiltinRestartedNewVersion) {
		t.Fatalf("binary hash change did not restart: calls %v\n%s", f.calls, out)
	}

	// Rerun after restart: stamp now matches, no second restart.
	f.calls = nil
	out = installOut(t, e)
	if f.called("systemctl --user restart") || !strings.Contains(out, "running already, left as it was") {
		t.Fatalf("post-upgrade rerun restarted: calls %v\n%s", f.calls, out)
	}

	// Running process exe is marked "(deleted)" even though the stamp already matches: must restart.
	baseRun := e.run
	e.run = func(ctx context.Context, name string, args ...string) (string, error) {
		if name == "systemctl" && len(args) >= 4 && args[1] == "show" && args[3] == "MainPID" {
			f.calls = append(f.calls, name+" "+strings.Join(args, " "))
			return "4242\n", nil
		}
		return baseRun(ctx, name, args...)
	}
	e.inspectPID = func(pid int) (string, bool, os.FileInfo, bool) {
		if pid != 4242 {
			t.Errorf("unexpected pid %d", pid)
		}
		return pm, true, nil, true
	}
	f.calls = nil
	out = installOut(t, e)
	if !f.called("systemctl --user restart "+unit) || !strings.Contains(out, managerconf.BuiltinRestartedNewVersion) {
		t.Fatalf("deleted running exe did not restart: calls %v\n%s", f.calls, out)
	}

	// Running process exe points to an old inode (e.g. replaced via rename to .prev): must restart.
	oldCopy := filepath.Join(data, "bin", "persona-manager.prev")
	if err := os.WriteFile(oldCopy, []byte("#!/bin/sh\n# old\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldInfo, err := os.Stat(oldCopy)
	if err != nil {
		t.Fatal(err)
	}
	e.inspectPID = func(int) (string, bool, os.FileInfo, bool) {
		return pm, false, oldInfo, true
	}
	f.calls = nil
	out = installOut(t, e)
	if !f.called("systemctl --user restart "+unit) || !strings.Contains(out, managerconf.BuiltinRestartedNewVersion) {
		t.Fatalf("stale inode did not restart: calls %v\n%s", f.calls, out)
	}

	// Running process exe matches target on disk (e.g. already re-exec'd by self-update), even with outdated stamp:
	// must NOT restart, and must refresh the stamp.
	update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(data), "stale-stamp")
	curInfo, err := os.Stat(pm)
	if err != nil {
		t.Fatal(err)
	}
	e.inspectPID = func(int) (string, bool, os.FileInfo, bool) {
		return pm, false, curInfo, true
	}
	f.calls = nil
	out = installOut(t, e)
	if f.called("systemctl --user restart") || !strings.Contains(out, "running already, left as it was") {
		t.Fatalf("confirmed current running exe should not restart: calls %v\n%s", f.calls, out)
	}
	if _, changed, ok := update.BinaryStampChanged(managerconf.BuiltinServiceStamp(data), pm); !ok || changed {
		t.Fatalf("stamp was not refreshed after confirming current exe: changed=%v ok=%v", changed, ok)
	}
}

func TestInstallBuiltinSystemdLegacyUnitRestartsOnDeletedExe(t *testing.T) {
	e, f, data := splitManager(t, "linux", "persona 1.0 abc")
	personad := filepath.Join(data, "bin", "personad")
	legacyUnit := compat.LegacyManagerUnit(assistantwire.AssistantID)
	legacyPath := filepath.Join(e.home, ".config", "systemd", "user", legacyUnit)
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	want := e.compatUnitText(assistantwire.AssistantID, builtinUnit(personad, data, false))
	if err := os.WriteFile(legacyPath, []byte(want), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := update.FileSHA256(personad)
	if err != nil {
		t.Fatal(err)
	}
	update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(data), sum)

	f.active = true
	baseRun := e.run
	e.run = func(ctx context.Context, name string, args ...string) (string, error) {
		if name == "systemctl" && len(args) >= 4 && args[1] == "show" && args[3] == "MainPID" {
			f.calls = append(f.calls, name+" "+strings.Join(args, " "))
			return "5150\n", nil
		}
		return baseRun(ctx, name, args...)
	}
	e.inspectPID = func(int) (string, bool, os.FileInfo, bool) {
		return personad, true, nil, true
	}
	out := installOut(t, e)
	if !f.called("systemctl --user restart "+legacyUnit) || !strings.Contains(out, managerconf.BuiltinRestartedNewVersion) {
		t.Fatalf("legacy unit did not restart: calls %v\n%s", f.calls, out)
	}
}

func TestInstallBuiltinLaunchdRestartsOnBinaryChange(t *testing.T) {
	e, f, data := splitManager(t, "darwin", "persona 1.0 abc")
	pm := filepath.Join(data, "bin", "persona-manager")
	target := "gui/501/" + managerconf.BuiltinLabel

	// Initial bootstrap records the stamp.
	out := installOut(t, e)
	if !f.called("launchctl bootstrap") || !strings.Contains(out, ", started;") {
		t.Fatalf("initial bootstrap: calls %v\n%s", f.calls, out)
	}

	// Loaded and unchanged: no kickstart, no bootstrap.
	f.active, f.calls = true, nil
	out = installOut(t, e)
	if f.called("launchctl kickstart") || f.called("launchctl bootstrap") || !strings.Contains(out, "running already, left as it was") {
		t.Fatalf("unchanged rerun restarted: calls %v\n%s", f.calls, out)
	}

	// Binary hash changed (without live lsof): bootout + re-bootstrap refreshes the launch constraint and reports
	// the new version; kickstart would keep the stale constraint.
	if err := os.WriteFile(pm, []byte("#!/bin/sh\n# v2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	out = installOut(t, e)
	if !f.called("launchctl bootout "+target) || !f.called("launchctl bootstrap") || f.called("launchctl kickstart") ||
		!strings.Contains(out, managerconf.BuiltinRestartedNewVersion) {
		t.Fatalf("binary change did not bootout/bootstrap: calls %v\n%s", f.calls, out)
	}

	// Rerun after the re-bootstrap: left alone.
	f.calls = nil
	out = installOut(t, e)
	if f.called("launchctl kickstart") || f.called("launchctl bootstrap") || f.called("launchctl bootout") {
		t.Fatalf("post-upgrade rerun restarted: calls %v\n%s", f.calls, out)
	}

	// Live launchd inspection via launchctl print + lsof: stale inode triggers bootout + re-bootstrap even when stamp matches.
	info, err := os.Stat(pm)
	if err != nil {
		t.Fatal(err)
	}
	dev, ino, ok := update.FileDevIno(info)
	if !ok {
		t.Skip("no unix dev/ino metadata")
	}
	printOut := fmt.Sprintf("%s = {\n\tstate = running\n\tprogram = %s\n\tpid = 7777\n}\n", target, pm)
	lsofReply := fmt.Sprintf("p7777\x00\nftxt\x00D0x%x\x00i%d\x00n%s\x00\n", dev, ino+1, pm)
	baseRun := e.run
	e.run = func(ctx context.Context, name string, args ...string) (string, error) {
		if name == "launchctl" && len(args) >= 2 && args[0] == "print" {
			f.calls = append(f.calls, name+" "+strings.Join(args, " "))
			return printOut, nil
		}
		if name == "/usr/sbin/lsof" {
			f.calls = append(f.calls, name+" "+strings.Join(args, " "))
			return lsofReply, nil
		}
		return baseRun(ctx, name, args...)
	}
	f.calls = nil
	out = installOut(t, e)
	if !f.called("launchctl bootout "+target) || !f.called("launchctl bootstrap") || f.called("launchctl kickstart") ||
		!strings.Contains(out, managerconf.BuiltinRestartedNewVersion) {
		t.Fatalf("stale launchd inode did not bootout/bootstrap: calls %v\n%s", f.calls, out)
	}

	// Confirmed current inode via lsof: does NOT kickstart even when stamp is stale, and refreshes stamp.
	update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(data), "stale-stamp")
	lsofReply = fmt.Sprintf("p7777\x00\nftxt\x00D0x%x\x00i%d\x00n%s\x00\n", dev, ino, pm)
	f.calls = nil
	out = installOut(t, e)
	if f.called("launchctl kickstart") || f.called("launchctl bootstrap") || !strings.Contains(out, "running already, left as it was") {
		t.Fatalf("confirmed current launchd inode should not kickstart: calls %v\n%s", f.calls, out)
	}
	if _, changed, ok := update.BinaryStampChanged(managerconf.BuiltinServiceStamp(data), pm); !ok || changed {
		t.Fatalf("stamp was not refreshed after confirming current launchd inode: changed=%v ok=%v", changed, ok)
	}
}

// Over a Background (ssh) launchd session the re-bootstrap guard refuses before the bootout: bootout followed by a
// refused bootstrap into gui/<uid> would leave the manager unloaded. The error names the hand-off pair and Terminal.
func TestInstallBuiltinLaunchdBackgroundSessionRefusesRebootstrap(t *testing.T) {
	e, f, data := splitManager(t, "darwin", "persona 1.0 abc")
	pm := filepath.Join(data, "bin", "persona-manager")
	plist := filepath.Join(e.home, "Library", "LaunchAgents", managerconf.BuiltinLabel+".plist")
	target := "gui/501/" + managerconf.BuiltinLabel

	// Initial install in the fake Aqua session bootstraps and records the stamp.
	if out := installOut(t, e); !strings.Contains(out, ", started;") {
		t.Fatalf("initial install: calls %v\n%s", f.calls, out)
	}

	// A replaced binary with the agent loaded would re-bootstrap; with managername=Background the guard stops first.
	if err := os.WriteFile(pm, []byte("#!/bin/sh\n# v2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.active, f.managerName, f.calls = true, "Background", nil
	err := cmdInstallBuiltin(context.Background(), e, []string{"--builtin"})
	if err == nil {
		t.Fatalf("expected a desktop-session error; calls %v", f.calls)
	}
	msg := err.Error()
	for _, want := range []string{
		"Background",
		"Terminal on the Mac",
		"launchctl bootout " + target,
		"launchctl bootstrap gui/501 " + plist,
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q missing %q", msg, want)
		}
	}
	if !f.called("launchctl managername") || f.called("launchctl bootout") || f.called("launchctl bootstrap") ||
		f.called("launchctl kickstart") {
		t.Fatalf("Background session must only read managername: %v", f.calls)
	}
}

// N1: when the job is not loaded there is nothing a bootout could take away, so a Background (ssh) managername must
// not block the bootstrap: install runs as it did before the desktop guard.
func TestInstallBuiltinLaunchdNotLoadedBackgroundSkipsGuard(t *testing.T) {
	e, f, _ := splitManager(t, "darwin", "persona 1.0 abc")
	plist := filepath.Join(e.home, "Library", "LaunchAgents", managerconf.BuiltinLabel+".plist")
	// f.active stays false, so `launchctl print` reports the job as absent; the session is Background.
	f.managerName = "Background"

	if out := installOut(t, e); !strings.Contains(out, ", started;") {
		t.Fatalf("not-loaded Background install should bootstrap: calls %v\n%s", f.calls, out)
	}
	if !f.called("launchctl bootstrap gui/501 " + plist) {
		t.Fatalf("expected bootstrap of the absent job: %v", f.calls)
	}
	if f.called("launchctl managername") {
		t.Fatalf("the desktop guard must not run for an unloaded job: %v", f.calls)
	}
}

// N2: once a bootout has succeeded and every bootstrap retry is refused, the helper says the agent is now unloaded,
// carries the first launchctl output line and names the command that reloads it.
func TestRebootstrapBuiltinAgentBootstrapExhaustedReportsUnloaded(t *testing.T) {
	e, f, _ := splitManager(t, "darwin", "persona 1.0 abc")
	defer func(w time.Duration) { bootstrapWait = w }(bootstrapWait)
	bootstrapWait = time.Millisecond
	plist := filepath.Join(e.home, "Library", "LaunchAgents", managerconf.BuiltinLabel+".plist")
	baseRun := e.run
	bootstraps := 0
	e.run = func(ctx context.Context, name string, args ...string) (string, error) {
		if name == "launchctl" && len(args) > 0 && args[0] == "bootstrap" {
			bootstraps++
			return "Bootstrap failed: 5: Input/output error\n", errors.New("exit status 5")
		}
		return baseRun(ctx, name, args...)
	}

	err := e.rebootstrapBuiltinAgent(context.Background(), "gui/501", managerconf.BuiltinLabel, plist, true)
	if err == nil {
		t.Fatalf("want an error when bootstrap always refuses; calls %v", f.calls)
	}
	msg := err.Error()
	for _, want := range []string{
		"the agent " + managerconf.BuiltinLabel + " is now unloaded",
		"Bootstrap failed: 5",
		"launchctl bootstrap gui/501 " + plist,
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q missing %q", msg, want)
		}
	}
	if bootstraps != bootstrapTries {
		t.Fatalf("bootstrap attempts = %d, want %d", bootstraps, bootstrapTries)
	}
}
