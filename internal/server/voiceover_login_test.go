package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runVoiceOverLoginScript runs one of the login scripts with TO_AGENT_DIR set
// to dir, so the test never touches /Library/LaunchAgents. The directory is
// writable, so the script does not need sudo and reads no stdin.
func runVoiceOverLoginScript(t *testing.T, script, dir string) string {
	t.Helper()
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(voiceOverLoginBaseEnv(), "TO_AGENT_DIR="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("script exited with %v:\n%s", err, out)
	}
	return string(out)
}

// voiceOverLoginBaseEnv is the inherited environment without any TO_* or PATH
// variable the tests set themselves.
func voiceOverLoginBaseEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "PATH=") || strings.HasPrefix(kv, "TO_") || strings.HasPrefix(kv, "SUDO=") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

// installFakeSudo puts a fake sudo first on PATH. It logs each call's
// arguments (one line per call) and behaves like sudo that needs a password:
//   - "sudo -n ..." fails until a ticket exists;
//   - "sudo -S -p <empty> -v" (the priming call) reads one line from stdin and
//     creates the ticket when that line is "secret";
//   - any other "sudo -n CMD..." runs CMD with its arguments. chown only logs,
//     because the test is not root and cannot give files to root:wheel.
//
// It returns the log path and the directory to prepend to PATH.
func installFakeSudo(t *testing.T) (logPath, binDir string) {
	t.Helper()
	binDir = t.TempDir()
	logPath = filepath.Join(binDir, "sudo.log")
	ticket := filepath.Join(binDir, "ticket")
	script := `#!/bin/bash
printf '%s\n' "$*" >> '` + logPath + `'
case " $* " in
  *" -v "*)
    IFS= read -r pw
    if [ "$pw" = secret ]; then : > '` + ticket + `'; exit 0; fi
    exit 1 ;;
esac
if [ "$1" = -n ]; then
  shift
  if [ ! -e '` + ticket + `' ]; then echo 'sudo: a password is required' >&2; exit 1; fi
fi
if [ "$1" = chown ]; then exit 0; fi
exec "$@"
`
	if err := os.WriteFile(filepath.Join(binDir, "sudo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return logPath, binDir
}

// runVoiceOverLoginWithFakeSudo runs a login script with the fake sudo on PATH.
// force sets TO_FORCE_SUDO=1, so the script uses root even in a writable
// directory. stdin is the script's stdin. It returns the script output and the
// fake sudo's call log, one entry per call.
func runVoiceOverLoginWithFakeSudo(t *testing.T, script, dir, stdin string, force bool) (string, []string) {
	t.Helper()
	logPath, binDir := installFakeSudo(t)
	cmd := exec.Command("bash", "-c", script)
	cmd.Env = append(voiceOverLoginBaseEnv(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"TO_AGENT_DIR="+dir,
	)
	if force {
		cmd.Env = append(cmd.Env, "TO_FORCE_SUDO=1")
	}
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("script exited with %v:\n%s", err, out)
	}
	data, err := os.ReadFile(logPath)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var calls []string
	for _, line := range strings.Split(string(data), "\n") {
		if line != "" {
			calls = append(calls, line)
		}
	}
	return string(out), calls
}

// checkFakeSudoCalls checks the call log of a run that needed root: one
// priming call, the expected root commands after it, and no password in any
// argument.
func checkFakeSudoCalls(t *testing.T, calls []string, want []string) {
	t.Helper()
	prime := -1
	primes := 0
	for i, c := range calls {
		if c == "-S -p  -v" {
			primes++
			if prime < 0 {
				prime = i
			}
		}
		if strings.Contains(c, "secret") {
			t.Errorf("sudo was given the password in its arguments: %q", c)
		}
	}
	if primes != 1 {
		t.Fatalf("want exactly one priming call (-S -p  -v), got %d; calls:\n%s", primes, strings.Join(calls, "\n"))
	}
	for _, prefix := range want {
		idx := -1
		for i, c := range calls {
			if strings.HasPrefix(c, prefix) {
				idx = i
				break
			}
		}
		if idx < 0 {
			t.Errorf("no sudo call starting with %q; calls:\n%s", prefix, strings.Join(calls, "\n"))
			continue
		}
		if idx < prime {
			t.Errorf("sudo call %q came before the priming call", prefix)
		}
	}
}

// The login script only installs the LaunchAgent. Turning VoiceOver back on is
// no longer an action, so the script prints no ON result. Its one rm of the
// plist is the cleanup after plutil rejects a bad plist, which comes after the
// lint.
func TestVoiceOverLoginScriptHasOnlyTheInstallAction(t *testing.T) {
	script := voiceOverLoginScript()
	if !strings.Contains(script, "RESULT=VO_LOGIN_OFF") {
		t.Error("script lacks RESULT=VO_LOGIN_OFF")
	}
	if strings.Contains(script, "RESULT=VO_LOGIN_ON") {
		t.Error("script still prints RESULT=VO_LOGIN_ON")
	}
	const rm = `rm -f "$PLIST"`
	if n := strings.Count(script, rm); n != 1 {
		t.Errorf("script has %d %q lines, want 1 (the cleanup after plutil rejects the plist)", n, rm)
	} else if strings.Index(script, rm) < strings.Index(script, "plutil -lint") {
		t.Error("the rm of the plist comes before plutil -lint, so it is not the plutil cleanup")
	}
}

func TestVoiceOverLoginScriptsSyntax(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	cmd := exec.Command("bash", "-n")
	cmd.Stdin = strings.NewReader(voiceOverLoginScript())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("bash -n failed: %v\n%s", err, out)
	}
}

func TestVoiceOverLoginOffWritesPlist(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	dir := t.TempDir()
	out := runVoiceOverLoginScript(t, voiceOverLoginScript(), dir)
	if !strings.Contains(out, "RESULT=VO_LOGIN_OFF") {
		t.Fatalf("missing RESULT=VO_LOGIN_OFF in output:\n%s", out)
	}
	plist := filepath.Join(dir, voiceOverLoginLabel+".plist")
	data, err := os.ReadFile(plist)
	if err != nil {
		t.Fatalf("plist not written: %v", err)
	}
	if _, err := os.Stat(plist); err != nil {
		t.Fatal(err)
	}
	if _, err := exec.LookPath("plutil"); err == nil {
		if lint, err := exec.Command("plutil", "-lint", plist).CombinedOutput(); err != nil {
			t.Errorf("plutil -lint failed: %v\n%s", err, lint)
		}
	}
	body := string(data)
	for _, want := range []string{
		"<string>" + voiceOverLoginLabel + "</string>",
		"<key>RunAtLoad</key>",
		"/usr/bin/killall VoiceOver",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("plist lacks %q:\n%s", want, body)
		}
	}
	for _, banned := range []string{"osascript", "tell application"} {
		if strings.Contains(body, banned) {
			t.Errorf("plist contains %q, which can trigger a permission prompt", banned)
		}
	}
}

func TestVoiceOverLoginOffTwiceIsFine(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		out := runVoiceOverLoginScript(t, voiceOverLoginScript(), dir)
		if !strings.Contains(out, "RESULT=VO_LOGIN_OFF") {
			t.Fatalf("run %d: missing RESULT=VO_LOGIN_OFF:\n%s", i+1, out)
		}
	}
}

func TestVoiceOverLoginScriptDoesNotUseLaunchctl(t *testing.T) {
	if strings.Contains(voiceOverLoginScript(), "launchctl") {
		t.Error("script calls launchctl; it must not start, stop or load agents itself")
	}
}

func TestVoiceOverLoginResultError(t *testing.T) {
	cases := []struct {
		name    string
		stdout  string
		wantErr bool
		wantMsg string
	}{
		{name: "off", stdout: "wrote plist\nRESULT=VO_LOGIN_OFF\n", wantErr: false},
		{name: "on result is no longer a success", stdout: "removed plist\nRESULT=VO_LOGIN_ON\n", wantErr: true, wantMsg: "RESULT=VO_LOGIN_ON"},
		{name: "failed", stdout: "plutil: bad plist\nRESULT=VO_LOGIN_FAILED\n", wantErr: true, wantMsg: "RESULT=VO_LOGIN_FAILED"},
		{name: "failed with trailing blank lines", stdout: "RESULT=VO_LOGIN_FAILED\n\n\n", wantErr: true, wantMsg: "RESULT=VO_LOGIN_FAILED"},
		{name: "no result line", stdout: "something odd happened\nmore output\n", wantErr: true, wantMsg: "more output"},
		{name: "empty output", stdout: "", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := voiceOverLoginResultError(tc.stdout)
			if (err != nil) != tc.wantErr {
				t.Fatalf("voiceOverLoginResultError(%q) = %v, wantErr %v", tc.stdout, err, tc.wantErr)
			}
			if tc.wantMsg != "" && (err == nil || !strings.Contains(err.Error(), tc.wantMsg)) {
				t.Errorf("error %v does not mention %q", err, tc.wantMsg)
			}
		})
	}
}

func TestVoiceOverLoginOffWithSudoPrimesAndRunsAsRoot(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	dir := t.TempDir()
	out, calls := runVoiceOverLoginWithFakeSudo(t, voiceOverLoginScript(), dir, "secret\n", true)
	if !strings.Contains(out, "RESULT=VO_LOGIN_OFF") {
		t.Fatalf("missing RESULT=VO_LOGIN_OFF in output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, voiceOverLoginLabel+".plist")); err != nil {
		t.Fatalf("plist not installed: %v", err)
	}
	checkFakeSudoCalls(t, calls, []string{"-n cp ", "-n chown root:wheel ", "-n chmod 644 "})
}

func TestVoiceOverLoginWritableDirUsesNoSudo(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	dir := t.TempDir()
	out, calls := runVoiceOverLoginWithFakeSudo(t, voiceOverLoginScript(), dir, "secret\n", false)
	if !strings.Contains(out, "RESULT=VO_LOGIN_OFF") {
		t.Fatalf("missing RESULT=VO_LOGIN_OFF in output:\n%s", out)
	}
	if len(calls) != 0 {
		t.Errorf("writable directory should not call sudo, got:\n%s", strings.Join(calls, "\n"))
	}
}

func TestVoiceOverLoginScriptUsesQuotedSudo(t *testing.T) {
	// The app rewrites every bare sudo word (sudoPattern) to add -S -p, and a
	// second -S -p makes real sudo fail. The script must write "sudo" quoted.
	if !sudoPattern.MatchString("x; sudo cp a b") {
		t.Fatal("control: sudoPattern no longer matches a bare sudo, so this test proves nothing")
	}
	script := voiceOverLoginScript()
	if loc := sudoPattern.FindStringIndex(script); loc != nil {
		t.Errorf("script has a bare sudo word at %q, which the app would rewrite", script[loc[0]:loc[1]])
	}
}
