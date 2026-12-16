package hub

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/update"
)

func fakeHubWithManagerVersion(t *testing.T, token *string, getInfo func() managerInfo) int {
	t.Helper()
	mux := http.NewServeMux()
	auth := func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer "+*token }
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, map[string]any{"ok": true}) })
	mux.HandleFunc("GET /api/v1/endpoints", func(w http.ResponseWriter, r *http.Request) {
		if !auth(r) {
			w.WriteHeader(401)
			return
		}
		writeJSON(w, map[string]any{"endpoints": []any{}})
	})
	mux.HandleFunc("POST /api/v1/auth/pair-codes", func(w http.ResponseWriter, r *http.Request) {
		if !auth(r) {
			w.WriteHeader(401)
			return
		}
		writeJSON(w, map[string]any{"token": "jp_test", "url": "http://hub.example.com:1", "expires_at": time.Now().Add(10 * time.Minute)})
	})
	mux.HandleFunc("GET /api/v1/managers", func(w http.ResponseWriter, r *http.Request) {
		if !auth(r) {
			w.WriteHeader(401)
			return
		}
		writeJSON(w, map[string]any{"managers": []managerInfo{getInfo()}})
	})
	mux.HandleFunc("POST /api/v1/admin/setup-code", func(w http.ResponseWriter, r *http.Request) {
		writeErrCode(w, 409, "already_set", errors.New("set"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	_, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(p)
	return port
}

func setupServiceModeLinux(t *testing.T, getInfo func() managerInfo) (*setupEnv, *fakeCommands, string) {
	t.Helper()
	home := setupTestHome(t)
	token := "t"
	port := fakeHubWithManagerVersion(t, &token, getInfo)
	cmds := &fakeCommands{replies: map[string]fakeReply{
		"loginctl show-user":         {out: "yes\n"},
		"systemctl --user is-active": {},
	}}
	e, _ := testSetupEnv(t, home, setupOptions{listen: ":" + strconv.Itoa(port), tls: ":18662", json: true}, cmds, "systemctl", "loginctl")
	e.managerWait = time.Second
	file := `{"token":"t","listen":":` + strconv.Itoa(port) + `","database_url":"postgres://x","machines":[{"id":"r1","name":"r1","kind":"ssh"}],"assistant":{"mode":"service"}}`
	if err := os.WriteFile(filepath.Join(e.root, "hub.json"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	pm := filepath.Join(e.root, "bin", "persona-manager")
	if err := os.WriteFile(pm, []byte("#!/bin/sh\n# v2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	unitDir := e.unitDir()
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := "[Service]\nExecStart=\"" + pm + "\" assistant\n"
	if err := os.WriteFile(filepath.Join(unitDir, managerconf.BuiltinService+".service"), []byte(unit), 0o644); err != nil {
		t.Fatal(err)
	}
	return e, cmds, pm
}

// When `manager install --builtin` restarts the built-in manager service for a new version, `hub setup`
// reports it in every language, does not restart it a second time, and waits until the new version connects.
func TestSetupReportsBuiltinManagerRestartedByInstall(t *testing.T) {
	for _, tc := range []struct {
		lang i18n.Lang
		want string
	}{
		{i18n.En, "the built-in manager has a new version, so it was restarted"},
		{i18n.ZhHans, "内置管理者换了新版本，重启了它"},
		{i18n.Ja, "内蔵マネージャーが新しいバージョンになったため、再起動しました"},
	} {
		t.Run(string(tc.lang), func(t *testing.T) {
			var mu sync.Mutex
			polls := 0
			e, cmds, pm := setupServiceModeLinux(t, func() managerInfo {
				mu.Lock()
				defer mu.Unlock()
				polls++
				ver := "v1"
				if polls >= 2 {
					ver = "v2"
				}
				return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service", Version: ver}
			})
			e.l = tc.lang
			installPrefix := filepath.Join(e.root, "bin", "personad") + " manager install --builtin"
			cmds.replies[installPrefix] = fakeReply{
				out: "Binding: kept.\nService: systemd user unit persona-manager-assistant.service, " + managerconf.BuiltinRestartedNewVersion + ".\n",
			}
			cmds.replies[pm+" version -v"] = fakeReply{out: "v2\nchannel release, build 2\n"}

			out := e.out.(interface{ String() string })
			if err := e.setup(context.Background()); err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			if cmds.called("systemctl --user restart " + managerconf.BuiltinService) {
				t.Fatalf("hub setup restarted manager a second time: %v", cmds.calls)
			}
			s := setupSteps(t, out.String())["manager"]
			if !s.OK || !strings.Contains(s.Detail, tc.want) {
				t.Fatalf("manager step = %+v, want %q", s, tc.want)
			}
			mu.Lock()
			gotPolls := polls
			mu.Unlock()
			if gotPolls < 2 {
				t.Fatalf("polls = %d, expected wait until manager reported v2", gotPolls)
			}
		})
	}
}

// Fallback in `hub setup` when `manager install --builtin` did not restart the active service itself:
// deleted running exe, stale inode, version mismatch, and hash change each trigger a restart and report it,
// while a confirmed current executable does not spuriously restart.
func TestSetupRestartsStaleBuiltinManagerLinux(t *testing.T) {
	t.Run("deleted running exe", func(t *testing.T) {
		e, cmds, pm := setupServiceModeLinux(t, func() managerInfo {
			return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service"}
		})
		sum, _ := update.FileSHA256(pm)
		update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(e.root), sum)
		cmds.replies["systemctl --user show -p MainPID --value "+managerconf.BuiltinService+".service"] = fakeReply{out: "9001\n"}
		e.inspectPID = func(pid int) (string, bool, os.FileInfo, bool) {
			if pid != 9001 {
				return "", false, nil, false
			}
			return pm, true, nil, true
		}
		out := e.out.(interface{ String() string })
		if err := e.setup(context.Background()); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		if !cmds.called("systemctl --user restart " + managerconf.BuiltinService + ".service") {
			t.Fatalf("deleted manager exe not restarted: %v", cmds.calls)
		}
		if s := setupSteps(t, out.String())["manager"]; !s.OK || !strings.Contains(s.Detail, "内置管理者换了新版本，重启了它") {
			t.Fatalf("manager step = %+v", s)
		}
	})

	t.Run("version mismatch", func(t *testing.T) {
		var mu sync.Mutex
		restarted := false
		e, cmds, pm := setupServiceModeLinux(t, func() managerInfo {
			mu.Lock()
			defer mu.Unlock()
			ver := "v1"
			if restarted {
				ver = "v2"
			}
			return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service", Version: ver}
		})
		sum, _ := update.FileSHA256(pm)
		update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(e.root), sum)
		cmds.replies[pm+" version -v"] = fakeReply{out: "v2\nchannel release, build 2\n"}
		e.run = func(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
			if name == "systemctl" && len(args) >= 3 && args[1] == "restart" && args[2] == managerconf.BuiltinService+".service" {
				mu.Lock()
				restarted = true
				mu.Unlock()
			}
			return cmds.run(ctx, env, name, args...)
		}
		out := e.out.(interface{ String() string })
		if err := e.setup(context.Background()); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		if !cmds.called("systemctl --user restart " + managerconf.BuiltinService + ".service") {
			t.Fatalf("version mismatch did not restart manager: %v", cmds.calls)
		}
		if s := setupSteps(t, out.String())["manager"]; !s.OK || !strings.Contains(s.Detail, "内置管理者换了新版本，重启了它") {
			t.Fatalf("manager step = %+v", s)
		}
	})

	t.Run("binary hash changed then unchanged on rerun", func(t *testing.T) {
		e, cmds, pm := setupServiceModeLinux(t, func() managerInfo {
			return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service"}
		})
		update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(e.root), "old-hash")
		out := e.out.(interface {
			String() string
			Reset()
		})
		if err := e.setup(context.Background()); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		if !cmds.called("systemctl --user restart " + managerconf.BuiltinService + ".service") {
			t.Fatalf("changed hash did not restart manager: %v", cmds.calls)
		}
		if s := setupSteps(t, out.String())["manager"]; !s.OK || !strings.Contains(s.Detail, "内置管理者换了新版本，重启了它") {
			t.Fatalf("manager step = %+v", s)
		}

		// Second run: hash now matches, no restart and no "restarted" clause.
		cmds.calls = nil
		out.Reset()
		if err := e.setup(context.Background()); err != nil {
			t.Fatalf("rerun: %v\n%s", err, out.String())
		}
		if cmds.called("systemctl --user restart " + managerconf.BuiltinService) {
			t.Fatalf("unchanged rerun restarted manager: %v", cmds.calls)
		}
		if s := setupSteps(t, out.String())["manager"]; !s.OK || strings.Contains(s.Detail, "换了新版本") {
			t.Fatalf("unchanged manager step = %+v", s)
		}
		_ = pm
	})

	t.Run("confirmed current exe does not restart", func(t *testing.T) {
		e, cmds, pm := setupServiceModeLinux(t, func() managerInfo {
			return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service"}
		})
		update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(e.root), "stale-stamp")
		curInfo, err := os.Stat(pm)
		if err != nil {
			t.Fatal(err)
		}
		cmds.replies["systemctl --user show -p MainPID --value "+managerconf.BuiltinService+".service"] = fakeReply{out: "9002\n"}
		e.inspectPID = func(int) (string, bool, os.FileInfo, bool) {
			return pm, false, curInfo, true
		}
		out := e.out.(interface{ String() string })
		if err := e.setup(context.Background()); err != nil {
			t.Fatalf("%v\n%s", err, out.String())
		}
		if cmds.called("systemctl --user restart " + managerconf.BuiltinService) {
			t.Fatalf("current manager exe should not restart: %v", cmds.calls)
		}
	})

	t.Run("restart failure stops setup", func(t *testing.T) {
		e, cmds, pm := setupServiceModeLinux(t, func() managerInfo {
			return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service"}
		})
		cmds.replies["systemctl --user show -p MainPID --value "+managerconf.BuiltinService+".service"] = fakeReply{out: "9003\n"}
		cmds.replies["systemctl --user restart "+managerconf.BuiltinService+".service"] = fakeReply{err: true, out: "Failed to restart unit\n"}
		e.inspectPID = func(int) (string, bool, os.FileInfo, bool) {
			return pm, true, nil, true
		}
		out := e.out.(interface{ String() string })
		if err := e.setup(context.Background()); !errors.Is(err, ErrSetupStopped) {
			t.Fatalf("err = %v, want ErrSetupStopped\n%s", err, out.String())
		}
		if s := setupSteps(t, out.String())["manager"]; s.OK || !strings.Contains(s.Detail, "Failed to restart unit") {
			t.Fatalf("manager step = %+v", s)
		}
	})
}

func TestSetupRestartsStaleBuiltinManagerLaunchd(t *testing.T) {
	home := setupTestHome(t)
	token := "t"
	port := fakeHubWithManagerVersion(t, &token, func() managerInfo {
		return managerInfo{ID: "assistant", Builtin: true, Online: true, Deploy: "service"}
	})
	cmds := &fakeCommands{replies: map[string]fakeReply{}}
	e, out := testSetupEnv(t, home, setupOptions{listen: ":" + strconv.Itoa(port), tls: ":18662", json: true}, cmds)
	e.goos, e.uid = "darwin", 501
	e.managerWait = time.Second
	file := `{"token":"t","listen":":` + strconv.Itoa(port) + `","database_url":"postgres://x","machines":[{"id":"r1","name":"r1","kind":"ssh"}],"assistant":{"mode":"service"}}`
	if err := os.WriteFile(filepath.Join(e.root, "hub.json"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	pm := filepath.Join(e.root, "bin", "persona-manager")
	if err := os.WriteFile(pm, []byte("#!/bin/sh\n# v2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	agents := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>Label</key><string>` + managerconf.BuiltinLabel + `</string>
  <key>ProgramArguments</key><array><string>` + pm + `</string><string>assistant</string></array>
</dict></plist>
`
	if err := os.WriteFile(filepath.Join(agents, managerconf.BuiltinLabel+".plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}

	// Case 1: launchctl print + lsof sees a stale inode -> bootout + bootstrap the plist (not kickstart), and reports restart.
	info, err := os.Stat(pm)
	if err != nil {
		t.Fatal(err)
	}
	dev, ino, ok := update.FileDevIno(info)
	if !ok {
		t.Skip("no unix dev/ino metadata")
	}
	target := "gui/501/" + managerconf.BuiltinLabel
	plistPath := filepath.Join(agents, managerconf.BuiltinLabel+".plist")
	sum, _ := update.FileSHA256(pm)
	update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(e.root), sum)
	cmds.replies["launchctl print "+target] = fakeReply{
		out: fmt.Sprintf("%s = {\n\tstate = running\n\tprogram = %s\n\tpid = 8123\n}\n", target, pm),
	}
	cmds.replies["/usr/sbin/lsof -a -p 8123 -d txt -F0fiDn"] = fakeReply{
		out: fmt.Sprintf("p8123\x00\nftxt\x00D0x%x\x00i%d\x00n%s\x00\n", dev, ino+1, pm),
	}
	if err := e.setup(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !cmds.called("launchctl bootout " + target) {
		t.Fatalf("stale macOS manager not booted out: %v", cmds.calls)
	}
	if !cmds.called("launchctl bootstrap gui/501 " + plistPath) {
		t.Fatalf("stale macOS manager not bootstrapped from %s: %v", plistPath, cmds.calls)
	}
	if cmds.called("launchctl kickstart") {
		t.Fatalf("re-bootstrap must not kickstart the stale job: %v", cmds.calls)
	}
	if s := setupSteps(t, out.String())["manager"]; !s.OK || !strings.Contains(s.Detail, "内置管理者换了新版本，重启了它") {
		t.Fatalf("manager step = %+v", s)
	}

	// Case 2: lsof confirms current inode -> no restart at all even with stale stamp.
	update.WriteBinaryStamp(managerconf.BuiltinServiceStamp(e.root), "stale-stamp")
	cmds.replies["/usr/sbin/lsof -a -p 8123 -d txt -F0fiDn"] = fakeReply{
		out: fmt.Sprintf("p8123\x00\nftxt\x00D0x%x\x00i%d\x00n%s\x00\n", dev, ino, pm),
	}
	cmds.calls = nil
	out.Reset()
	if err := e.setup(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if cmds.called("launchctl kickstart") || cmds.called("launchctl bootout") || cmds.called("launchctl bootstrap") {
		t.Fatalf("current macOS manager should not be restarted: %v", cmds.calls)
	}

	// Case 3: a stale inode re-bootstrap that never takes stops setup with the zh-Hans manager_unloaded wording,
	// which names the recovery command rather than the raw English error.
	cmds.replies["/usr/sbin/lsof -a -p 8123 -d txt -F0fiDn"] = fakeReply{
		out: fmt.Sprintf("p8123\x00\nftxt\x00D0x%x\x00i%d\x00n%s\x00\n", dev, ino+1, pm),
	}
	cmds.replies["launchctl bootstrap"] = fakeReply{err: true, out: "Bootstrap failed: 5: Input/output error\n"}
	cmds.calls = nil
	out.Reset()
	if err := e.setup(context.Background()); !errors.Is(err, ErrSetupStopped) {
		t.Fatalf("want ErrSetupStopped when bootstrap keeps failing: %v\n%s", err, out)
	}
	s := setupSteps(t, out.String())["manager"]
	if s.OK {
		t.Fatalf("manager step should fail: %+v", s)
	}
	for _, want := range []string{"已卸载", "launchctl bootstrap gui/501 " + plistPath, "Bootstrap failed: 5"} {
		if !strings.Contains(s.Detail, want) {
			t.Fatalf("manager detail %q missing %q", s.Detail, want)
		}
	}

	// Case 4: launchd's manager answers Background (an ssh session): setup refuses before bootout and localizes the
	// bootout+bootstrap pair to run from the Mac's Terminal.
	cmds.replies["launchctl managername"] = fakeReply{out: "Background\n"}
	cmds.calls = nil
	out.Reset()
	if err := e.setup(context.Background()); !errors.Is(err, ErrSetupStopped) {
		t.Fatalf("want ErrSetupStopped outside the desktop session: %v\n%s", err, out)
	}
	s = setupSteps(t, out.String())["manager"]
	if s.OK {
		t.Fatalf("manager step should fail: %+v", s)
	}
	for _, want := range []string{"不是 Mac 桌面会话", "Background",
		"launchctl bootout gui/501/" + managerconf.BuiltinLabel,
		"launchctl bootstrap gui/501 " + plistPath,
		// The two commands must stay one pasteable shell line with an ASCII separator (the zh-Hans catalog once used a
		// full-width ；, which a shell would swallow into the bootout argument).
		"launchctl bootout gui/501/" + managerconf.BuiltinLabel + "; launchctl bootstrap gui/501 " + plistPath} {
		if !strings.Contains(s.Detail, want) {
			t.Fatalf("manager detail %q missing %q", s.Detail, want)
		}
	}
	if cmds.called("launchctl bootout") || cmds.called("launchctl bootstrap") {
		t.Fatalf("Background session must not bootout/bootstrap the job: %v", cmds.calls)
	}
}

// restartDarwinManager re-bootstraps the manager's launchd agent when its plist is present and falls back to
// kickstart when the plist is missing or bootstrap cannot take.
func TestRestartDarwinManagerRebootstrap(t *testing.T) {
	label := managerconf.BuiltinLabel
	wantTarget := "gui/501/" + label

	newEnv := func(t *testing.T, withPlist bool) (*setupEnv, *fakeCommands, string) {
		t.Helper()
		home := setupTestHome(t)
		cmds := &fakeCommands{replies: map[string]fakeReply{}}
		e, _ := testSetupEnv(t, home, setupOptions{json: true}, cmds)
		e.goos, e.uid = "darwin", 501
		plist := e.agentPlist(label)
		if withPlist {
			if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(plist, []byte(`<?xml version="1.0"?><plist/>`), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return e, cmds, plist
	}

	t.Run("plist present boots out then bootstraps, no kickstart", func(t *testing.T) {
		e, cmds, plist := newEnv(t, true)
		if err := e.restartDarwinManager(context.Background(), label); err != nil {
			t.Fatal(err)
		}
		want := []string{"launchctl managername", "launchctl bootout " + wantTarget, "launchctl bootstrap gui/501 " + plist}
		if len(cmds.calls) != len(want) || cmds.calls[0] != want[0] || cmds.calls[1] != want[1] || cmds.calls[2] != want[2] {
			t.Fatalf("calls = %v, want %v in order", cmds.calls, want)
		}
	})

	t.Run("bootout already absent still bootstraps", func(t *testing.T) {
		e, cmds, _ := newEnv(t, true)
		cmds.replies["launchctl bootout"] = fakeReply{err: true, out: "Boot-out failed: 3: No such process\n"}
		if err := e.restartDarwinManager(context.Background(), label); err != nil {
			t.Fatal(err)
		}
		if !cmds.called("launchctl bootstrap gui/501 ") || cmds.called("launchctl kickstart") {
			t.Fatalf("absent bootout should proceed to bootstrap: %v", cmds.calls)
		}
	})

	t.Run("other bootout error falls back to kickstart", func(t *testing.T) {
		e, cmds, _ := newEnv(t, true)
		cmds.replies["launchctl bootout"] = fakeReply{err: true, out: "Boot-out failed: 9: Permission denied\n"}
		if err := e.restartDarwinManager(context.Background(), label); err != nil {
			t.Fatal(err)
		}
		if !cmds.called("launchctl kickstart -k " + wantTarget) {
			t.Fatalf("non-absent bootout error should kickstart: %v", cmds.calls)
		}
		if cmds.called("launchctl bootstrap") {
			t.Fatalf("bootstrap must not run after a non-absent bootout error: %v", cmds.calls)
		}
	})

	t.Run("bootstrap fails twice then succeeds", func(t *testing.T) {
		e, _, _ := newEnv(t, true)
		var bootouts, bootstraps int
		e.run = func(_ context.Context, _ []string, name string, args ...string) ([]byte, error) {
			call := strings.Join(append([]string{name}, args...), " ")
			switch {
			case strings.HasPrefix(call, "launchctl bootout"):
				bootouts++
				return nil, nil
			case strings.HasPrefix(call, "launchctl bootstrap"):
				bootstraps++
				if bootstraps <= 2 {
					return []byte("Bootstrap failed: 5: Input/output error\n"), errors.New("exit status 1")
				}
				return nil, nil
			}
			return nil, nil
		}
		if err := e.restartDarwinManager(context.Background(), label); err != nil {
			t.Fatal(err)
		}
		if bootouts != 1 || bootstraps != 3 {
			t.Fatalf("bootouts=%d bootstraps=%d, want 1 and 3", bootouts, bootstraps)
		}
	})

	t.Run("missing plist kickstarts as before", func(t *testing.T) {
		e, cmds, _ := newEnv(t, false)
		if err := e.restartDarwinManager(context.Background(), label); err != nil {
			t.Fatal(err)
		}
		if !cmds.called("launchctl kickstart -k " + wantTarget) {
			t.Fatalf("missing plist should kickstart: %v", cmds.calls)
		}
		if cmds.called("launchctl bootout") || cmds.called("launchctl bootstrap") {
			t.Fatalf("missing plist must not bootout/bootstrap: %v", cmds.calls)
		}
	})

	t.Run("bootstrap always fails after bootout: no kickstart, unloaded error names the recovery command", func(t *testing.T) {
		e, cmds, plist := newEnv(t, true)
		cmds.replies["launchctl bootstrap"] = fakeReply{err: true, out: "Bootstrap failed: 5: Input/output error\n"}
		// The successful bootout already unloaded the job, so kickstart can only fail with "Could not find service".
		cmds.replies["launchctl kickstart -k"] = fakeReply{err: true, out: "kickstart: Could not find service \"gui/501/" + label + "\"\n"}
		err := e.restartDarwinManager(context.Background(), label)
		if err == nil {
			t.Fatal("want an error when bootstrap never takes after a successful bootout")
		}
		msg := err.Error()
		if !strings.Contains(msg, "unloaded") {
			t.Fatalf("error should say the manager agent is unloaded: %q", msg)
		}
		wantCmd := "launchctl bootstrap gui/501 " + plist
		if !strings.Contains(msg, wantCmd) {
			t.Fatalf("error should name the recovery command %q: %q", wantCmd, msg)
		}
		if !strings.Contains(msg, "Bootstrap failed: 5") {
			t.Fatalf("error should carry bootstrap's first line: %q", msg)
		}
		if cmds.called("launchctl kickstart") {
			t.Fatalf("kickstart must not run after a successful bootout: %v", cmds.calls)
		}
		bootstraps := strings.Count(strings.Join(cmds.calls, "\n"), "launchctl bootstrap")
		if bootstraps != darwinBootstrapTries {
			t.Fatalf("bootstraps=%d, want %d; calls %v", bootstraps, darwinBootstrapTries, cmds.calls)
		}
	})

	t.Run("cancelled context stops bootstrap retries", func(t *testing.T) {
		e, _, plist := newEnv(t, true)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		var bootstraps int
		e.run = func(ctx context.Context, env []string, name string, args ...string) ([]byte, error) {
			call := strings.Join(append([]string{name}, args...), " ")
			switch {
			case strings.HasPrefix(call, "launchctl bootout"):
				return nil, nil
			case strings.HasPrefix(call, "launchctl bootstrap"):
				bootstraps++
				return []byte("Bootstrap failed: 5: Input/output error\n"), errors.New("exit status 1")
			}
			return nil, nil
		}
		err := e.restartDarwinManager(ctx, label)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if bootstraps != 1 {
			t.Fatalf("bootstraps = %d, want the first attempt only once ctx is cancelled", bootstraps)
		}
		// The job is already unloaded, so the cancellation error must still name the recovery command.
		msg := err.Error()
		if !strings.Contains(msg, "unloaded") || !strings.Contains(msg, "launchctl bootstrap gui/501 "+plist) {
			t.Fatalf("cancellation error should say unloaded and name the recovery command: %q", msg)
		}
		var unloaded *managerUnloadedError
		if !errors.As(err, &unloaded) || !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %T, want *managerUnloadedError wrapping context.Canceled: %v", err, err)
		}
	})

	t.Run("background managername refuses before bootout", func(t *testing.T) {
		e, cmds, plist := newEnv(t, true)
		cmds.replies["launchctl managername"] = fakeReply{out: "Background\n"}
		err := e.restartDarwinManager(context.Background(), label)
		if err == nil {
			t.Fatal("want a desktop-session error for a Background managername")
		}
		var desktop *managerDesktopError
		if !errors.As(err, &desktop) {
			t.Fatalf("err = %T, want *managerDesktopError: %v", err, err)
		}
		msg := err.Error()
		for _, want := range []string{
			"Background",
			"Terminal on the Mac",
			"launchctl bootout gui/501/" + label,
			"launchctl bootstrap gui/501 " + plist,
		} {
			if !strings.Contains(msg, want) {
				t.Fatalf("error %q missing %q", msg, want)
			}
		}
		if cmds.called("launchctl bootout") || cmds.called("launchctl bootstrap") || cmds.called("launchctl kickstart") {
			t.Fatalf("must not touch the job outside the desktop session: %v", cmds.calls)
		}
	})
}

func TestDarwinBootstrapBackoffSchedule(t *testing.T) {
	want := []time.Duration{200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond, time.Second}
	for retry, w := range want {
		if got := darwinBootstrapBackoff(retry + 1); got != w {
			t.Fatalf("backoff(%d) = %v, want %v", retry+1, got, w)
		}
	}
}

// TestLaunchctlJobAbsent pins the exit-code match to exactly 3 and 113: a substring "exit status 3" would also
// classify 30-39 and 3xx (37: operation already in progress) as absent.
func TestLaunchctlJobAbsent(t *testing.T) {
	realExit := func(code int) error {
		err := exec.Command("sh", "-c", "exit "+strconv.Itoa(code)).Run()
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("exit %d gave %T: %v", code, err, err)
		}
		return err
	}
	for _, tc := range []struct {
		name string
		out  string
		err  error
		want bool
	}{
		{"plain error exit status 3", "", errors.New("exit status 3"), true},
		{"plain error exit status 113", "", errors.New("exit status 113"), true},
		{"plain error exit status 37", "", errors.New("exit status 37"), false},
		{"plain error exit status 30", "", errors.New("exit status 30"), false},
		{"plain error exit status 303", "", errors.New("exit status 303"), false},
		{"real exit 3", "Boot-out failed: 3: No such process\n", realExit(3), true},
		{"real exit 113", "", realExit(113), true},
		{"real exit 37 is in progress, not absent", "Boot-out failed: 37: Operation already in progress\n", realExit(37), false},
		{"no such process wording", "Boot-out failed: 3: No such process\n", errors.New("exit status 1"), true},
		{"not loaded wording", "Could not find service \"x\" in domain for user gui: 501\n", errors.New("exit status 113"), true},
		{"other bootout error", "Boot-out failed: 9: Permission denied\n", errors.New("exit status 1"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := launchctlJobAbsent(tc.out, tc.err); got != tc.want {
				t.Fatalf("launchctlJobAbsent(%q, %v) = %v, want %v", tc.out, tc.err, got, tc.want)
			}
		})
	}
}

// Split hub binary (`persona-hub`) upgraded without changing `personad` (or running hub exe deleted)
// restarts the hub service on both Linux systemd and macOS launchd.
func TestSetupRestartsSplitHubWhenPersonaHubChanges(t *testing.T) {
	t.Run("linux", func(t *testing.T) {
		e, cmds, bin := splitSetup(t, "persona 1.0 abc\n")
		t.Setenv("PERSONA_HUB_SOCKET", "0")
		cmds.replies["systemctl --user is-active"] = fakeReply{}
		cmds.replies["systemctl --user is-active --quiet personad.socket"] = fakeReply{err: true}
		// Initial setup installs persona-hub unit and writes both stamps.
		_ = serviceReport(t, e, &Config{Listen: ":18662"}, bin)

		// Replace only persona-hub on disk: must restart personad.service for new version.
		hubBin := filepath.Join(e.root, "bin", "persona-hub")
		if err := os.WriteFile(hubBin, []byte("#!/bin/sh\n# v2\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		cmds.calls = nil
		report := serviceReport(t, e, &Config{Listen: ":18662"}, bin)
		if !cmds.called("systemctl --user restart personad") || !strings.Contains(report, "hub 换了新版本，重启了它") {
			t.Fatalf("persona-hub update did not restart hub: calls %v\n%s", cmds.calls, report)
		}

		// Running hub exe deleted while stamps match: must still restart.
		cmds.calls = nil
		cmds.replies["systemctl --user show -p MainPID --value personad"] = fakeReply{out: "6001\n"}
		e.inspectPID = func(int) (string, bool, os.FileInfo, bool) {
			return hubBin, true, nil, true
		}
		report = serviceReport(t, e, &Config{Listen: ":18662"}, bin)
		if !cmds.called("systemctl --user restart personad") || !strings.Contains(report, "hub 换了新版本，重启了它") {
			t.Fatalf("deleted hub exe did not restart hub: calls %v\n%s", cmds.calls, report)
		}
	})

	t.Run("darwin", func(t *testing.T) {
		e, cmds, bin, setup := macSetup(t, "persona 1.0 abc\n")
		_ = setup("")
		delete(cmds.replies, "launchctl print")

		// Replace only persona-hub on disk: must kickstart com.persona.hub.
		hubBin := filepath.Join(e.root, "bin", "persona-hub")
		if err := os.WriteFile(hubBin, []byte("#!/bin/sh\n# v2\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		cmds.calls = nil
		report := setup("")
		if !cmds.called("launchctl kickstart -k gui/501/"+hubLaunchdLabel) || !strings.Contains(report, "hub 换了新版本") {
			t.Fatalf("mac persona-hub update did not kickstart hub: calls %v\n%s", cmds.calls, report)
		}
		_ = bin
	})
}
