package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/update"
)

// The built-in manager's own service in `personad hub setup` (docs/assistant/managers.md "The built-in manager as its
// own service"). A new install's hub.json says assistant.mode service, so the hub never starts the built-in manager;
// an existing hub's stays as it is unless --manager-service. Setup then makes the one-time code (as `persona-hub
// manager-code` does) and runs `<root>/bin/personad manager install --builtin --join <the hub on loopback>` with the
// code in its environment: the manager's program keeps a binding that works or trades the code, and writes its
// manager.json and its own unit (persona-manager-assistant.service, or the launchd agent com.persona.manager.assistant)
// itself; the hub writes neither. Last, setup waits until the hub has it on the bus. A switch of an existing hub
// (--manager-service) is checked with the manager's program first, and undone when it cannot be finished: the hub
// starts its child again, so the built-in manager is never left with nothing to run it.

// canManagerService: setup installs services here, and so the built-in manager's own service too: a Mac, or Linux
// with a systemd user instance (without one the service step stops and says to rerun with --no-service).
func (e *setupEnv) canManagerService(ctx context.Context) bool {
	if e.o.noService || e.isInsideContainer() {
		return false
	}
	switch e.goos {
	case "darwin":
		return true
	case "linux":
		return e.userSystemd(ctx)
	}
	return false
}

// userSystemd: systemctl --user works here.
func (e *setupEnv) userSystemd(ctx context.Context) bool {
	if _, err := e.lookPath("systemctl"); err != nil {
		return false
	}
	return e.systemctl(ctx, "show-environment") == nil
}

// noManagerServiceWhy says why canManagerService is false.
func (e *setupEnv) noManagerServiceWhy(ctx context.Context) string {
	switch {
	case e.o.noService:
		return "--no-service"
	case e.isInsideContainer():
		return i18n.T(e.l, "hub-setup.why_container")
	case e.goos == "linux" && !e.userSystemd(ctx):
		return i18n.T(e.l, "hub-setup.why_no_systemd")
	}
	return i18n.T(e.l, "hub-setup.why_no_service", i18n.Args{"os": e.goos})
}

// freshManagerMode is a new install's assistant.mode: service when setup installs the built-in manager's service
// (service true), else the default (child). A mode already in the file stays, but for --manager-service (force),
// which asks for service over a child written there. assistant.external is left alone: the built-in manager runs
// elsewhere then.
func freshManagerMode(o *jsonObject, service, force bool) error {
	a, err := o.Object("assistant")
	if err != nil {
		return err
	}
	if a == nil {
		a = &jsonObject{}
	}
	var external bool
	if raw, ok := a.Get("external"); ok && json.Unmarshal(raw, &external) == nil && external {
		return nil
	}
	var mode string
	if raw, ok := a.Get("mode"); ok {
		_ = json.Unmarshal(raw, &mode)
	}
	if !service || mode == AssistantModeService || (mode != "" && !force) {
		return nil
	}
	if err := a.Set("mode", AssistantModeService); err != nil {
		return err
	}
	o.SetObject("assistant", a)
	return nil
}

// toManagerService sets an existing hub's assistant.mode to service (--manager-service); changed false when it was.
// Before it changes anything, the manager's program that will run the service says it can be installed here (an
// older one does not know how: the hub would be left with no built-in manager).
func (e *setupEnv) toManagerService(ctx context.Context) (changed bool, err error) {
	var mode string
	if raw, err := readHubJSON(e.root); err == nil {
		if a, err := raw.Object("assistant"); err == nil && a != nil {
			if m, ok := a.Get("mode"); ok {
				_ = json.Unmarshal(m, &mode)
			}
		}
	}
	// The binary the service step will run: personad, or an older layout's compat.DaemonBinary it links personad to.
	bin := filepath.Join(e.root, "bin", "personad")
	if _, err := os.Stat(bin); err != nil {
		bin = filepath.Join(e.root, "bin", compat.DaemonBinary)
	}
	if _, statErr := os.Stat(bin); statErr == nil && mode != AssistantModeService {
		if out, err := e.run(ctx, []string{"PERSONA_HOME=" + e.root}, bin, managerconf.BuiltinCheckArgs()...); err != nil {
			why := lastLine(string(out))
			if why == "" {
				why = err.Error()
			}
			return false, e.fail("config", i18n.T(e.l, "hub-setup.manager_check_failed", i18n.Args{"error": why}),
				i18n.T(e.l, "hub-setup.manager_check_failed_next", i18n.Args{"bin": bin}))
		}
	}
	err = editHubJSON(e.root, func(o *jsonObject) error {
		a, err := o.Object("assistant")
		if err != nil {
			return err
		}
		if a == nil {
			a = &jsonObject{}
		}
		var external bool
		if raw, ok := a.Get("external"); ok && json.Unmarshal(raw, &external) == nil && external {
			return errManagerExternal
		}
		var mode string
		if raw, ok := a.Get("mode"); ok {
			_ = json.Unmarshal(raw, &mode)
		}
		if mode == AssistantModeService {
			return nil
		}
		changed, e.prevMode = true, mode
		if err := a.Set("mode", AssistantModeService); err != nil {
			return err
		}
		o.SetObject("assistant", a)
		return nil
	})
	switch {
	case errors.Is(err, errManagerExternal):
		return false, e.fail("config", i18n.T(e.l, "hub-setup.manager_external"),
			i18n.T(e.l, "hub-setup.manager_external_next", i18n.Args{"path": e.hubJSON()}))
	case err != nil:
		return false, e.fail("config", e.writeFailed(e.hubJSON(), err), i18n.T(e.l, "hub-setup.check_permissions"))
	}
	e.switched = changed
	return changed, nil
}

// undoSwitch puts assistant.mode back as it was before this run's --manager-service, takes away the built-in
// manager's service as far as it got (its binding stays; the hub's child gets a token of its own), and restarts the
// hub so that it starts its child again. It says what it did.
func (e *setupEnv) undoSwitch(ctx context.Context, bin string) string {
	err := editHubJSON(e.root, func(o *jsonObject) error {
		a, err := o.Object("assistant")
		if err != nil || a == nil {
			return err
		}
		if e.prevMode == "" {
			a.Del("mode")
		} else if err := a.Set("mode", e.prevMode); err != nil {
			return err
		}
		o.SetObject("assistant", a)
		return nil
	})
	if err != nil {
		return i18n.T(e.l, "hub-setup.undo_failed", i18n.Args{"error": err.Error()})
	}
	e.switched = false
	_, _ = e.run(ctx, []string{"PERSONA_HOME=" + e.root}, bin, "manager", "uninstall", "--builtin")
	if e.hubRestart == nil {
		return i18n.T(e.l, "hub-setup.undo_done")
	}
	if err := e.hubRestart(ctx); err != nil {
		return i18n.T(e.l, "hub-setup.undo_restart_failed", i18n.Args{"error": err.Error()})
	}
	return i18n.T(e.l, "hub-setup.undo_restarted")
}

var errManagerExternal = errors.New("assistant.external")

// managerLog is where the built-in manager's service logs, for the lines setup prints.
func (e *setupEnv) managerLog() string {
	if e.goos == "darwin" {
		return i18n.T(e.l, "hub-setup.manager_log_file", i18n.Args{"path": filepath.Join(managerconf.DefaultDir(e.root), "manager.log")})
	}
	return i18n.T(e.l, "hub-setup.manager_log_journal", i18n.Args{"service": managerconf.BuiltinService})
}

// builtinManager is setup's manager step.
func (e *setupEnv) builtinManager(ctx context.Context, cfg *setupConfig) error {
	a := cfg.Assistant
	bin := filepath.Join(e.root, "bin", "personad")
	switch {
	case a.External:
		e.report("manager", true, i18n.T(e.l, "hub-setup.manager_external_ok"), "")
		return nil
	case a.StartsBuiltin():
		next := ""
		if e.canManagerService(ctx) {
			next = i18n.T(e.l, "hub-setup.manager_child_next")
		}
		e.report("manager", true, i18n.T(e.l, "hub-setup.manager_child"), next)
		return nil
	case !a.ServiceBound():
		e.report("manager", false, i18n.T(e.l, "hub-setup.manager_mode_unknown", i18n.Args{"mode": a.Mode}),
			i18n.T(e.l, "hub-setup.manager_mode_unknown_next", i18n.Args{"path": e.hubJSON()}))
		return nil
	case !e.canManagerService(ctx) && e.builtinOnline(ctx, cfg.Config):
		e.report("manager", true, i18n.T(e.l, "hub-setup.manager_service_running", i18n.Args{"why": e.noManagerServiceWhy(ctx)}), "")
		return nil
	case !e.canManagerService(ctx):
		// Nothing runs the built-in manager here unless the user does: a problem, with both ways out.
		e.report("manager", false, i18n.T(e.l, "hub-setup.manager_service_unattended", i18n.Args{"why": e.noManagerServiceWhy(ctx)}),
			i18n.T(e.l, "hub-setup.manager_service_unattended_next", i18n.Args{"url": managerconf.LocalHubURL(cfg.Listen), "bin": bin}))
		return nil
	}
	retry := i18n.T(e.l, "hub-setup.manager_retry_switched")
	if !e.switched {
		// (a switch an earlier run made is not known here: the way back is said every time)
		retry = i18n.T(e.l, "hub-setup.manager_retry")
	}
	code, err := e.builtinCode(ctx, cfg.Config)
	if err != nil {
		detail := i18n.T(e.l, "hub-setup.manager_code_failed", i18n.Args{"error": err.Error()})
		if e.switched {
			detail += e.sep() + e.undoSwitch(ctx, bin)
		}
		return e.fail("manager", detail, retry)
	}
	// The code goes in the environment, never on the command line: any user here can read that while it runs, and
	// the hub trades this code from its own machine without another credential. One the program did not trade (it
	// kept a binding that works, or stopped first) is voided after.
	programBefore := e.builtinProgram()
	_, _, wasActive := e.builtinActiveService(ctx)
	out, err := e.run(ctx, []string{"PERSONA_HOME=" + e.root, managerconf.BuiltinCodeEnv + "=" + code},
		bin, managerconf.BuiltinInstallArgs(managerconf.LocalHubURL(cfg.Listen))...)
	_ = e.voidCode(ctx, cfg.Config, code)
	if err != nil {
		why := lastLine(string(out))
		if why == "" {
			why = err.Error()
		}
		detail := i18n.T(e.l, "hub-setup.manager_install_failed", i18n.Args{"error": why})
		if e.switched {
			detail += e.sep() + e.undoSwitch(ctx, bin)
		}
		return e.fail("manager", detail, retry)
	}
	unit := managerconf.BuiltinService
	if e.goos == "darwin" {
		unit = managerconf.BuiltinLabel
	}
	programAfter := e.builtinProgram()
	programSwitched := programBefore != "" && programAfter != "" && resolvedPath(programBefore) != resolvedPath(programAfter)
	restartedForBinary := strings.Contains(string(out), managerconf.BuiltinRestartedNewVersion)
	if !restartedForBinary && !programSwitched && wasActive && programAfter != "" {
		if activeName, printOut, active := e.builtinActiveService(ctx); active {
			restarted, rerr := e.restartStaleBuiltinManager(ctx, cfg.Config, activeName, printOut, programAfter)
			if rerr != nil {
				var unloaded *managerUnloadedError
				var desktop *managerDesktopError
				switch {
				case errors.As(rerr, &unloaded):
					detail := i18n.T(e.l, "hub-setup.manager_unloaded", i18n.Args{
						"unit": unloaded.unit, "domain": unloaded.domain, "plist": unloaded.plist, "error": unloaded.cause,
					})
					return e.fail("manager", detail, e.managerLog())
				case errors.As(rerr, &desktop):
					detail := i18n.T(e.l, "hub-setup.manager_desktop_required", i18n.Args{
						"manager": desktop.manager, "unit": desktop.unit, "domain": desktop.domain, "plist": desktop.plist,
					})
					return e.fail("manager", detail, e.managerLog())
				default:
					return e.fail("manager", i18n.T(e.l, "hub-setup.manager_restart_failed", i18n.Args{"unit": unit, "error": rerr.Error()}), e.managerLog())
				}
			}
			restartedForBinary = restarted
		}
	}
	note := ""
	switch {
	case programSwitched && wasActive:
		note = e.sep() + i18n.T(e.l, "hub-setup.switched_restarted_it", i18n.Args{"program": filepath.Base(programAfter)})
	case programSwitched:
		note = e.sep() + i18n.T(e.l, "hub-setup.switched", i18n.Args{"program": filepath.Base(programAfter)})
	case restartedForBinary:
		note = e.sep() + i18n.T(e.l, "hub-setup.manager_updated")
	}
	wantVersion := ""
	if restartedForBinary && programAfter != "" {
		wantVersion = e.binaryVersion(ctx, programAfter)
	}
	wait := e.managerWait
	deadline := time.Now().Add(wait)
	for {
		if e.builtinOnlineVersion(ctx, cfg.Config, wantVersion) {
			e.report("manager", true, i18n.T(e.l, "hub-setup.manager_online", i18n.Args{"unit": unit})+note, "")
			return nil
		}
		if !time.Now().Before(deadline) || ctx.Err() != nil {
			break
		}
		e.sleep(time.Second)
	}
	// The hub runs and the phone can pair: say what is wrong and go on (its service keeps trying).
	// (said every time: a switch an earlier run made is not known here)
	next := e.managerLog() + e.sep() + i18n.T(e.l, "hub-setup.manager_back_to_child")
	e.report("manager", false, i18n.T(e.l, "hub-setup.manager_offline", i18n.Args{"unit": unit, "count": int(wait.Seconds())})+note, next)
	return nil
}

// binaryVersion returns the first line of `<path> version -v`, or "" when unavailable.
func (e *setupEnv) binaryVersion(ctx context.Context, path string) string {
	out, err := e.programVersion(ctx, path)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(line)
}

// restartStaleBuiltinManager checks whether the running built-in manager service is on a deleted/replaced
// executable, a different version than programAfter, or a changed binary hash, and restarts it if so.
func (e *setupEnv) restartStaleBuiltinManager(ctx context.Context, cfg *Config, activeName, printOut, programAfter string) (bool, error) {
	stamp := managerconf.BuiltinServiceStamp(e.root)
	sum, stampChanged, hasBin := update.BinaryStampChanged(stamp, programAfter)
	var liveStale, liveCurrent bool
	switch e.goos {
	case "linux":
		if out, err := e.run(ctx, nil, "systemctl", "--user", "show", "-p", "MainPID", "--value", activeName); err == nil {
			if pid, perr := strconv.Atoi(strings.TrimSpace(string(out))); perr == nil && pid > 0 {
				inspect := e.inspectPID
				if inspect == nil {
					inspect = update.InspectLinuxProcessExe
				}
				if exe, deleted, info, ok := inspect(pid); ok {
					liveStale, liveCurrent = update.LinuxExecutableState(exe, deleted, info, programAfter, false)
				}
			}
		}
	case "darwin":
		if pid, prog := update.ParseLaunchdRunningPID(printOut); pid > 0 {
			if lsofOut, err := e.run(ctx, nil, "/usr/sbin/lsof", "-a", "-p", strconv.Itoa(pid), "-d", "txt", "-F0fiDn"); err == nil {
				liveStale, liveCurrent = update.LaunchdExecutableState(string(lsofOut), programAfter, prog)
			}
		}
	}
	versionStale := false
	if !liveStale {
		if m, ok := e.builtinStatus(ctx, cfg); ok && m.Online && m.Deploy == AssistantModeService && m.Version != "" {
			if wantVer := e.binaryVersion(ctx, programAfter); wantVer != "" && m.Version != wantVer {
				versionStale = true
			}
		}
	}
	if !liveStale && !versionStale && (liveCurrent || !hasBin || !stampChanged) {
		if liveCurrent && sum != "" {
			update.WriteBinaryStamp(stamp, sum)
		}
		return false, nil
	}
	var out []byte
	var err error
	switch e.goos {
	case "darwin":
		// Re-bootstrap instead of kickstart: kickstart keeps launchd's stale launch constraint after the binary is
		// replaced, so a later crash is exit 78 (EX_CONFIG) and launchd cannot respawn the manager.
		err = e.restartDarwinManager(ctx, activeName)
	default:
		out, err = e.run(ctx, nil, "systemctl", "--user", "restart", activeName)
	}
	if err != nil {
		if line := setupFirstLine(string(out)); line != "" {
			return false, errors.New(line)
		}
		return false, err
	}
	update.WriteBinaryStamp(stamp, sum)
	return true, nil
}

// darwinBootstrapTries caps launchctl bootstrap attempts after a bootout (or an already-absent job). bootout is
// asynchronous and launchd can still be tearing the old job down, so bootstrap briefly fails (5: Input/output error).
// The backoff schedule below spends just under darwinBootstrapDeadline; the cap also keeps tests whose sleep seam is
// a no-op bounded instead of spinning until the wall-clock deadline.
const darwinBootstrapTries = 12

// darwinBootstrapDeadline bounds the whole re-bootstrap once the manager job is known to be out. A successful bootout
// (or one reporting the job absent) leaves nothing for kickstart to find, so the whole remaining budget is bootstrap.
const darwinBootstrapDeadline = 10 * time.Second

// darwinBootstrapBackoff is the wait before bootstrap retry `retry` (1-based): 200ms doubling, capped at 1s.
func darwinBootstrapBackoff(retry int) time.Duration {
	d := 200 * time.Millisecond * time.Duration(1<<(retry-1))
	if d > time.Second {
		return time.Second
	}
	return d
}

// managerUnloadedError is the terminal failure of restartDarwinManager once the job was booted out (or found
// absent) and bootstrap never took: the agent is unloaded. builtinManager renders the localized recovery
// instruction from the fields. contextErr carries ctx.Err() when the retry loop stopped for cancellation, so
// errors.Is(err, context.Canceled) still holds.
type managerUnloadedError struct {
	unit       string
	domain     string
	plist      string
	cause      string
	contextErr error
}

func (e *managerUnloadedError) Error() string {
	return fmt.Sprintf("the manager agent %s is unloaded and launchctl bootstrap %s %s kept failing (%s); reload it with launchctl bootstrap %s %s",
		e.unit, e.domain, e.plist, e.cause, e.domain, e.plist)
}

func (e *managerUnloadedError) Unwrap() error { return e.contextErr }

// managerDesktopError means launchctl's manager is not the Mac desktop session (over ssh it answers "Background"),
// where bootout can take the agent away and bootstrap refuse to load it again. The stale launch constraint still
// needs the bootout+bootstrap pair, run from Terminal on the Mac; builtinManager localizes that instruction.
type managerDesktopError struct {
	manager string
	unit    string
	domain  string
	plist   string
}

func (e *managerDesktopError) Error() string {
	return fmt.Sprintf("this is not a session of the Mac's desktop (launchd's manager here: %s); refresh the stale launch constraint with launchctl bootout %s/%s; launchctl bootstrap %s %s from Terminal on the Mac",
		e.manager, e.domain, e.unit, e.domain, e.plist)
}

// macManagerOutsideDesktop reports whether launchctl's manager is a session other than the Mac's Aqua desktop
// (typically "Background" over ssh). launchd there may boot the agent out and then refuse bootstrap into
// gui/<uid>; an answer that says nothing does not refuse, matching persona-link node switch's macOutsideDesktop
// (server/cmd/persona-link/nodeswitch.go).
func (e *setupEnv) macManagerOutsideDesktop(ctx context.Context) (string, bool) {
	if e.goos != "darwin" {
		return "", false
	}
	out, err := e.run(ctx, nil, "launchctl", "managername")
	if err != nil {
		return "", false
	}
	name := strings.TrimSpace(string(out))
	return name, name != "" && name != "Aqua"
}

// restartDarwinManager restarts the stale built-in manager by booting its launchd agent out and bootstrapping its
// plist back, which refreshes the launch constraint launchd captured when the job was loaded. Without a plist, or
// when bootout fails for another reason (the job is still loaded), it falls back to the kickstart -k the restart used
// before. Once bootout succeeded or the job was already absent, kickstart cannot recover an unloaded job, so the
// bounded deadline is spent on bootstrap and a final failure says the agent is unloaded and names the bootstrap command.
func (e *setupEnv) restartDarwinManager(ctx context.Context, activeName string) error {
	domain := "gui/" + strconv.Itoa(e.uid)
	target := domain + "/" + activeName
	plist := e.agentPlist(activeName)
	kickstart := func() error {
		out, err := e.run(ctx, nil, "launchctl", "kickstart", "-k", target)
		if err == nil {
			return nil
		}
		if line := setupFirstLine(string(out)); line != "" {
			return errors.New(line)
		}
		return err
	}
	if _, err := os.Stat(plist); err != nil {
		return kickstart() // no plist to bootstrap from: kickstart is all there is
	}
	if name, outside := e.macManagerOutsideDesktop(ctx); outside {
		return &managerDesktopError{manager: name, unit: activeName, domain: domain, plist: plist}
	}
	// A bootout on an already-unloaded job is fine; any other bootout error leaves the job loaded, so kickstart.
	if out, err := e.run(ctx, nil, "launchctl", "bootout", target); err != nil && !launchctlJobAbsent(string(out), err) {
		return kickstart()
	}
	deadline := time.Now().Add(darwinBootstrapDeadline)
	bootstrapFirst := ""
	for try := 0; try < darwinBootstrapTries; try++ {
		if try > 0 {
			if err := ctx.Err(); err != nil {
				return &managerUnloadedError{unit: activeName, domain: domain, plist: plist, cause: bootstrapFirst, contextErr: err}
			}
			wait := darwinBootstrapBackoff(try)
			if left := time.Until(deadline); wait > left {
				wait = left
			}
			if wait > 0 {
				e.sleep(wait)
			}
		}
		out, err := e.run(ctx, nil, "launchctl", "bootstrap", domain, plist)
		if err == nil {
			return nil
		}
		if bootstrapFirst == "" {
			if line := setupFirstLine(string(out)); line != "" {
				bootstrapFirst = line
			} else {
				bootstrapFirst = err.Error()
			}
		}
		if !time.Now().Before(deadline) {
			break
		}
	}
	// The job was booted out (or already absent) and bootstrap never took: kickstart would only fail with "Could not
	// find service". Say the agent is unloaded and name the command that loads it again; carry ctx.Err() when the loop
	// ended on cancellation so errors.Is(err, context.Canceled) still holds.
	return &managerUnloadedError{unit: activeName, domain: domain, plist: plist, cause: bootstrapFirst, contextErr: ctx.Err()}
}

// launchctlAbsentExit matches the exact exit codes launchctl uses for a job that is not loaded, at the end of an error
// string ("exit status 3"). The trailing anchor matters: the bare substring "exit status 3" also matches 30-39/3xx,
// e.g. 37 (operation already in progress), which is not "absent".
var launchctlAbsentExit = regexp.MustCompile(`exit status (3|113)$`)

// launchctlJobAbsent reports whether launchctl says the job is not loaded (a bootout of an already-out job).
func launchctlJobAbsent(out string, err error) bool {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && (exitErr.ExitCode() == 3 || exitErr.ExitCode() == 113) {
		return true
	}
	msg := strings.ToLower(out + " " + err.Error())
	if launchctlAbsentExit.MatchString(msg) {
		return true
	}
	return strings.Contains(msg, "no such process") ||
		strings.Contains(msg, "not loaded") ||
		strings.Contains(msg, "could not find service")
}

// builtinProgram is the program the built-in manager's service runs, under its name or its former one: its unit as
// the user's systemd reads it, or its launchd agent; "" for none.
func (e *setupEnv) builtinProgram() string {
	id := assistantwire.AssistantID
	if e.goos == "darwin" {
		for _, label := range []string{managerconf.BuiltinLabel, compat.LegacyManagerLabel(id)} {
			if job, ok := readLaunchdJob(filepath.Join(e.home, "Library", "LaunchAgents", label+".plist")); ok && len(job.args) > 0 {
				return homePath(job.args[0], e.home)
			}
		}
		return ""
	}
	for _, unit := range []string{managerconf.BuiltinService + ".service", compat.LegacyManagerUnit(id)} {
		if p := e.unitProgram(unit); p != "" {
			return p
		}
	}
	return ""
}

// builtinActiveService returns the active service name (systemd unit or launchd label), any launchctl print
// output on macOS, and whether the built-in manager's service is running under its current or former name.
func (e *setupEnv) builtinActiveService(ctx context.Context) (name, printOut string, active bool) {
	id := assistantwire.AssistantID
	if e.goos == "darwin" {
		for _, label := range []string{managerconf.BuiltinLabel, compat.LegacyManagerLabel(id)} {
			if out, err := e.run(ctx, nil, "launchctl", "print", "gui/"+strconv.Itoa(e.uid)+"/"+label); err == nil {
				return label, string(out), true
			}
		}
		return "", "", false
	}
	for _, unit := range []string{managerconf.BuiltinService + ".service", compat.LegacyManagerUnit(id)} {
		if _, err := e.run(ctx, nil, "systemctl", "--user", "is-active", "--quiet", unit); err == nil {
			return unit, "", true
		}
	}
	return "", "", false
}

// builtinStatus reads the built-in manager's entry from GET /api/v1/managers on loopback.
func (e *setupEnv) builtinStatus(ctx context.Context, cfg *Config) (managerInfo, bool) {
	client, done := loopbackClient()
	defer done()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, managerconf.CLIHubURL(cfg.Listen)+"/api/v1/managers", nil)
	if err != nil {
		return managerInfo{}, false
	}
	req.Header = managerconf.CLIHubHeaders(req.URL.Path, cfg.Token)
	resp, err := client.Do(req)
	if err != nil {
		return managerInfo{}, false
	}
	defer resp.Body.Close()
	var body struct {
		Managers []managerInfo `json:"managers"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body) != nil {
		return managerInfo{}, false
	}
	for _, m := range body.Managers {
		if m.ID == assistantwire.AssistantID {
			return m, true
		}
	}
	return managerInfo{}, false
}

// builtinOnline: the hub has the built-in manager on its bus as a service of its own (GET /api/v1/managers, from
// loopback: loopbackClient).
func (e *setupEnv) builtinOnline(ctx context.Context, cfg *Config) bool {
	return e.builtinOnlineVersion(ctx, cfg, "")
}

// builtinOnlineVersion is builtinOnline, additionally requiring the connected manager's reported version to match
// wantVersion when both are non-empty.
func (e *setupEnv) builtinOnlineVersion(ctx context.Context, cfg *Config, wantVersion string) bool {
	m, ok := e.builtinStatus(ctx, cfg)
	if !ok || !m.Online || m.Deploy != AssistantModeService {
		return false
	}
	if wantVersion != "" && m.Version != "" && m.Version != wantVersion {
		return false
	}
	return true
}

// builtinCode makes a one-time code (10 minutes) that binds the built-in manager's own service to the hub of cfg, in
// its database: `persona-hub manager-code` and setup.
func builtinCode(ctx context.Context, cfg *Config) (string, time.Time, error) {
	if cfg.DatabaseURL == "" {
		return "", time.Time{}, errors.New("hub.json has no database_url")
	}
	database, err := db.Open(ctx, cfg.DatabaseURL, db.HubSet)
	if err != nil {
		return "", time.Time{}, err
	}
	defer database.Close()
	h := &Hub{cfg: cfg, store: database, logger: log.New(io.Discard, "", 0)}
	return h.newInstallCode(ctx, assistantwire.AssistantID, "助手") // i18n-ignore: its identity's name, as assistant-token gives it
}

// voidBuiltinCode voids the built-in manager's code when it is still good (not traded): ExpireManagerInstallCode.
func voidBuiltinCode(ctx context.Context, cfg *Config, code string) error {
	if cfg.DatabaseURL == "" || code == "" {
		return nil
	}
	database, err := db.Open(ctx, cfg.DatabaseURL, db.HubSet)
	if err != nil {
		return err
	}
	defer database.Close()
	_, err = database.ExpireManagerInstallCode(ctx, hashToken(code))
	return err
}

// lastLine is the last line of s with text.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
