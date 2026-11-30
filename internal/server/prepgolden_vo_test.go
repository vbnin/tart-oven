package server

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// prepVOStubs stand in for the commands the macOS 27.3 branch of
// prepGoldenImageScript runs. Every stub first appends "<name> <args>" to
// $STUB_LOG (see prepVOStubPrefix), so a test can see which commands ran, in order.
var prepVOStubs = map[string]string{
	"sw_vers": `echo "$STUB_MACOS"`,
	"osascript": `case "$*" in
  *"output muted of"*) echo "${STUB_AUDIO_MUTED:-false}"; exit 0 ;;
  *"content of last phrase"*|*"text under cursor"*)
    if [ "${VO_ANSWER:-yes}" = never ]; then exec /bin/sleep 600; fi
    # VO_FAST_FAIL=yes: VoiceOver answers with error -1728 until the script has killed it.
    # VO_FAST_FAIL=always: it never answers.
    if [ "${VO_FAST_FAIL:-no}" = always ] || { [ "${VO_FAST_FAIL:-no}" = yes ] && ! grep -q "^killall VoiceOver$" "$STUB_LOG"; }; then
      echo "Can't get content of last phrase. (-1728)" >&2
      exit 1
    fi ;;
  *"giving up after"*)
    case "$*" in
      *'{"Done"}'*)
        # The Welcome popup the script waits on. STUB_DONE picks the answer:
        # done (default), gaveup, or hang (never answers, for the signal test).
        if [ -n "${PREP_POPUP_PID_FILE:-}" ]; then echo $$ > "$PREP_POPUP_PID_FILE"; fi
        case "${STUB_DONE:-done}" in
          gaveup) echo "gave up:true"; echo "Done popup gave up" >> "$STUB_LOG" ;;
          hang) exec /bin/sleep 600 ;;
          *) /bin/sleep "${STUB_DONE_DELAY:-0}"; echo "button returned:Done, gave up:false"; echo "Done popup answered" >> "$STUB_LOG" ;;
        esac ;;
      *)
        if [ -n "${PREP_POPUP_PID_FILE:-}" ]; then echo $$ > "$PREP_POPUP_PID_FILE"; exec /bin/sleep 600; fi ;;
    esac ;;
esac
exit 0`,
	"open": `case "$*" in
  *"VoiceOver Utility"*) if [ "${STUB_TICK:-0}" = 1 ]; then touch "$PREP_GATE_FILE"; fi ;;
esac
exit 0`,
	"defaults": `if [ "$1" = read ]; then echo admin; fi
exit 0`,
	"sleep":   `exit 0`,
	"killall": `exit 0`,
	// VoiceOver is running when the test says so (STUB_VO_RUNNING=1) until the script
	// acts on it. After that the last open, killall or quit in the stub log decides.
	"pgrep": `if [ "$*" = "-x VoiceOver" ]; then
  last=$(grep -E '^(open -a VoiceOver|killall (-9 )?VoiceOver|osascript -e tell application "VoiceOver" to quit)$' "$STUB_LOG" | tail -n 1)
  case "$last" in
    "open -a VoiceOver") exit 0 ;;
    "") if [ "${STUB_VO_RUNNING:-0}" = 1 ]; then exit 0; fi ;;
  esac
fi
exit 1`,
}

const prepVOStubPrefix = "#!/bin/bash\necho \"$(basename \"$0\") $*\" >> \"$STUB_LOG\"\n"

type prepVORun struct {
	code     int
	output   string        // stdout and stderr of the script
	calls    string        // every stub call, in order
	steps    string        // the script's own log
	exitWait time.Duration // signal tests: time from the signal to the script's exit
}

// runPrepVOScript runs prepGoldenImageScript under bash with stubbed system
// commands. Everything lives in a temp dir (gate file, logs, stubs), so nothing
// touches the host's /tmp, /private/var or a real VoiceOver. The timeouts are
// shrunk so the poll loops finish in seconds.
func runPrepVOScript(t *testing.T, macOS string, gateExists bool, extraEnv ...string) prepVORun {
	t.Helper()
	cmd, out, stubLog, scriptLog := prepVOCommand(t, macOS, gateExists, extraEnv...)
	run := prepVORun{}
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("running the script: %v", err)
		}
		run.code = ee.ExitCode()
	}
	run.output = out.String()
	calls, _ := os.ReadFile(stubLog)
	steps, _ := os.ReadFile(scriptLog)
	run.calls, run.steps = string(calls), string(steps)
	return run
}

// killPrepVOGroup kills the script's process group (the script, its stubs and
// any detached popup) and waits until no member is left, or 5 s pass.
func killPrepVOGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	pgid := -cmd.Process.Pid
	_ = syscall.Kill(pgid, syscall.SIGKILL)
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pgid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
}

// prepVOCommand sets up the stubs and returns the script's command, unstarted,
// with its output buffer and the stub and script log paths.
func prepVOCommand(t *testing.T, macOS string, gateExists bool, extraEnv ...string) (*exec.Cmd, *bytes.Buffer, string, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range prepVOStubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(prepVOStubPrefix+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := filepath.Join(dir, "prep.sh")
	if err := os.WriteFile(script, []byte(prepGoldenImageScript), 0o755); err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(dir, "VoiceOverAppleScriptEnabled")
	if gateExists {
		if err := os.WriteFile(gate, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stubLog := filepath.Join(dir, "calls.log")
	scriptLog := filepath.Join(dir, "prep.log")

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, "/bin/bash", script)
	cmd.Env = append(os.Environ(),
		"PATH="+bin+":"+os.Getenv("PATH"),
		"STUB_LOG="+stubLog,
		"STUB_MACOS="+macOS,
		"PREP_GATE_FILE="+gate,
		"PREP_GOLDEN_LOG="+scriptLog,
		"PREP_STEP1_TIMEOUT=2",
		"PREP_STEP2_TIMEOUT=2",
		"PREP_STEP3_TIMEOUT=2",
		"PREP_POLL1=1",
		"PREP_POLL2=1",
		"PREP_CHECK_TIMEOUT=1",
		"PREP_VERIFY_TIMEOUT=1",
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	// Own process group, so the cleanup in runPrepVOSignal can reach every stub
	// the script started (watchdogs and popups inherit the group).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// Registered after t.TempDir, so it runs before the temp dir is removed. The
	// success path starts a final popup in the background that is never waited on;
	// its stub still appends to the stub log, so the group must be gone first.
	t.Cleanup(func() { killPrepVOGroup(cmd) })
	out := &bytes.Buffer{}
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd, out, stubLog, scriptLog
}

func TestPrepVOVersionBelow273StaysOnOldFlow(t *testing.T) {
	for _, v := range []string{"27.2", "26.6.2"} {
		t.Run(v, func(t *testing.T) {
			// VO_ANSWER=never: if the VoiceOver flow ran, it would hang and fail.
			r := runPrepVOScript(t, v, false, "VO_ANSWER=never")
			if strings.Contains(r.calls, "VoiceOver") {
				t.Fatalf("VoiceOver flow ran on %s:\n%s", v, r.calls)
			}
			if strings.Contains(r.steps, "Step 1 of 3") {
				t.Fatalf("27.3 steps logged on %s:\n%s", v, r.steps)
			}
			if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
				t.Fatalf("old flow on %s: exit %d, output:\n%s", v, r.code, r.output)
			}
		})
	}
}

func TestPrepVOGateFileSkipsStepOne(t *testing.T) {
	r := runPrepVOScript(t, "27.3.0", true)
	if strings.Contains(r.calls, "Utilities/VoiceOver Utility.app") {
		t.Fatalf("step 1 opened VoiceOver Utility although the gate file exists:\n%s", r.calls)
	}
	if !strings.Contains(r.steps, "Step 1 of 3 skipped") {
		t.Fatalf("no skip line in the log:\n%s", r.steps)
	}
	if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
}

func TestPrepVOStepsRunInOrderAndEndReady(t *testing.T) {
	// STUB_TICK=1: opening VoiceOver Utility creates the gate file, as a human
	// ticking the box would. VoiceOver answers at once.
	r := runPrepVOScript(t, "27.3.0", false, "STUB_TICK=1")
	if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	i1 := strings.Index(r.steps, "Step 1 of 3")
	i2 := strings.Index(r.steps, "Step 2 of 3")
	i3 := strings.Index(r.steps, "Step 3 of 3")
	if i1 < 0 || i1 >= i2 || i2 >= i3 {
		t.Fatalf("steps out of order (1@%d 2@%d 3@%d):\n%s", i1, i2, i3, r.steps)
	}
	for _, want := range []string{
		"defaults write com.apple.VoiceOver4/default SCREnableAppleScript -bool true",
		"Utilities/VoiceOver Utility.app",
		`tell application "VoiceOver" to tell vo cursor to get text under cursor`,
		`tell application "VoiceOver" to quit`,
	} {
		if !strings.Contains(r.calls, want) {
			t.Errorf("missing call %q in:\n%s", want, r.calls)
		}
	}
}

func TestPrepVONotReadyWhenVoiceOverNeverAnswers(t *testing.T) {
	r := runPrepVOScript(t, "27.3.0", true, "VO_ANSWER=never")
	if r.code != 1 || !strings.Contains(r.output, "RESULT=NOT_READY") || strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, want 1 with RESULT=NOT_READY only; output:\n%s", r.code, r.output)
	}
	if !strings.Contains(r.steps, "Step 3 of 3 timed out") {
		t.Fatalf("no timeout line for step 3:\n%s", r.steps)
	}
}

func TestPrepVOWelcomePopupTellsPeopleToWait30Seconds(t *testing.T) {
	r := runPrepVOScript(t, "27.3.0", true)
	if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	found := false
	for _, line := range strings.Split(r.calls, "\n") {
		if strings.Contains(line, "(Step 2 of 3)") && strings.Contains(line, `{"Done"}`) {
			found = true
			if !strings.Contains(line, "30 seconds") {
				t.Fatalf("step 2 popup lacks the 30 second wait text:\n%s", line)
			}
		}
	}
	if !found {
		t.Fatalf("no step 2 popup with a Done button:\n%s", r.calls)
	}
}

func TestPrepVOAllowPopupShowsAfterDoneAndBeforeFirstCheck(t *testing.T) {
	r := runPrepVOScript(t, "27.3.0", true)
	if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	done := strings.Index(r.calls, `{"Done"}`)
	answered := strings.Index(r.calls, "Done popup answered")
	allow := strings.Index(r.calls, "tart-guest-agent")
	check := strings.Index(r.calls, "content of last phrase")
	if done < 0 || answered < 0 || allow < 0 || check < 0 || !(done < answered && answered < allow && allow < check) {
		t.Fatalf("want Done popup (%d) < Done answered (%d) < Allow popup (%d) < first AppleScript check (%d):\n%s", done, answered, allow, check, r.calls)
	}
	if strings.Contains(r.calls, "Checking VoiceOver") {
		t.Fatalf("the old step 3 popup is still shown:\n%s", r.calls)
	}
}

func TestPrepVOGaveUpWelcomePopupEndsNotReady(t *testing.T) {
	pidFile := popupPIDFile(t)
	r := runPrepVOScript(t, "27.3.0", true, "STUB_DONE=gaveup", "PREP_POPUP_PID_FILE="+pidFile)
	if r.code != 1 || !strings.Contains(r.output, "RESULT=NOT_READY") || strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, want 1 with RESULT=NOT_READY only; output:\n%s", r.code, r.output)
	}
	if !strings.Contains(r.steps, "Step 2 of 3 timed out") {
		t.Fatalf("no timeout line for step 2:\n%s", r.steps)
	}
	if strings.Contains(r.calls, "tart-guest-agent") || strings.Contains(r.calls, "content of last phrase") {
		t.Fatalf("the Allow step ran after the Welcome popup gave up:\n%s", r.calls)
	}
	if !strings.Contains(r.calls, prepVOQuitVoiceOver) {
		t.Fatalf("VoiceOver was started by the script but not quit after give-up:\n%s", r.calls)
	}
	if !strings.Contains(r.calls, prepVOUnmute) {
		t.Fatalf("sound not restored after give-up:\n%s", r.calls)
	}
	assertPopupGone(t, pidFile)
}

func TestPrepVOIsMacOS273OrLater(t *testing.T) {
	for v, want := range map[string]bool{
		"27.3": true, "27.3.0": true, "27.3.1": true, "27.10": true, "28.0": true, "30": true, " 27.3\n": true,
		"27.2": false, "27.2.9": false, "26.6.2": false, "": false, "abc": false, "27.3.x": false,
	} {
		if got := isMacOS273OrLater(v); got != want {
			t.Errorf("isMacOS273OrLater(%q) = %v, want %v", v, got, want)
		}
	}
}

// readinessVOManager is a guest whose sw_vers answers macOS and whose VoiceOver
// gate file exists or not. Every exec is logged to the returned path, so a test
// can see whether the System Events probe ran. The gate file itself is never
// touched: the stub only answers the test command for it.
func readinessVOManager(t *testing.T, macOS string, gateExists bool) (*Manager, string) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "calls.log")
	gate := "no"
	if gateExists {
		gate = "yes"
	}
	m := newAgentOnlyManager(t, `echo "$*" >> "`+logPath+`"
case "$*" in
  *autoLoginUser*) echo admin ;;
  *sw_vers*) echo `+macOS+` ;;
  *VoiceOverAppleScriptEnabled*) echo `+gate+` ;;
  *osascript*) exit 0 ;;
esac
exit 0`)
	return m, logPath
}

func TestPrepVOReadiness273GateFileDecidesAccessibility(t *testing.T) {
	for _, tc := range []struct {
		gate bool
		want string
	}{{true, "granted"}, {false, "not_granted"}} {
		t.Run(map[bool]string{true: "gate present", false: "gate absent"}[tc.gate], func(t *testing.T) {
			m, logPath := readinessVOManager(t, "27.3.0", tc.gate)
			got := m.checkEnrollReadiness(t.Context(), "vm")
			if got.Accessibility != tc.want {
				t.Fatalf("accessibility = %q, want %q", got.Accessibility, tc.want)
			}
			calls, _ := os.ReadFile(logPath)
			if strings.Contains(string(calls), "System Events") {
				t.Fatalf("System Events probe ran on 27.3.0:\n%s", calls)
			}
		})
	}
}

func TestPrepVOReadinessBelow273KeepsTheSystemEventsProbe(t *testing.T) {
	m, logPath := readinessVOManager(t, "26.6.2", false)
	got := m.checkEnrollReadiness(t.Context(), "vm")
	if got.Accessibility != "granted" {
		t.Fatalf("accessibility = %q, want granted from the System Events probe", got.Accessibility)
	}
	calls, _ := os.ReadFile(logPath)
	if !strings.Contains(string(calls), "System Events") {
		t.Fatalf("System Events probe did not run on 26.6.2:\n%s", calls)
	}
	if strings.Contains(string(calls), "VoiceOverAppleScriptEnabled") {
		t.Fatalf("gate file probe ran on 26.6.2:\n%s", calls)
	}
}

func TestPrepVOReadinessUnknownVersionKeepsTheSystemEventsProbe(t *testing.T) {
	// sw_vers fails, so the version is unknown and the old probe must run.
	m := newAgentOnlyManager(t, `case "$*" in
  *sw_vers*) exit 1 ;;
  *osascript*) exit 1 ;;
esac
exit 0`)
	if got := m.checkEnrollReadiness(t.Context(), "vm"); got.Accessibility != "not_granted" {
		t.Fatalf("accessibility = %q, want not_granted from the old probe", got.Accessibility)
	}
}

func TestPrepVOQuitsVoiceOverUtilityBeforeStartingVoiceOver(t *testing.T) {
	r := runPrepVOScript(t, "27.3.0", false, "STUB_TICK=1")
	if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	quit := strings.Index(r.calls, `tell application "VoiceOver Utility" to quit`)
	open := strings.Index(r.calls, "open -a VoiceOver")
	if quit < 0 || open < 0 || quit > open {
		t.Fatalf("VoiceOver Utility quit at %d, open -a VoiceOver at %d; want quit first:\n%s", quit, open, r.calls)
	}
}

func TestPrepVOMutesSoundDuringVoiceOverAndRestoresIt(t *testing.T) {
	r := runPrepVOScript(t, "27.3.0", false, "STUB_TICK=1")
	if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	mute := strings.Index(r.calls, "osascript -e set volume output muted true")
	open := strings.Index(r.calls, "open -a VoiceOver")
	unmute := strings.Index(r.calls, "osascript -e set volume without output muted")
	if mute < 0 || open < 0 || unmute < 0 || mute > open || open > unmute {
		t.Fatalf("want mute (%d) < open -a VoiceOver (%d) < un-mute (%d):\n%s", mute, open, unmute, r.calls)
	}
}

func TestPrepVOUnmutesSoundWhenStepTwoTimesOut(t *testing.T) {
	r := runPrepVOScript(t, "27.3.0", true, "VO_ANSWER=never")
	if r.code != 1 || !strings.Contains(r.output, "RESULT=NOT_READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	mute := strings.Index(r.calls, "osascript -e set volume output muted true")
	open := strings.Index(r.calls, "open -a VoiceOver")
	unmute := strings.Index(r.calls, "osascript -e set volume without output muted")
	if mute < 0 || open < 0 || unmute < 0 || mute > open || open > unmute {
		t.Fatalf("want mute (%d) < open -a VoiceOver (%d) < un-mute (%d) on timeout:\n%s", mute, open, unmute, r.calls)
	}
}

func TestPrepVOLeavesSoundMutedWhenItWasAlreadyMuted(t *testing.T) {
	r := runPrepVOScript(t, "27.3.0", false, "STUB_TICK=1", "STUB_AUDIO_MUTED=true")
	if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	if strings.Contains(r.calls, "osascript -e set volume without output muted") {
		t.Fatalf("sound was un-muted although it was muted before the run:\n%s", r.calls)
	}
}

func TestPrepVOOutputHasNoTerminatedLines(t *testing.T) {
	// The normal run and the step 2 timeout both kill background jobs. Bash
	// reports a killed job as "line N: PID Terminated: 15 ..." unless it is reaped.
	for name, args := range map[string][]string{
		"normal":       {"STUB_TICK=1"},
		"step 2 timed": {"VO_ANSWER=never"},
	} {
		t.Run(name, func(t *testing.T) {
			gate := name == "step 2 timed"
			r := runPrepVOScript(t, "27.3.0", gate, args...)
			// "Terminated: " is bash's job report. The bare word can also come from
			// the test name in the temp dir path, so it is not used.
			if strings.Contains(r.output, "Terminated: ") {
				t.Fatalf("output has a bash Terminated line:\n%s", r.output)
			}
		})
	}
}

const (
	prepVOQuitVoiceOver = `tell application "VoiceOver" to quit`
	prepVOUnmute        = "osascript -e set volume without output muted"
)

// popupPIDFile returns a path the stubbed step popup writes its pid to. The
// popup is a sleep, so a test can tell whether the script killed it.
func popupPIDFile(t *testing.T) string {
	t.Helper()
	pidFile := filepath.Join(t.TempDir(), "popup.pid")
	t.Cleanup(func() {
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return pidFile
}

// popupAlive reports whether pid is a live process. A zombie (exited, not yet
// reaped by its parent) counts as gone.
func popupAlive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	st, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false
	}
	return !strings.HasPrefix(strings.TrimSpace(string(st)), "Z")
}

// assertPopupGone fails if the last step popup is still alive after the script
// exited. It polls for up to 3 s, so a process that is still being reaped is not
// reported as a leak.
func assertPopupGone(t *testing.T, pidFile string) {
	t.Helper()
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("no step popup was started: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("bad popup pid %q: %v", b, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for popupAlive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("step popup pid %d is still running after the script exited", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// runPrepVOSignal starts the script and waits until its Welcome popup (the one
// step 2 waits on) has recorded its pid, so the script is blocked in that wait.
// It sends sig and returns the run, with exitWait set to the time from the
// signal to the script's exit. The script runs in its own process group; the
// group is killed in cleanup, after the test's assertions, so a stub that the
// script leaked is still seen by assertPopupGone. Callers pass STUB_DONE=hang.
func runPrepVOSignal(t *testing.T, sig syscall.Signal, pidFile string, extraEnv ...string) prepVORun {
	t.Helper()
	cmd, out, stubLog, scriptLog := prepVOCommand(t, "27.3.0", true, extraEnv...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	deadline := time.Now().Add(20 * time.Second)
	for {
		popup, _ := os.ReadFile(pidFile)
		if strings.TrimSpace(string(popup)) != "" {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("script never showed the step 2 popup:\n%s", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	sent := time.Now()
	if err := cmd.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
	run := prepVORun{}
	if err := cmd.Wait(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("waiting for the script: %v", err)
		}
		run.code = ee.ExitCode()
	}
	run.exitWait = time.Since(sent)
	run.output = out.String()
	calls, _ := os.ReadFile(stubLog)
	steps, _ := os.ReadFile(scriptLog)
	run.calls, run.steps = string(calls), string(steps)
	return run
}

func TestPrepVOFailureQuitsVoiceOverItStarted(t *testing.T) {
	pidFile := popupPIDFile(t)
	// Step 3 times out. VoiceOver was not running before the script opened it.
	r := runPrepVOScript(t, "27.3.0", true, "VO_ANSWER=never", "PREP_POPUP_PID_FILE="+pidFile)
	if r.code != 1 || !strings.Contains(r.output, "RESULT=NOT_READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	if !strings.Contains(r.calls, prepVOQuitVoiceOver) {
		t.Fatalf("VoiceOver was started by the script but not quit on failure:\n%s", r.calls)
	}
	assertPopupGone(t, pidFile)
	if !strings.Contains(r.calls, prepVOUnmute) {
		t.Fatalf("sound not restored on failure:\n%s", r.calls)
	}
}

// A VoiceOver that was running at login is restarted by the script, so the script
// owns it and quits it on failure.
func TestPrepVOFailureQuitsVoiceOverItRestarted(t *testing.T) {
	pidFile := popupPIDFile(t)
	r := runPrepVOScript(t, "27.3.0", true, "VO_ANSWER=never", "STUB_VO_RUNNING=1", "PREP_POPUP_PID_FILE="+pidFile)
	if r.code != 1 || !strings.Contains(r.output, "RESULT=NOT_READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	if strings.LastIndex(r.calls, prepVOQuitVoiceOver) < strings.LastIndex(r.calls, "open -a VoiceOver") {
		t.Fatalf("the script restarted VoiceOver but did not quit it after the restart on failure:\n%s", r.calls)
	}
	assertPopupGone(t, pidFile)
}

func TestPrepVORunningVoiceOverIsRestartedBeforeOpen(t *testing.T) {
	// VoiceOver is already up at login, so its AppleScript interface is off. The
	// script must quit and kill it before it opens VoiceOver again.
	r := runPrepVOScript(t, "27.3.0", false, "STUB_TICK=1", "STUB_VO_RUNNING=1")
	if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	quit := strings.Index(r.calls, prepVOQuitVoiceOver)
	kill := strings.Index(r.calls, "killall VoiceOver")
	open := strings.Index(r.calls, "open -a VoiceOver")
	if quit < 0 || kill < 0 || open < 0 || quit > open || kill > open {
		t.Fatalf("want quit (%d) and killall (%d) before open -a VoiceOver (%d):\n%s", quit, kill, open, r.calls)
	}
	if !strings.Contains(r.steps, "VoiceOver was already running; restarting it so it reads the AppleScript setting") {
		t.Fatalf("no restart line in the log:\n%s", r.steps)
	}
	// The script started this VoiceOver, so the run ends by quitting it.
	if strings.LastIndex(r.calls, prepVOQuitVoiceOver) < strings.LastIndex(r.calls, "open -a VoiceOver") {
		t.Fatalf("the restarted VoiceOver was not quit at the end:\n%s", r.calls)
	}
}

func TestPrepVONotRunningVoiceOverIsNotKilled(t *testing.T) {
	r := runPrepVOScript(t, "27.3.0", false, "STUB_TICK=1")
	if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	if strings.Contains(r.calls, "killall") {
		t.Fatalf("VoiceOver was not running at start, but the script killed something:\n%s", r.calls)
	}
	if strings.Contains(r.steps, "already running") {
		t.Fatalf("restart line logged although VoiceOver was not running:\n%s", r.steps)
	}
}

func TestPrepVOFastErrorsRestartVoiceOverOnce(t *testing.T) {
	// VO_FAST_FAIL=yes: each check fails at once with -1728 until VoiceOver is killed.
	r := runPrepVOScript(t, "27.3.0", false, "STUB_TICK=1", "VO_FAST_FAIL=yes")
	if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	if n := strings.Count(r.calls, "killall VoiceOver"); n != 1 {
		t.Fatalf("killall VoiceOver %d times, want exactly one restart:\n%s", n, r.calls)
	}
	kill := strings.Index(r.calls, "killall VoiceOver")
	if n := strings.Count(r.calls[:kill], "content of last phrase"); n != 3 {
		t.Fatalf("%d checks failed before the restart, want 3:\n%s", n, r.calls)
	}
	if n := strings.Count(r.steps, "VoiceOver scripting is not active yet; restarting VoiceOver"); n != 1 {
		t.Fatalf("restart line logged %d times, want 1:\n%s", n, r.steps)
	}
}

func TestPrepVOFastErrorsThatNeverClearEndNotReady(t *testing.T) {
	r := runPrepVOScript(t, "27.3.0", true, "VO_FAST_FAIL=always")
	if r.code != 1 || !strings.Contains(r.output, "RESULT=NOT_READY") || strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, want 1 with RESULT=NOT_READY only; output:\n%s", r.code, r.output)
	}
	if n := strings.Count(r.calls, "killall VoiceOver"); n != 1 {
		t.Fatalf("killall VoiceOver %d times, want exactly one restart:\n%s", n, r.calls)
	}
	if !strings.Contains(r.steps, "VoiceOver scripting is not active yet; restarting VoiceOver") {
		t.Fatalf("no restart line:\n%s", r.steps)
	}
	if !strings.Contains(r.steps, "VoiceOver answered with an error, not with a prompt (scripting is not active)") {
		t.Fatalf("no error line in the timeout log:\n%s", r.steps)
	}
}

func TestPrepVOHangingCheckNeverRestartsVoiceOver(t *testing.T) {
	// The Allow prompt is pending, so each check hangs until CHECK_TIMEOUT. That is
	// a wait, not an error, and must never trigger the restart.
	r := runPrepVOScript(t, "27.3.0", true, "VO_ANSWER=never")
	if r.code != 1 || !strings.Contains(r.output, "RESULT=NOT_READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	if strings.Contains(r.calls, "killall") {
		t.Fatalf("a check that hangs restarted VoiceOver:\n%s", r.calls)
	}
	if strings.Contains(r.steps, "restarting VoiceOver") || strings.Contains(r.steps, "answered with an error") {
		t.Fatalf("hanging checks logged as fast failures:\n%s", r.steps)
	}
}

// prepVORunWithTimeoutFunc returns the run_with_timeout function from the script,
// so the test runs the same code the script runs.
func prepVORunWithTimeoutFunc(t *testing.T) string {
	t.Helper()
	const head, tail = "  run_with_timeout() {\n", "\n  }\n"
	i := strings.Index(prepGoldenImageScript, head)
	if i < 0 {
		t.Fatal("run_with_timeout is not in the script")
	}
	j := strings.Index(prepGoldenImageScript[i:], tail)
	if j < 0 {
		t.Fatal("run_with_timeout has no closing brace")
	}
	return prepGoldenImageScript[i : i+j+len(tail)]
}

// TestPrepVORunWithTimeoutFlagsHangsUnderLoad runs the script's run_with_timeout
// while sixteen CPU-bound loops compete for the cores. A command that outlives its
// limit must always give RWT_TIMED_OUT=1 with status 143, and one that finishes in
// time must give 0 with status 0. The race is between the watcher and the main
// shell, so the load is what makes it show. With the old helper it missed about
// 1 in 150 kills on the test host; a passing run is not proof of the fix.
func TestPrepVORunWithTimeoutFlagsHangsUnderLoad(t *testing.T) {
	body := "for n in $(seq 1 16); do while :; do :; done & done\n" +
		"trap 'kill $(jobs -p) 2>/dev/null' EXIT\n" +
		prepVORunWithTimeoutFunc(t) + "\n" +
		"for i in $(seq 1 300); do\n" +
		"  run_with_timeout 0.05 /bin/sleep 30\n" +
		"  echo \"hang rc=$? timed=$RWT_TIMED_OUT\"\n" +
		"  run_with_timeout 10 /usr/bin/true\n" +
		"  echo \"fast rc=$? timed=$RWT_TIMED_OUT\"\n" +
		"done\n"
	out, err := exec.Command("/bin/bash", "-c", body).CombinedOutput()
	if err != nil {
		t.Fatalf("running the helper: %v\n%s", err, out)
	}
	var hang, fast []string
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "hang "):
			hang = append(hang, line)
		case strings.HasPrefix(line, "fast "):
			fast = append(fast, line)
		}
	}
	if len(hang) != 300 || len(fast) != 300 {
		t.Fatalf("want 300 hang and 300 fast lines, got %d and %d:\n%s", len(hang), len(fast), out)
	}
	for _, line := range hang {
		if line != "hang rc=143 timed=1" {
			t.Errorf("a command past its limit was not flagged: %q\n%s", line, out)
		}
	}
	for _, line := range fast {
		if line != "fast rc=0 timed=0" {
			t.Errorf("a command in time was flagged, or failed: %q\n%s", line, out)
		}
	}
}

func TestPrepVOSignalsCleanUpAndExit(t *testing.T) {
	for _, tc := range []struct {
		name string
		sig  syscall.Signal
		code int
	}{
		{"SIGTERM", syscall.SIGTERM, 143},
		{"SIGHUP", syscall.SIGHUP, 129},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pidFile := popupPIDFile(t)
			// STUB_DONE=hang: the Welcome popup never answers, so only the signal can end the wait.
			r := runPrepVOSignal(t, tc.sig, pidFile, "PREP_POPUP_PID_FILE="+pidFile, "STUB_DONE=hang")
			if r.exitWait > 10*time.Second {
				t.Fatalf("%s took %v to exit while waiting on the popup, want prompt", tc.name, r.exitWait)
			}
			if r.code != tc.code {
				t.Fatalf("exit %d, want %d; output:\n%s", r.code, tc.code, r.output)
			}
			if !strings.Contains(r.calls, prepVOQuitVoiceOver) {
				t.Fatalf("VoiceOver was started by the script but not quit on %s:\n%s", tc.name, r.calls)
			}
			assertPopupGone(t, pidFile)
			if n := strings.Count(r.calls, prepVOUnmute); n != 1 {
				t.Fatalf("sound restored %d times on %s, want once:\n%s", n, tc.name, r.calls)
			}
		})
	}
}

func TestPrepVOSuccessQuitsVoiceOverOnce(t *testing.T) {
	r := runPrepVOScript(t, "27.3.0", false, "STUB_TICK=1")
	if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
		t.Fatalf("exit %d, output:\n%s", r.code, r.output)
	}
	if n := strings.Count(r.calls, prepVOQuitVoiceOver); n != 1 {
		t.Fatalf("VoiceOver quit %d times on success, want 1:\n%s", n, r.calls)
	}
}

// prepVOPopupTexts returns the text of every display dialog in the stub log.
func prepVOPopupTexts(calls string) []string {
	const prefix, suffix = `display dialog "`, `" with title`
	var texts []string
	for _, line := range strings.Split(calls, "\n") {
		i := strings.Index(line, prefix)
		if i < 0 {
			continue
		}
		rest := line[i+len(prefix):]
		if j := strings.Index(rest, suffix); j >= 0 {
			texts = append(texts, rest[:j])
		}
	}
	return texts
}

// The 27.3 branch must not name a version in anything a person reads, so it
// reads the same on later releases. The guest's real version may appear in the
// log line that prints it (sw_vers), so it is removed from log lines first.
func TestPrepVOUserTextNamesNoVersion(t *testing.T) {
	for _, v := range []string{"28.1", "27.3.0"} {
		t.Run(v, func(t *testing.T) {
			r := runPrepVOScript(t, v, false, "STUB_TICK=1")
			if r.code != 0 || !strings.Contains(r.output, "RESULT=READY") {
				t.Fatalf("want RESULT=READY, got exit %d:\n%s", r.code, r.output)
			}
			const final = "This base VM is ready for macOS auto enroll."
			popups := prepVOPopupTexts(r.calls)
			if !slices.Contains(popups, final) {
				t.Fatalf("final popup %q not found; popups: %q", final, popups)
			}
			for _, text := range popups {
				if strings.Contains(text, "27.3") {
					t.Errorf("popup names a version: %q", text)
				}
			}
			for _, line := range strings.Split(r.steps, "\n") {
				if strings.Contains(strings.ReplaceAll(line, v, ""), "27.3") {
					t.Errorf("log line names a version: %q", line)
				}
			}
			if !strings.Contains(r.steps, "macOS "+v+": using the VoiceOver setup flow") {
				t.Errorf("log does not print the guest version %s:\n%s", v, r.steps)
			}
			if !strings.Contains(r.steps, "base VM is ready for macOS auto enroll") {
				t.Errorf("final log line missing:\n%s", r.steps)
			}
		})
	}
}
