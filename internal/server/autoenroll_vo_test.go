package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// voBlock returns the VoiceOver helper block of autoEnrollScript, markers included.
func voBlock(t *testing.T) string {
	t.Helper()
	return scriptSection(t, "# ---- VO-HELPERS-BEGIN ----", "# ---- VO-HELPERS-END ----")
}

// runVOHarness runs log() and the VoiceOver helper block in bash, then body.
// osascript is stubbed: vostate.scpt answers the queue lines in order (the last
// one repeats), vomove.scpt and voclick.scpt append their argument to the moves
// list. A queue line of TIMEOUT makes that read fail with 124 and print nothing,
// as with_timeout does for a read that was killed. sleep is a no-op. /tmp/ae is redirected into a temp dir, so the block's
// heredocs never touch the real /tmp/ae. It returns the harness output and the
// moves in the order they were made.
func runVOHarness(t *testing.T, queue []string, body string) (string, []string) {
	t.Helper()
	harness, movesFile := voHarness(t, queue, "", body)
	out, err := exec.Command("/bin/bash", "-c", harness).CombinedOutput()
	if err != nil {
		t.Fatalf("harness: %v\n%s", err, out)
	}
	return string(out), readVOMoves(t, movesFile)
}

// voHarness builds the bash harness that runVOHarness runs and returns it with
// the path of its moves file. prologue, if any, is inserted right after set -u,
// where the real script starts.
func voHarness(t *testing.T, queue []string, prologue, body string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "ae"), 0o700); err != nil {
		t.Fatal(err)
	}
	queueFile := filepath.Join(dir, "queue")
	if err := os.WriteFile(queueFile, []byte(strings.Join(queue, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	movesFile := filepath.Join(dir, "moves")
	callsFile := filepath.Join(dir, "calls")
	harness := `set -u
` + prologue + `LOG="` + filepath.Join(dir, "log") + `"
VOQUEUE="` + queueFile + `"
VOCALLS="` + callsFile + `"
MOVES="` + movesFile + `"
: > "$VOCALLS"
: > "$MOVES"
sleep() { :; }
osascript() {
  case "$1" in
    *vostate.scpt)
      echo x >> "$VOCALLS"
      n=$(wc -l < "$VOCALLS" | tr -d ' ')
      line=$(sed -n "${n}p" "$VOQUEUE")
      [ -n "$line" ] || line=$(tail -1 "$VOQUEUE")
      if [ "$line" = TIMEOUT ]; then return 124; fi
      printf '%s\n' "$line"
      ;;
    *vomove.scpt) echo "$2" >> "$MOVES" ;;
    *voclick.scpt) echo "click $2" >> "$MOVES" ;;
  esac
}
` + scriptOneLine(t, "log() {") + strings.ReplaceAll(voBlock(t), "/tmp/ae", filepath.Join(dir, "ae")) + `
` + body + `
`
	return harness, movesFile
}

// readVOMoves returns the non-empty lines of a harness moves file, in order.
func readVOMoves(t *testing.T, movesFile string) []string {
	t.Helper()
	raw, err := os.ReadFile(movesFile)
	if err != nil {
		t.Fatal(err)
	}
	var moves []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line != "" {
			moves = append(moves, line)
		}
	}
	return moves
}

// runVOPromptStreams runs vo_state into the "wants access" prompt with the given
// prologue in front, and returns what the run wrote to stdout and to stderr.
func runVOPromptStreams(t *testing.T, prologue string) (string, string) {
	t.Helper()
	harness, _ := voHarness(t, []string{
		"Msg\twants access to control VoiceOver",
		"Don't Allow button\t",
		"Allow default button\t",
	}, prologue, `s=$(vo_state); echo "state=$s"`)
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("/bin/bash", "-c", harness)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("harness: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// The prompt's log line is written with >&2 by vo_allow_prompt. Without the
// script's "exec 2>&1" it goes to stderr, which the Go side appends after all of
// stdout, so it shows at the very end of the task log. With the line in front it
// must land on stdout, in order with the other log lines, and the $(vo_state)
// capture must still hold only the state text.
func TestVOAllowPromptLogLineStaysOnStdout(t *testing.T) {
	const line = "macOS asks to let tart-guest-agent control VoiceOver"
	if i, j := strings.Index(autoEnrollScript, "\nexec 2>&1\n"), strings.Index(autoEnrollScript, "\nlog() {"); i < 0 || j < 0 || i > j {
		t.Fatal("autoEnrollScript must run exec 2>&1 right after set -u, before log() is defined")
	}
	// Control: with no prologue the prompt line really does go to stderr.
	if plainOut, plainErr := runVOPromptStreams(t, ""); !strings.Contains(plainErr, line) || strings.Contains(plainOut, line) {
		t.Fatalf("control run without exec 2>&1: want the prompt line on stderr only\nstdout:\n%s\nstderr:\n%s", plainOut, plainErr)
	}
	stdout, stderr := runVOPromptStreams(t, scriptOneLine(t, "exec 2>&1"))
	if !strings.Contains(stdout, line) {
		t.Errorf("the prompt line is not on stdout:\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
	if strings.Contains(stderr, line) {
		t.Errorf("the prompt line is still on stderr:\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
	if !strings.Contains(stdout, "state=Allow default button") {
		t.Errorf("the $(vo_state) capture is not the state text alone:\n%s", stdout)
	}
}

// scriptOneLine returns the one line of autoEnrollScript that starts with prefix,
// newline included. scriptSection cannot take log(), which is a one-line function:
// its end marker would match far below, and the VO heredocs would be copied in
// unchanged, writing to the real /tmp/ae.
func scriptOneLine(t *testing.T, prefix string) string {
	t.Helper()
	i := strings.Index(autoEnrollScript, prefix)
	if i < 0 {
		t.Fatalf("autoEnrollScript has no %q", prefix)
	}
	start := strings.LastIndex(autoEnrollScript[:i], "\n") + 1
	end := i + strings.Index(autoEnrollScript[i:], "\n") + 1
	return autoEnrollScript[start:end]
}

// harnessValue returns the value of the last "key=value" line in out, or "" if absent.
func harnessValue(out, key string) string {
	val := ""
	for _, line := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(line, key+"="); ok {
			val = v
		}
	}
	return val
}

func TestVOHelpersBlockIsDelimitedInAutoEnrollScript(t *testing.T) {
	block := voBlock(t)
	for _, want := range []string{"vostate.scpt", "vomove.scpt", "voclick.scpt", "with_timeout() {", "vo_goto_text() {", "vo_wait_text() {"} {
		if !strings.Contains(block, want) {
			t.Errorf("VO helper block lacks %q", want)
		}
	}
}

func TestVOWithTimeoutKillsASleepingCommand(t *testing.T) {
	start := time.Now()
	out, _ := runVOHarness(t, []string{"x"}, `with_timeout 1 /bin/sleep 30; echo "rc=$?"`)
	if got := harnessValue(out, "rc"); got != "124" {
		t.Fatalf("rc=%q, want 124 (timed out)\n%s", got, out)
	}
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Fatalf("with_timeout took %v; the 30 s command was not killed", elapsed)
	}
}

func TestVOWithTimeoutReturnsTheCommandStatusWhenItFinishes(t *testing.T) {
	out, _ := runVOHarness(t, []string{"x"}, `with_timeout 5 sh -c 'exit 3'; echo "rc=$?"`)
	if got := harnessValue(out, "rc"); got != "3" {
		t.Fatalf("rc=%q, want the command's own status 3\n%s", got, out)
	}
}

func TestVOTextAndPhraseSplitOnTheTab(t *testing.T) {
	// Each vo_text or vo_phrase call is its own read, so the queue has one line per call.
	out, _ := runVOHarness(t, []string{"Hello\tWorld", "Hello\tWorld", "Only", "Only"}, `
echo "text=[$(vo_text)]"
echo "phrase=[$(vo_phrase)]"
echo "text=[$(vo_text)]"
echo "phrase=[$(vo_phrase)]"`)
	if !strings.Contains(out, "text=[Hello]") || !strings.Contains(out, "phrase=[World]") {
		t.Fatalf("tab-separated state was not split:\n%s", out)
	}
	if !strings.Contains(out, "text=[Only]") || !strings.Contains(out, "phrase=[]") {
		t.Fatalf("state without a tab should give the whole text and an empty phrase:\n%s", out)
	}
}

func TestVOPressAndDoubleClickUseTheRightAction(t *testing.T) {
	_, moves := runVOHarness(t, []string{"x"}, `vo_press; vo_dblclick; vo_move left`)
	want := []string{"action", "click twice", "left"}
	if strings.Join(moves, "|") != strings.Join(want, "|") {
		t.Fatalf("moves=%v, want %v", moves, want)
	}
}

// The Row X target sits behind a scroll area: the helper must step into the
// area once (not again while it still reads as the scroll area) and then move
// right onto the row.
func TestVOGotoTextFindsTheTargetThroughAScrollArea(t *testing.T) {
	out, moves := runVOHarness(t, []string{"scroll area\t", "scroll area\t", "Row X\t"},
		`vo_goto_text "Row X" 6; echo "rc=$?"; echo "calls=$(wc -l < "$VOCALLS" | tr -d ' ')"`)
	if got := harnessValue(out, "rc"); got != "0" {
		t.Fatalf("rc=%q, want 0 (found)\n%s", got, out)
	}
	if want := "into|right"; strings.Join(moves, "|") != want {
		t.Fatalf("moves=%v, want exactly one into then right (%s)\n%s", moves, want, out)
	}
	if got := harnessValue(out, "calls"); got != "3" {
		t.Fatalf("calls=%q, want 3 reads\n%s", got, out)
	}
}

// Moving into a button traps the VoiceOver cursor, so the helper must never
// step into an item whose text mentions a button, even inside a scroll area.
func TestVOGotoTextNeverMovesIntoAButton(t *testing.T) {
	out, moves := runVOHarness(t, []string{"Save button in scroll area\t"},
		`vo_goto_text "Target" 4; echo "rc=$?"`)
	if got := harnessValue(out, "rc"); got != "1" {
		t.Fatalf("rc=%q, want 1 (not found)\n%s", got, out)
	}
	for _, m := range moves {
		if m == "into" {
			t.Fatalf("moves=%v: moved into an item whose text says button\n%s", moves, out)
		}
	}
}

// Two moves that leave the text unchanged make the helper step out and move on.
func TestVOGotoTextStepsOutWhenStuck(t *testing.T) {
	_, moves := runVOHarness(t, []string{"Save button\t"}, `vo_goto_text "Target" 3; echo "rc=$?"`)
	if strings.Join(moves, "|") != "right|right|out|right" {
		t.Fatalf("moves=%v, want right, right, then out and right once stuck", moves)
	}
}

// A read that times out is not a cursor position. It prints nothing, so the walk
// must read again without moving; a move on it would skip the cursor past the row.
func TestVOGotoTextTimedOutReadDoesNotMove(t *testing.T) {
	out, moves := runVOHarness(t, []string{"Row A\t", "TIMEOUT", "MDM Profile\tProfile not installed"},
		`vo_goto_text "Profile not installed" 5; echo "rc=$?"`)
	if got := harnessValue(out, "rc"); got != "0" {
		t.Fatalf("rc=%q, want 0 (the row is reached after the timed-out read)\n%s", got, out)
	}
	if strings.Join(moves, "|") != "right" {
		t.Fatalf("moves=%v, want one right: the timed-out read must not move the cursor\n%s", moves, out)
	}
}

func TestVOGotoTextGivesUpAtMaxSteps(t *testing.T) {
	out, _ := runVOHarness(t, []string{"Row A\t"}, `vo_goto_text "Missing" 3; echo "rc=$?"; echo "calls=$(wc -l < "$VOCALLS" | tr -d ' ')"`)
	if got := harnessValue(out, "rc"); got != "1" {
		t.Fatalf("rc=%q, want 1 after MAXSTEPS\n%s", got, out)
	}
	if got := harnessValue(out, "calls"); got != "3" {
		t.Fatalf("calls=%q, want one read per step (3)\n%s", got, out)
	}
}

func TestVOWaitTextFindsTextOrPhrase(t *testing.T) {
	out, _ := runVOHarness(t, []string{"Loading\t", "Loading\t", "Nothing\tDone phrase"},
		`vo_wait_text "phrase" 5; echo "rc=$?"; echo "calls=$(wc -l < "$VOCALLS" | tr -d ' ')"`)
	if got := harnessValue(out, "rc"); got != "0" {
		t.Fatalf("rc=%q, want 0 (phrase matched)\n%s", got, out)
	}
	if got := harnessValue(out, "calls"); got != "3" {
		t.Fatalf("calls=%q, want the wait to stop at the first match (3)\n%s", got, out)
	}
}

func TestVOWaitTextTimesOut(t *testing.T) {
	out, _ := runVOHarness(t, []string{"Loading\t"},
		`vo_wait_text "Done" 3; echo "rc=$?"; echo "calls=$(wc -l < "$VOCALLS" | tr -d ' ')"`)
	if got := harnessValue(out, "rc"); got != "1" {
		t.Fatalf("rc=%q, want 1 (timed out)\n%s", got, out)
	}
	if got := harnessValue(out, "calls"); got != "3" {
		t.Fatalf("calls=%q, want one look per second (3)\n%s", got, out)
	}
}

// The VoiceOver AppleScripts run only inside the guest, so a syntax error would
// surface only there. osacompile (macOS only) checks them here without running them.
func TestVOHelperAppleScriptsCompile(t *testing.T) {
	if _, err := exec.LookPath("osacompile"); err != nil {
		t.Skip("osacompile not available")
	}
	if _, err := os.Stat("/System/Library/CoreServices/VoiceOver.app"); err != nil {
		t.Skip("VoiceOver.app not available")
	}
	for _, name := range []string{"vostate", "vomove", "voclick"} {
		src := scriptSection(t, "cat > /tmp/ae/"+name+".scpt << 'EOF'", "EOF")
		lines := strings.Split(src, "\n")
		body := strings.Join(lines[1:len(lines)-2], "\n") // drop the cat line and the EOF line
		dir := t.TempDir()
		in := filepath.Join(dir, name+".applescript")
		if err := os.WriteFile(in, []byte(body+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("osacompile", "-o", filepath.Join(dir, name+".scpt"), in).CombinedOutput(); err != nil {
			t.Errorf("%s.scpt does not compile: %v\n%s", name, err, out)
		}
	}
}

// authUserPlist is an authorization right as "security authorizationdb read"
// prints it, in the normal class user. The restore must put back these bytes.
const authUserPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>class</key>
    <string>user</string>
    <key>comment</key>
    <string>Enroll in device management</string>
</dict>
</plist>
`

// authRulePlist is the right as it looks while it is relaxed (class rule). The
// layout matches what security prints: the key and its string on separate lines.
const authRulePlist = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
    <key>class</key>
    <string>rule</string>
</dict>
</plist>
`

// newAuthDir makes the temp dir for an authorization harness: <dir>/ae stands
// for /tmp/ae, <dir>/root stands for /var/db/tart-oven, and <dir>/state holds
// the right as security would read it.
func newAuthDir(t *testing.T, initial string) string {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"ae", "root"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "state"), []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// authScript builds the bash for an authorization test. The stubs are: sudo
// drops -n, -S and -p ARG and runs the rest; security reads and writes
// <dir>/state, and fails reads or writes while <dir>/fail-read or
// <dir>/fail-write exists; an allow write (the relax) changes the right and then
// fails while <dir>/fail-relax exists; osascript and killall append to <dir>/calls;
// sleep is a no-op. The script's notice, cleanup and trap lines and the VO
// block come from autoEnrollScript with /tmp/ae moved into the temp dir. With
// inSubshell the section and body run inside ( ... ), so a body that exits
// runs the EXIT trap there. The last thing printed is the state, between STATE<
// and >STATE lines, taken before any EXIT trap runs.
func authScript(t *testing.T, dir string, inSubshell bool, body string) string {
	t.Helper()
	return authScriptWith(t, dir, scriptSection(t, `NOTICE_PID=""`, "# ---- VO-HELPERS-END ----"), inSubshell, body)
}

// authScriptWith is authScript for a given section text, so a test can run the
// helpers after a transform (for example rewriteSudoForStdin). The section's
// /tmp/ae and /var/db/tart-oven paths are moved into the temp dir. security and
// install are PATH shims, not functions, so a helper's "root sh -c" child runs
// them too and never reaches the real binaries on the host.
func authScriptWith(t *testing.T, dir string, rawSection string, inSubshell bool, body string) string {
	t.Helper()
	section := strings.ReplaceAll(rawSection, "/tmp/ae", filepath.Join(dir, "ae"))
	section = strings.ReplaceAll(section, "/var/db/tart-oven", filepath.Join(dir, "root"))
	if strings.Contains(section, "/var/db") || strings.Contains(section, "/tmp/ae") {
		t.Fatal("the section still names a real /var/db or /tmp/ae path; the harness would touch the host")
	}
	prelude := `set -u
VMPASS=test-pass
DIR="` + dir + `"
# The login helper's plist. It is missing unless a test creates it, so the host's
# /Library/LaunchAgents is never read.
VO_OFF_AGENT="$DIR/voiceover-off.plist"
AUTHSTATE="$DIR/state"
LOG="$DIR/log"
CALLS="$DIR/calls"
export DIR AUTHSTATE
: > "$CALLS"
sleep() { :; }
mkdir -p "$DIR/bin"
cat > "$DIR/bin/security" << 'SHIM'
#!/bin/bash
[ "${1:-}" = authorizationdb ] || exit 1
case ${2:-} in
  read)
    [ ! -e "$DIR/fail-read" ] || exit 1
    cat "$AUTHSTATE"
    ;;
  write)
    [ ! -e "$DIR/fail-write" ] || exit 1
    if [ "${4:-}" = allow ]; then
      printf '%s\n' '<plist version="1.0">' '<dict>' '    <key>class</key>' '    <string>rule</string>' '</dict>' '</plist>' > "$AUTHSTATE"
      [ ! -e "$DIR/fail-relax" ] || exit 1
    else
      cat > "$AUTHSTATE"
    fi
    ;;
  *) exit 1 ;;
esac
SHIM
cat > "$DIR/bin/install" << 'SHIM'
#!/bin/bash
# Test stand-in for install -d: creates only the directory named last, and only under the temp dir.
d="${!#}"
case "$d" in "$DIR"/*) mkdir -p "$d" ;; *) echo "install shim refused $d" >&2; exit 1 ;; esac
SHIM
chmod +x "$DIR/bin/security" "$DIR/bin/install"
export PATH="$DIR/bin:$PATH"
# sudo is strict like sudo 1.9 on the guest: a repeated -S or -p is a usage error,
# -S -v reads the password from stdin, -n needs a valid ticket, and a ticket
# belongs to the shell that primed it and to that shell's pipeline children, so a
# fresh command substitution does not see it. SELF is the pid of the shell that
# runs sudo: a plain child sh has that pid as its parent (macOS /bin/bash 3.2 has
# no BASHPID).
sudo_self() {
  sh -c 'echo $PPID' > "$DIR/self"
  read -r SELF < "$DIR/self"
}
# A ticket file is named for the shell that primed it and holds that shell's
# parent. The parent matters because a pipeline child (printf | sudo -S -v) has
# exited by the time its parent runs sudo -n.
sudo_ticket_valid() {
  local f owner parent
  for f in "$DIR"/ticket.*; do
    [ -e "$f" ] || continue
    owner=${f##*.}
    read -r parent < "$f"
    if [ "$owner" = "$SELF" ] || [ "$parent" = "$SELF" ]; then return 0; fi
  done
  return 1
}
sudo() {
  local s=0 p=0 n=0 v=0 pw
  while [ $# -gt 0 ]; do
    case $1 in
      -S) s=$((s + 1)); shift ;;
      -p) p=$((p + 1)); shift 2 ;;
      -n) n=1; shift ;;
      -v) v=1; shift ;;
      *) break ;;
    esac
  done
  if [ "$s" -gt 1 ] || [ "$p" -gt 1 ]; then
    echo "usage: sudo -h | -K | -k | -V" >&2
    return 1
  fi
  sudo_self
  if [ "$n" = 1 ]; then
    sudo_ticket_valid || { echo "sudo: a password is required" >&2; return 1; }
  elif [ "$s" = 1 ]; then
    read -r pw
    [ "$pw" = "$VMPASS" ] || { echo "Sorry, try again." >&2; return 1; }
    ps -o ppid= -p "$SELF" | tr -d ' ' > "$DIR/ticket.$SELF"
  else
    [ "$v" = 0 ] || { echo "sudo: a terminal is required to read the password" >&2; return 1; }
    sudo_ticket_valid || { echo "sudo: a terminal is required to read the password" >&2; return 1; }
  fi
  [ "$v" = 1 ] && return 0
  "$@"
}
osascript() { echo "osascript $*" >> "$CALLS"; }
# VoiceOver counts as running while vo-up exists. killall ends it unless vo-stuck exists.
# pgrep is stubbed here too, so a test never sees or stops a real VoiceOver on the host.
pgrep() { [ -e "$DIR/vo-up" ]; }
killall() { echo "killall $*" >> "$CALLS"; [ -e "$DIR/vo-stuck" ] || rm -f "$DIR/vo-up"; }
`
	var mode string
	if inSubshell {
		mode = "(\n" + section + body + "\n)\necho \"rc=$?\"\n"
	} else {
		mode = section + body + "\n"
	}
	tail := "echo \"STATE<\"\ncat \"$AUTHSTATE\"\necho \">STATE\"\n"
	return prelude + mode + tail
}

// runAuthIn runs the authorization harness in dir and returns its output.
func runAuthIn(t *testing.T, dir string, inSubshell bool, body string) string {
	t.Helper()
	out, err := exec.Command("/bin/bash", "-c", authScript(t, dir, inSubshell, body)).CombinedOutput()
	if err != nil {
		t.Fatalf("harness: %v\n%s", err, out)
	}
	return string(out)
}

// authState returns the state printed at the end of a harness run.
func harnessAuthState(t *testing.T, out string) string {
	t.Helper()
	i := strings.Index(out, "STATE<\n")
	if i < 0 {
		t.Fatalf("no STATE< marker in output:\n%s", out)
	}
	rest := out[i+len("STATE<\n"):]
	k := strings.Index(rest, ">STATE\n")
	if k < 0 {
		t.Fatalf("no >STATE marker in output:\n%s", out)
	}
	return rest[:k]
}

func TestVOAuthBackupRelaxRestoreReturnsTheOriginalBytes(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	out := runAuthIn(t, dir, false, `
right_backup; echo "backup=$?"
right_relax; echo "relax=$?"
echo "mid=$(right_current_class)"
right_restore; echo "restore=$?"
echo "relaxed=$RIGHT_RELAXED"
echo "backup-left=$([ -e "$RIGHT_BACKUP" ] && echo yes || echo no)"`)
	for key, want := range map[string]string{"backup": "0", "relax": "0", "mid": "rule", "restore": "0", "relaxed": "0", "backup-left": "no"} {
		if got := harnessValue(out, key); got != want {
			t.Errorf("%s=%q, want %q\n%s", key, got, want, out)
		}
	}
	if got := harnessAuthState(t, out); got != authUserPlist {
		t.Errorf("right after restore is not the original bytes:\n%q\n%s", got, out)
	}
}

func TestVOAuthRelaxRefusesWhenTheBackupFailed(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	out := runAuthIn(t, dir, false, `
touch "$DIR/fail-read"
right_backup; echo "backup=$?"
right_relax; echo "relax=$?"
echo "relaxed=$RIGHT_RELAXED"`)
	if got := harnessValue(out, "backup"); got != "1" {
		t.Errorf("backup=%q, want 1 (read failed)\n%s", got, out)
	}
	if got := harnessValue(out, "relax"); got != "1" {
		t.Errorf("relax=%q, want 1 (no backup, so no relax)\n%s", got, out)
	}
	if got := harnessValue(out, "relaxed"); got != "0" {
		t.Errorf("relaxed=%q, want 0\n%s", got, out)
	}
	if !strings.Contains(out, "refusing to relax") {
		t.Errorf("no refusal logged:\n%s", out)
	}
	if got := harnessAuthState(t, out); got != authUserPlist {
		t.Errorf("the right changed although relax refused:\n%q", got)
	}
}

func TestVOAuthRecoverStaleRestoresAnInterruptedRelax(t *testing.T) {
	dir := newAuthDir(t, authRulePlist)
	if err := os.WriteFile(filepath.Join(dir, "root", "right-orig.plist"), []byte(authUserPlist), 0o600); err != nil {
		t.Fatal(err)
	}
	out := runAuthIn(t, dir, false, `right_recover_stale; echo "recover=$?"`)
	if got := harnessValue(out, "recover"); got != "0" {
		t.Errorf("recover=%q, want 0\n%s", got, out)
	}
	if !strings.Contains(out, "previous run") {
		t.Errorf("no log line saying a previous run left the right relaxed:\n%s", out)
	}
	if got := harnessAuthState(t, out); got != authUserPlist {
		t.Errorf("stale relax not undone:\n%q\n%s", got, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "root", "right-orig.plist")); !os.IsNotExist(err) {
		t.Errorf("backup still there after recovery (err=%v)", err)
	}
}

func TestVOAuthBackupRefusesARightThatIsAlreadyRelaxed(t *testing.T) {
	dir := newAuthDir(t, authRulePlist)
	out := runAuthIn(t, dir, false, `right_backup; echo "backup=$?"; echo "backed=$RIGHT_BACKED_UP"`)
	if got := harnessValue(out, "backup"); got != "1" {
		t.Errorf("backup=%q, want 1 (class rule is not a user right)\n%s", got, out)
	}
	if got := harnessValue(out, "backed"); got != "0" {
		t.Errorf("backed=%q, want 0\n%s", got, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "root", "right-orig.plist")); !os.IsNotExist(err) {
		t.Errorf("a relaxed right was backed up (err=%v)", err)
	}
}

func TestVOAuthFailedRestoreReturnsOneAndKeepsTheBackup(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	out := runAuthIn(t, dir, false, `
right_backup && right_relax
touch "$DIR/fail-write"
right_restore; echo "restore=$?"
echo "relaxed=$RIGHT_RELAXED"`)
	if got := harnessValue(out, "restore"); got != "1" {
		t.Errorf("restore=%q, want 1\n%s", got, out)
	}
	if got := harnessValue(out, "relaxed"); got != "1" {
		t.Errorf("relaxed=%q, want 1 (still relaxed, so a later cleanup tries again)\n%s", got, out)
	}
	if !strings.Contains(out, "COULD NOT RESTORE the authorization right") {
		t.Errorf("no loud failure message:\n%s", out)
	}
	got, err := os.ReadFile(filepath.Join(dir, "root", "right-orig.plist"))
	if err != nil {
		t.Fatalf("backup was not kept: %v", err)
	}
	if string(got) != authUserPlist {
		t.Errorf("kept backup differs from the original:\n%q", got)
	}
}

// A script that exits after relaxing, with the traps installed in its
// subshell, must put the right back on the way out.
func TestVOAuthExitInSubshellRestoresTheRight(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	out := runAuthIn(t, dir, true, `right_backup; right_relax; exit 1`)
	if got := harnessValue(out, "rc"); got != "1" {
		t.Errorf("rc=%q, want 1\n%s", got, out)
	}
	if !strings.Contains(out, "authorization right restored") {
		t.Errorf("EXIT trap did not restore the right:\n%s", out)
	}
	if got := harnessAuthState(t, out); got != authUserPlist {
		t.Errorf("right after exit 1 is not the original:\n%q", got)
	}
}

// SIGTERM must reach the EXIT trap (through "trap 'exit 143' TERM") while the
// script waits for a child, and that trap must put the right back.
func TestVOAuthSIGTERMRestoresTheRight(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	body := `right_backup && right_relax
: > "$DIR/ready"
/bin/sleep 20 >/dev/null 2>&1 &
echo $! > "$DIR/sleeppid"
wait`
	cmd := exec.Command("/bin/bash", "-c", authScript(t, dir, false, body))
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pid, err := os.ReadFile(filepath.Join(dir, "sleeppid")); err == nil {
			_ = exec.Command("kill", strings.TrimSpace(string(pid))).Run()
		}
	})
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("script never reached its wait:\n%s", out.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if before, err := os.ReadFile(filepath.Join(dir, "state")); err != nil || string(before) == authUserPlist {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("the right was not relaxed before SIGTERM (err=%v); the test would prove nothing\n%s", err, out.String())
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	got, err := os.ReadFile(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != authUserPlist {
		t.Errorf("after SIGTERM the right is %q, want the original\n%s", got, out.String())
	}
}

// cleanup quits VoiceOver once the flow has used it, and a second call does nothing.
func TestVOAuthCleanupQuitsVoiceOverOnlyOnce(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	runAuthIn(t, dir, false, `: > "$DIR/vo-up"; VO_USED=1; cleanup; cleanup`)
	if got := voStopCalls(t, dir); strings.Join(got, "|") != "quit|killall VoiceOver" {
		t.Errorf("stop calls=%q, want one quit and one killall", got)
	}
}

// cleanup leaves VoiceOver alone when the flow never used it, even if it was started.
func TestVOCleanupDoesNotStopVoiceOverTheFlowDidNotUse(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	runAuthIn(t, dir, false, `VO_STARTED_BY_US=1; : > "$DIR/vo-up"; cleanup`)
	if got := voStopCalls(t, dir); len(got) != 0 {
		t.Errorf("stop calls=%q, want none when VO_USED is 0", got)
	}
}

// voCalls returns the lines the harness recorded in <dir>/calls, in order.
func voCalls(t *testing.T, dir string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// voStopCalls returns the calls that stop VoiceOver, in order: each quit as "quit",
// each killall as recorded, and each wait as "sleep N". Other calls are left out.
func voStopCalls(t *testing.T, dir string) []string {
	t.Helper()
	var got []string
	for _, l := range voCalls(t, dir) {
		switch {
		case strings.Contains(l, "to quit"):
			got = append(got, "quit")
		case strings.HasPrefix(l, "killall"), strings.HasPrefix(l, "sleep"):
			got = append(got, l)
		}
	}
	return got
}

// phase2SheetNeverCame is the vostate queue of a run whose install sheet never appears.
func phase2SheetNeverCame() []string {
	queue := append([]string{}, phase2Happy[:4]...)
	for i := 0; i < 40; i++ {
		queue = append(queue, "Dialog\tBusy")
	}
	return queue
}

// VoiceOver was already running when the flow began, so the flow did not start it.
// Once the flow has used it, cleanup must still quit it, on success and on every
// early exit that comes after VoiceOver is first touched.
func TestVOPhase2StopsVoiceOverThatWasAlreadyRunning(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: phase2Happy,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0\n%s", r.rc, r.out)
	}
	if got := voStopCalls(t, r.dir); strings.Join(got, "|") != "quit|killall VoiceOver" {
		t.Errorf("stop calls=%q, want one quit then one killall\n%s", got, r.out)
	}
	if !strings.Contains(r.out, "VoiceOver was already running") {
		t.Errorf("the already-running log line is missing:\n%s", r.out)
	}
	if !strings.Contains(r.out, "VoiceOver stopped") {
		t.Errorf("the stopped log line is missing:\n%s", r.out)
	}
}

func TestVOPhase2StopsVoiceOverOnEveryEarlyExit(t *testing.T) {
	cases := []struct {
		name    string
		rc      string
		ready   []string
		vostate []string
	}{
		{"not ready", "3", []string{"fail"}, phase2Happy},
		{"row missing", "4", []string{"ok"}, []string{"Downloaded\tProfile Downloaded", "OK default button\tProfile Downloaded", "Row A\t"}},
		{"sheet never came", "5", []string{"ok"}, phase2SheetNeverCame()},
		{"install not reached", "6", []string{"ok"}, []string{"Downloaded\tProfile Downloaded", "OK default button\tProfile Downloaded", "Row A\t", "MDM Profile\tMDM Profile, Profile not installed.", "Dialog\tAre you sure you want to install this profile", "Cancel button\tThe author of this profile is unknown", "Cancel button\t"}},
	}
	// A fast failure restarts VoiceOver once, and cleanup then stops it again.
	wantStops := map[string]string{
		"not ready": "quit|killall VoiceOver|quit|killall VoiceOver",
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := runPhase2(t, phase2Opts{
				ready:   c.ready,
				vostate: c.vostate,
				running: true,
				initial: authUserPlist,
			})
			if r.rc != c.rc {
				t.Fatalf("phase2=%q, want %s\n%s", r.rc, c.rc, r.out)
			}
			want := "quit|killall VoiceOver"
			if w, ok := wantStops[c.name]; ok {
				want = w
			}
			if got := voStopCalls(t, r.dir); strings.Join(got, "|") != want {
				t.Errorf("stop calls=%q, want %q\n%s", got, want, r.out)
			}
		})
	}
}

// A locked screen returns 8 before VoiceOver is touched, so nothing is stopped.
func TestVOPhase2LockedScreenStopsNothing(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: phase2Happy,
		running: true,
		initial: authUserPlist,
		locked:  true,
	})
	if r.rc != "8" {
		t.Fatalf("phase2=%q, want 8\n%s", r.rc, r.out)
	}
	if got := voStopCalls(t, r.dir); len(got) != 0 {
		t.Errorf("stop calls=%q on a locked screen, want none\n%s", got, r.out)
	}
}

// VoiceOver ignores killall, so the flow waits and then sends killall -9. The
// wait comes from VO_KILL_WAIT_SECS, shortened here to keep the test quick.
func TestVOPhase2KillsVoiceOverWithKillWhenItStaysRunning(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: phase2Happy,
		running: true,
		stuck:   true,
		initial: authUserPlist,
		after:   `VO_KILL_WAIT_SECS=2; sleep() { echo "sleep $1" >> "$CALLS"; }`,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0\n%s", r.rc, r.out)
	}
	want := "quit|killall VoiceOver|sleep 1|sleep 1|killall -9 VoiceOver"
	if got := voStopCalls(t, r.dir); strings.Join(got, "|") != want {
		t.Errorf("stop calls=%q, want %s\n%s", got, want, r.out)
	}
}

// voSignalRun runs a flow that has used VoiceOver, sends sig once it is waiting,
// and returns the stop calls its EXIT trap made.
func voSignalRun(t *testing.T, sig syscall.Signal) []string {
	t.Helper()
	dir := newAuthDir(t, authUserPlist)
	body := `VO_USED=1
: > "$DIR/vo-up"
: > "$DIR/ready"
/bin/sleep 20 >/dev/null 2>&1 &
echo $! > "$DIR/sleeppid"
wait`
	cmd := exec.Command("/bin/bash", "-c", authScript(t, dir, false, body))
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pid, err := os.ReadFile(filepath.Join(dir, "sleeppid")); err == nil {
			_ = exec.Command("kill", strings.TrimSpace(string(pid))).Run()
		}
	})
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("script never reached its wait:\n%s", buf.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := cmd.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	return voStopCalls(t, dir)
}

func TestVOStopsVoiceOverOnSIGTERM(t *testing.T) {
	if got := voSignalRun(t, syscall.SIGTERM); strings.Join(got, "|") != "quit|killall VoiceOver" {
		t.Errorf("stop calls after SIGTERM=%q, want one quit then one killall", got)
	}
}

// phase2OldBlock is the Phase 2 text from 2.4.0, the one that macOS 27.2 and
// earlier run. It is copied here so the test does not need git. The else
// branch must match it byte for byte, up to and including its last fi.
const phase2OldBlock = `notice "Enrollment in progress" "Installing the MDM profile."
log "Phase 2: navigating to Device Management"
open "x-apple.systempreferences:com.apple.preferences.configurationprofiles"
sleep 2
osascript -e 'tell application "System Settings" to activate' >/dev/null 2>&1
sleep 1

log "Clicking + (add profile)"
osascript /tmp/ae/clickaddprofile.scpt "System Settings" | tee -a "$LOG"
sleep 2

log "Go to Folder -> mdm_enroll.mobileconfig"
osascript -e 'tell application "System Events" to keystroke "g" using {command down, shift down}' >>"$LOG" 2>&1
sleep 1
osascript -e "tell application \"System Events\" to keystroke \"$HOME/Desktop/mdm_enroll.mobileconfig\"" >>"$LOG" 2>&1
sleep 1
osascript -e 'tell application "System Events" to key code 36' >>"$LOG" 2>&1
sleep 2

log "Clicking Open"
osascript /tmp/ae/clickexact.scpt "Open" "System Settings" | tee -a "$LOG"
sleep 2

log "Clicking Continue on bootstrap sheet"
osascript /tmp/ae/clickgeneric.scpt -1 "System Settings" | tee -a "$LOG"
sleep 2

log "Clicking Install on unsigned-profile warning"
osascript /tmp/ae/clickexact.scpt "Install" "System Settings" | tee -a "$LOG"
sleep 3

log "Waiting for the real MDM profile sheet (bootstrap fetches it from the server)"
wait_for_real_sheet || true

log "Clicking Install on the real MDM profile"
osascript /tmp/ae/clickgeneric.scpt -1 "System Settings" | tee -a "$LOG"
sleep 2

log "Waiting for the SecurityAgent password prompt"
GOT_PROMPT=0
for i in $(seq 1 20); do
  PROCS=$(osascript -e 'tell application "System Events" to name of every process' 2>&1)
  if echo "$PROCS" | grep -q "SecurityAgent"; then
    GOT_PROMPT=1
    log "SecurityAgent prompt appeared"
    break
  fi
  sleep 1
done

if [ "$GOT_PROMPT" = "1" ]; then
  sleep 1
  ESCPASS=$(printf '%s' "$VMPASS" | sed 's/\\/\\\\/g; s/"/\\"/g')
  osascript -e "tell application \"System Events\" to keystroke \"$ESCPASS\"" >>"$LOG" 2>&1
  sleep 1
  # "Enroll" is a named button on some macOS versions, but on macOS 27 this
  # dialog's buttons (Cancel/Enroll) are both anonymous AXButtons like the
  # Device Management "+" button above — fall back to clicking the first one
  # when the exact-name lookup finds nothing. Confirmed empirically: unlike
  # the sheet buttons elsewhere in this script (where the last/rightmost
  # anonymous button is always the primary action), this dialog's first
  # anonymous button is Enroll and the last is Cancel — clicking "last" here
  # silently cancels enrollment instead of completing it.
  # The label follows the guest's language: British, Australian and other
  # non-US English spell it "Enrol", so try both before the anonymous-button
  # fallback.
  CLICKED=0
  for LABEL in "Enroll" "Enrol"; do
    RES=$(osascript /tmp/ae/clickexact.scpt "$LABEL" "SecurityAgent" 2>&1)
    echo "$RES" | tee -a "$LOG"
    case "$RES" in
      clicked*) CLICKED=1; break ;;
    esac
  done
  if [ "$CLICKED" != "1" ]; then
    RES=$(osascript /tmp/ae/clickgeneric.scpt 1 "SecurityAgent" 2>&1)
    echo "$RES" | tee -a "$LOG"
    case "$RES" in
      clicked*) ;;
      *) log "No Enroll button matched; SecurityAgent contents: $(dumpproc SecurityAgent | tr '\n' ';')" ;;
    esac
  fi
else
  log "No password prompt appeared - profile may have failed to install earlier"
fi
`

// The relax writes the right and then fails. The cleanup must still put the
// backup back, so the right is never left relaxed by a failed relax.
func TestVOAuthRelaxRestoresWhenTheWriteFailsHalfWay(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	out := runAuthIn(t, dir, false, `
right_backup && touch "$DIR/fail-relax"
right_relax; echo "relax=$?"
echo "relaxed=$RIGHT_RELAXED"`)
	if got := harnessValue(out, "relax"); got != "1" {
		t.Errorf("relax=%q, want 1 (the write failed)\n%s", got, out)
	}
	if got := harnessValue(out, "relaxed"); got != "0" {
		t.Errorf("relaxed=%q, want 0 (the restore after the failed write cleared it)\n%s", got, out)
	}
	if got := harnessAuthState(t, out); got != authUserPlist {
		t.Errorf("after a failed relax the right is %q, want the original\n%s", got, out)
	}
}

// phase2Opts sets up one run of phase2_voiceover.
type phase2Opts struct {
	ready      []string // VoiceOver readiness answers ("ok" or "fail"); the last one repeats
	vostate    []string // answers to vostate.scpt, one per read; the last one repeats
	running    bool     // whether VoiceOver is running before the run (pgrep finds it)
	stuck      bool     // killall does not end VoiceOver, so only the wait and killall -9 follow
	initial    string   // the authorization right before the run
	failRelax  bool     // the relax writes the right and then fails
	failRead   bool     // the security read fails, so the right cannot be read or backed up
	audioMuted string   // what "output muted" reads as: "true", "false", or "" for an unreadable state
	locked     bool     // ioreg reports the session as locked (CGSSessionScreenIsLocked=Yes)
	// lockedChecks > 0: ioreg reports the session as locked for the first
	// lockedChecks calls and as unlocked after that. The calls are counted in
	// <dir>/ioreg-calls. It takes the place of locked.
	lockedChecks int
	// sessionEmpty > 0: lsappinfo names no front app for the first sessionEmpty
	// frontproc_vo checks (the login session is still loading), then Finder.
	// The checks are counted in <dir>/lsappinfo-calls.
	sessionEmpty int
	// voStartsAfter > 0: pgrep finds no VoiceOver for the first voStartsAfter
	// calls, then VoiceOver appears by itself (as it does at login). The calls
	// are counted in <dir>/pgrep-calls.
	voStartsAfter int
	// loginHelper: the login helper's plist is installed (VO_OFF_AGENT exists), so
	// VoiceOver is expected to be closed at login and the autostart wait is skipped.
	loginHelper bool
	after       string // bash run after phase2_voiceover returns, inside the subshell
}

// phase2Result is what one run left behind.
type phase2Result struct {
	dir    string   // temp dir: <dir>/home stands for $HOME
	out    string   // harness output, log lines included
	rc     string   // the code phase2_voiceover returned
	events []string // opens, VoiceOver moves and clicks, in order
	state  string   // the authorization right when the subshell exited
}

// runPhase2 runs phase2_voiceover in bash with stubs. osascript answers the
// VoiceOver readiness call from the ready queue and vostate.scpt from the vostate
// queue, and records each move and click in <dir>/events. A click also says
// whether the right was relaxed at that moment. The run is a subshell, so its
// EXIT trap runs when it ends, as it does in the real script.
func runPhase2(t *testing.T, o phase2Opts) phase2Result {
	t.Helper()
	dir := newAuthDir(t, o.initial)
	for name, lines := range map[string][]string{"q-ready": o.ready, "q-vostate": o.vostate} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if o.failRead {
		if err := os.WriteFile(filepath.Join(dir, "fail-read"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if o.failRelax {
		if err := os.WriteFile(filepath.Join(dir, "fail-relax"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if o.running {
		if err := os.WriteFile(filepath.Join(dir, "vo-up"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if o.loginHelper {
		if err := os.WriteFile(filepath.Join(dir, "voiceover-off.plist"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if o.stuck {
		if err := os.WriteFile(filepath.Join(dir, "vo-stuck"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// ioreg is always stubbed, so the host's real session state is never read.
	// A locked session records every notice, sudo and security call as an event
	// instead, so a test can show that nothing but the notice happened.
	lockedLine := ":"
	if o.locked {
		lockedLine = `echo '"CGSSessionScreenIsLocked"=Yes'`
	}
	lockStubs := `ioreg() { ` + lockedLine + `; }
`
	if o.lockedChecks > 0 {
		lockStubs = fmt.Sprintf(`ioreg() {
  local n=0
  if [ -e "$DIR/ioreg-calls" ]; then n=$(cat "$DIR/ioreg-calls"); fi
  n=$((n + 1))
  echo "$n" > "$DIR/ioreg-calls"
  if [ "$n" -le %d ]; then echo '"CGSSessionScreenIsLocked"=Yes'; fi
}
`, o.lockedChecks)
	}
	// The open stub also records "open -a VoiceOver" in the calls file, next to the
	// quits and killalls, so a test can check the order of a restart. A start brings
	// VoiceOver up (vo-up), as a real start does.
	openStub := `open() {
  echo "open $*" >> "$EV"
  if [ "$*" = "-a VoiceOver" ]; then
    echo "open -a VoiceOver" >> "$CALLS"
    : > "$DIR/vo-up"
  fi
}
`
	// lsappinfo is always stubbed, so frontproc_vo never asks the host's real session.
	frontStubs := fmt.Sprintf(`lsappinfo() {
  case "$1" in
    front) echo 'ASN:0x0-0x1:' ;;
    info)
      local n=0
      if [ -e "$DIR/lsappinfo-calls" ]; then n=$(cat "$DIR/lsappinfo-calls"); fi
      n=$((n + 1))
      echo "$n" > "$DIR/lsappinfo-calls"
      if [ "$n" -gt %d ]; then echo '"LSDisplayName"="Finder"'; fi
      ;;
  esac
}
`, o.sessionEmpty)
	pgrepStubs := ""
	if o.voStartsAfter > 0 {
		pgrepStubs = fmt.Sprintf(`pgrep() {
  local n=0
  if [ -e "$DIR/pgrep-calls" ]; then n=$(cat "$DIR/pgrep-calls"); fi
  n=$((n + 1))
  echo "$n" > "$DIR/pgrep-calls"
  if [ "$n" -eq %d ]; then : > "$DIR/vo-up"; fi
  [ -e "$DIR/vo-up" ]
}
`, o.voStartsAfter+1)
	}
	if o.locked {
		lockStubs += `sudo() { echo "sudo $*" >> "$EV"; }
security() { echo "security $*" >> "$EV"; }
notice() { echo "notice $1 | $2 | ${3:-}" >> "$EV"; }
`
	}
	body := `HOME="$DIR/home"
PANE_ID=com.apple.Profiles-Settings.extension
EV="$DIR/events"
AUDIO_MUTED="` + o.audioMuted + `"
: > "$EV"
` + lockStubs + openStub + frontStubs + pgrepStubs + `profiles() { echo "MDM enrollment: No"; }
qnext() {
  local n=0 f="$DIR/q-$1" c="$DIR/n-$1" line
  if [ -e "$c" ]; then n=$(cat "$c"); fi
  n=$((n + 1))
  echo "$n" > "$c"
  line=$(sed -n "${n}p" "$f")
  if [ -z "$line" ]; then line=$(tail -n 1 "$f"); fi
  printf '%s\n' "$line"
}
osascript() {
  case "$1" in
    -e)
      case "$2" in
        *"return content of last phrase"*)
          # "timeout" answers 124, what with_timeout returns for a killed probe.
          case "$(qnext ready)" in
            ok) return 0 ;;
            timeout) return 124 ;;
            *) return 1 ;;
          esac
          ;;
        *"output muted of"*) echo "$AUDIO_MUTED" ;;
        *"set volume output muted true"*) echo "mute" >> "$EV" ;;
        *"set volume without output muted"*) echo "unmute" >> "$EV" ;;
        *"to quit"*) echo "osascript $*" >> "$CALLS" ;;
      esac
      ;;
    *vostate.scpt) qnext vostate ;;
    *vomove.scpt) echo "$2" >> "$EV" ;;
    *voclick.scpt)
      if grep -q '<string>rule</string>' "$AUTHSTATE"; then
        echo "click $2 relaxed" >> "$EV"
      else
        echo "click $2 user" >> "$EV"
      fi
      ;;
  esac
}
# with_timeout runs its command with no watcher here. Its watcher times out on the
# real clock, so a loaded machine could kill a stubbed read and change how many
# reads the flow makes. A read that times out is simulated in the stubs instead.
with_timeout() { shift; "$@"; }
` + scriptSection(t, "# ---- VO-PHASE2-BEGIN ----", "# ---- VO-PHASE2-END ----") + `
phase2_voiceover
rc=$?
echo "phase2=$rc"
` + o.after + `
exit $rc
`
	out := runAuthIn(t, dir, true, body)
	raw, err := os.ReadFile(filepath.Join(dir, "events"))
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line != "" {
			events = append(events, line)
		}
	}
	return phase2Result{
		dir:    dir,
		out:    out,
		rc:     harnessValue(out, "phase2"),
		events: events,
		state:  harnessAuthState(t, out),
	}
}

// phase2Happy is the vostate queue of a run that reaches the Install button past
// the unsigned-profile warning. The reads, in order: the Profile Downloaded alert,
// the OK button (the cursor is already on it, so no move), one step past "Row A"
// to the profile row, the confirmation sheet, the warning, the first left move
// (the cursor is on Cancel), the Install button, and the password check.
var phase2Happy = []string{
	"Downloaded\tProfile Downloaded",
	"OK default button\tProfile Downloaded",
	"Row A\t",
	"MDM Profile\tMDM Profile, Profile not installed. Double-click to review.",
	"Dialog\tAre you sure you want to install this profile",
	"Cancel button\tThe author of this profile is unknown",
	"Cancel button\t",
	"Install button\t",
}

// phase2Events are the events of a run that reaches the profile row, relaxes the
// right, selects the row, double-clicks it, and presses through the confirmation sheet.
func phase2Events(dir string) []string {
	return []string{
		"open x-apple.systempreferences:com.apple.Profiles-Settings.extension",
		"open -a System Settings",
		"open " + filepath.Join(dir, "home", "Desktop", "mdm_enroll.mobileconfig"),
		"action",              // Profile Downloaded alert
		"right",               // one step to the profile row
		"action",              // selects the profile row
		"click twice relaxed", // the double-click on the row came after the relax and the select
		"action",              // the confirmation sheet
	}
}

func sameEvents(t *testing.T, got, want []string, out string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("events:\n got %q\nwant %q\n%s", got, want, out)
	}
}

func TestVOPhase2HappyPathRelaxesBeforeTheDoubleClickAndRestores(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: phase2Happy,
		running: true,
		initial: authUserPlist,
		after:   `right_restore; echo "restored=$?"`,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0\n%s", r.rc, r.out)
	}
	want := append(phase2Events(r.dir), "left", "action")
	sameEvents(t, r.events, want, r.out)
	if got := harnessValue(r.out, "restored"); got != "0" {
		t.Errorf("restored=%q, want 0\n%s", got, r.out)
	}
	if r.state != authUserPlist {
		t.Errorf("right after the run is not the original bytes:\n%q", r.state)
	}
}

func TestVOPhase2NoWarningSkipsTheInstallButton(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: []string{"Downloaded\tProfile Downloaded", "OK default button\tProfile Downloaded", "Row A\t", "MDM Profile\tMDM Profile, Profile not installed.", "Dialog\tAre you sure you want to install this profile", "Installing profile\t"},
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the install is already running)\n%s", r.rc, r.out)
	}
	sameEvents(t, r.events, phase2Events(r.dir), r.out)
	if r.state != authUserPlist {
		t.Errorf("right after the trap is not the original:\n%q", r.state)
	}
}

func TestVOPhase2ReturnsThreeWhenVoiceOverNeverAnswers(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"fail"},
		vostate: phase2Happy,
		running: false,
		initial: authUserPlist,
	})
	if r.rc != "3" {
		t.Fatalf("phase2=%q, want 3 (VoiceOver not ready)\n%s", r.rc, r.out)
	}
	// The start, then the one restart after the first fast failure. The fast
	// failure persists, so the other six attempts fail and no second restart runs.
	sameEvents(t, r.events, []string{"open -a VoiceOver", "open -a VoiceOver"}, r.out)
	if n := strings.Count(r.out, "VoiceOver did not answer"); n != 7 {
		t.Errorf("VoiceOver was asked %d times, want 7\n%s", n, r.out)
	}
	if n := strings.Count(r.out, voRestartLog); n != 1 {
		t.Errorf("VoiceOver was restarted %d times, want 1\n%s", n, r.out)
	}
	if got, want := voTimeline(t, r.dir), "open -a VoiceOver|quit|killall VoiceOver|open -a VoiceOver|quit|killall VoiceOver"; got != want {
		t.Errorf("VoiceOver calls=%q, want %q\n%s", got, want, r.out)
	}
	if !strings.Contains(r.out, "VoiceOver is not ready. Run Enable Auto-Enrollment Capabilities on Base VM on the base VM first.") {
		t.Errorf("the not-ready message is missing:\n%s", r.out)
	}
	if r.state != authUserPlist {
		t.Errorf("the right changed although VoiceOver never answered:\n%q", r.state)
	}
}

// voRestartLog is the log line that announces the one restart after a fast failure.
const voRestartLog = "VoiceOver scripting is not active; restarting VoiceOver once"

// voTimeline returns the VoiceOver calls in order, joined with "|": each quit as
// "quit", each killall as recorded, and each "open -a VoiceOver" as itself.
func voTimeline(t *testing.T, dir string) string {
	t.Helper()
	var got []string
	for _, l := range voCalls(t, dir) {
		switch {
		case strings.Contains(l, "to quit"):
			got = append(got, "quit")
		case strings.HasPrefix(l, "killall"), l == "open -a VoiceOver":
			got = append(got, l)
		}
	}
	return strings.Join(got, "|")
}

// A first readiness attempt that fails in under 3 s means VoiceOver started before
// its AppleScript setting was on. It is restarted once, and the flow goes on.
func TestVOPhase2RestartsVoiceOverOnceAfterFastFailure(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"fail", "ok"},
		vostate: phase2Happy,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the restart fixes the second attempt)\n%s", r.rc, r.out)
	}
	if n := strings.Count(r.out, voRestartLog); n != 1 {
		t.Errorf("VoiceOver was restarted %d times, want 1\n%s", n, r.out)
	}
	// The restart quits, killalls and starts VoiceOver in that order. Cleanup then
	// stops it again, because the restart made it one this flow started.
	if got, want := voTimeline(t, r.dir), "quit|killall VoiceOver|open -a VoiceOver|quit|killall VoiceOver"; got != want {
		t.Errorf("VoiceOver calls=%q, want %q\n%s", got, want, r.out)
	}
	if !strings.Contains(r.out, "Phase 2 (VoiceOver): backing up the authorization right") {
		t.Errorf("the flow did not continue after the restart:\n%s", r.out)
	}
}

// A first attempt that times out and a second that fails fast: the fast failure is
// the stale-VoiceOver sign, so VoiceOver is restarted once even though it is not
// the first attempt.
func TestVOPhase2RestartsVoiceOverOnAFastFailureAfterATimeout(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"timeout", "fail", "ok"},
		vostate: phase2Happy,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the restart fixes the third attempt)\n%s", r.rc, r.out)
	}
	if n := strings.Count(r.out, voRestartLog); n != 1 {
		t.Errorf("VoiceOver was restarted %d times, want 1\n%s", n, r.out)
	}
	if got, want := voTimeline(t, r.dir), "quit|killall VoiceOver|open -a VoiceOver|quit|killall VoiceOver"; got != want {
		t.Errorf("VoiceOver calls=%q, want %q\n%s", got, want, r.out)
	}
}

// On fresh clones the first AppleScript call can hang for 45 to 70 s while a
// permission prompt waits. Four timeouts in a row are waited through, the fifth
// attempt answers, and no timeout restarts VoiceOver.
func TestVOPhase2WaitsThroughFourTimeoutsBeforeVoiceOverAnswers(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"timeout", "timeout", "timeout", "timeout", "ok"},
		vostate: phase2Happy,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the fifth attempt answers)\n%s", r.rc, r.out)
	}
	if n := strings.Count(r.out, "VoiceOver did not answer"); n != 4 {
		t.Errorf("VoiceOver did not answer %d times, want 4\n%s", n, r.out)
	}
	if strings.Contains(r.out, voRestartLog) {
		t.Errorf("VoiceOver was restarted after a timeout:\n%s", r.out)
	}
	if got, want := voTimeline(t, r.dir), "quit|killall VoiceOver"; got != want {
		t.Errorf("VoiceOver calls=%q, want cleanup only (%q)\n%s", got, want, r.out)
	}
}

// A readiness attempt that times out (a permission prompt may be pending) is never
// a reason to restart VoiceOver.
func TestVOPhase2DoesNotRestartVoiceOverAfterTimeout(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"timeout", "ok"},
		vostate: phase2Happy,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the second attempt answers)\n%s", r.rc, r.out)
	}
	if strings.Contains(r.out, voRestartLog) {
		t.Errorf("VoiceOver was restarted after a timeout:\n%s", r.out)
	}
	if got, want := voTimeline(t, r.dir), "quit|killall VoiceOver"; got != want {
		t.Errorf("VoiceOver calls=%q, want cleanup only (%q)\n%s", got, want, r.out)
	}
}

func TestVOPhase2ReturnsFourWhenTheProfileRowIsMissing(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: []string{"Downloaded\tProfile Downloaded", "OK default button\tProfile Downloaded", "Row A\t"},
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "4" {
		t.Fatalf("phase2=%q, want 4 (row not found)\n%s", r.rc, r.out)
	}
	for _, e := range r.events {
		if strings.HasPrefix(e, "click") {
			t.Fatalf("clicked although the row was never found: %q\n%s", r.events, r.out)
		}
	}
	if r.state != authUserPlist {
		t.Errorf("the right changed although the row was never found:\n%q", r.state)
	}
}

// The warning is there, but the cursor never reaches Install: the helper makes
// four left moves, never presses anything else, and returns 6. The EXIT trap
// then puts the right back.
func TestVOPhase2ReturnsSixAndRestoresTheRightWhenInstallIsNotReached(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: []string{"Downloaded\tProfile Downloaded", "OK default button\tProfile Downloaded", "Row A\t", "MDM Profile\tMDM Profile, Profile not installed.", "Dialog\tAre you sure you want to install this profile", "Cancel button\tThe author of this profile is unknown", "Cancel button\t"},
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "6" {
		t.Fatalf("phase2=%q, want 6 (Install not reached)\n%s", r.rc, r.out)
	}
	want := append(phase2Events(r.dir), "left", "left", "left", "left")
	sameEvents(t, r.events, want, r.out)
	if r.state != authUserPlist {
		t.Errorf("after the trap the right is %q, want the original\n%s", r.state, r.out)
	}
}

// With the right unreadable, recovery cannot tell whether it is relaxed, and the
// backup fails: phase 2 returns 7 before anything is opened or pressed. (A right
// that reads as rule is recovered from the built-in copy first, so it is no
// longer a backup failure; see TestVOAuthRebootWithoutBackupRestoresTheBuiltInCopy.)
func TestVOPhase2ReturnsSevenWhenTheRightCannotBeBackedUp(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:    []string{"ok"},
		vostate:  phase2Happy,
		running:  true,
		initial:  authUserPlist,
		failRead: true,
	})
	if r.rc != "7" {
		t.Fatalf("phase2=%q, want 7 (no backup)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, "could not back up the authorization right: the guest password saved for this VM is needed for sudo. Enter it in Edit VM, SSH password.") {
		t.Errorf("the backup failure message is missing:\n%s", r.out)
	}
	if len(r.events) != 0 {
		t.Errorf("events=%q, want none: nothing may be opened or pressed without a backup\n%s", r.events, r.out)
	}
	if r.state != authUserPlist {
		t.Errorf("the right changed although the backup failed:\n%q", r.state)
	}
}

func TestVOPhase2ReturnsSevenWhenTheRightCannotBeRelaxed(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:     []string{"ok"},
		vostate:   phase2Happy,
		running:   true,
		initial:   authUserPlist,
		failRelax: true,
	})
	if r.rc != "7" {
		t.Fatalf("phase2=%q, want 7 (relax failed)\n%s", r.rc, r.out)
	}
	for _, e := range r.events {
		if strings.HasPrefix(e, "click") {
			t.Fatalf("clicked although the right was not relaxed: %q\n%s", r.events, r.out)
		}
	}
	if r.state != authUserPlist {
		t.Errorf("after the failed relax the right is %q, want the original\n%s", r.state, r.out)
	}
}

func TestVOPhase2LogsThePasswordPromptWhenItAppears(t *testing.T) {
	queue := append(append([]string{}, phase2Happy...), "Password secure text field\t")
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, "the admin password prompt appeared although the authorization right was relaxed; the install cannot continue") {
		t.Errorf("the password prompt was not logged:\n%s", r.out)
	}
	if strings.Contains(r.out, "was not relaxed") {
		t.Errorf("the password prompt message still says the right was not relaxed:\n%s", r.out)
	}
}

// with_timeout kills the sleeper, and bash must not print "Terminated: 15" for it.
func TestVOWithTimeoutLeavesNoTerminatedMessage(t *testing.T) {
	out, _ := runVOHarness(t, []string{"x"}, `with_timeout 1 /bin/sleep 30; echo "rc=$?"`)
	if got := harnessValue(out, "rc"); got != "124" {
		t.Fatalf("rc=%q, want 124 (timed out)\n%s", got, out)
	}
	if strings.Contains(out, "Terminated") {
		t.Errorf("the output has a bash job message for the killed sleeper:\n%s", out)
	}
}

// voWaitSheet is the Profile sheet text the double-click waits for.
const voWaitSheet = "Are you sure you want to install this profile"

// The mute is set before VoiceOver starts, and cleanup restores the sound once
// VoiceOver has quit.
func TestVOPhase2MutesBeforeOpeningVoiceOverAndUnmutesAfter(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:      []string{"ok"},
		vostate:    phase2Happy,
		running:    false,
		initial:    authUserPlist,
		audioMuted: "false",
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0\n%s", r.rc, r.out)
	}
	want := append([]string{"mute", "open -a VoiceOver"}, phase2Events(r.dir)...)
	want = append(want, "left", "action", "unmute")
	sameEvents(t, r.events, want, r.out)
	if !strings.Contains(r.out, "sound muted for the VoiceOver run") || !strings.Contains(r.out, "sound restored after the VoiceOver run") {
		t.Errorf("the mute or the restore is not logged:\n%s", r.out)
	}
}

// The return-3 path quits before any profile step, and the sound must still come back.
func TestVOPhase2UnmutesOnTheNotReadyPath(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:      []string{"fail"},
		vostate:    phase2Happy,
		running:    false,
		initial:    authUserPlist,
		audioMuted: "false",
	})
	if r.rc != "3" {
		t.Fatalf("phase2=%q, want 3 (VoiceOver not ready)\n%s", r.rc, r.out)
	}
	// The start, then the one restart after the fast failure, then the unmute.
	sameEvents(t, r.events, []string{"mute", "open -a VoiceOver", "open -a VoiceOver", "unmute"}, r.out)
}

// When the sound was already muted, or its state cannot be read, the script
// touches nothing and so restores nothing.
func TestVOPhase2LeavesAudioAloneWhenItWasMutedOrUnknown(t *testing.T) {
	for _, muted := range []string{"true", ""} {
		r := runPhase2(t, phase2Opts{
			ready:      []string{"ok"},
			vostate:    phase2Happy,
			running:    true,
			initial:    authUserPlist,
			audioMuted: muted,
		})
		if r.rc != "0" {
			t.Fatalf("audioMuted=%q: phase2=%q, want 0\n%s", muted, r.rc, r.out)
		}
		sameEvents(t, r.events, append(phase2Events(r.dir), "left", "action"), r.out)
	}
}

// A sheet that shows late: the first double-click does not bring it up, so the
// script double-clicks once more and waits another 40 s.
func TestVOPhase2SecondDoubleClickWhenTheSheetIsLate(t *testing.T) {
	queue := append([]string{}, phase2Happy[:4]...)
	for i := 0; i < 40; i++ {
		queue = append(queue, "Dialog\tBusy")
	}
	queue = append(queue, phase2Happy[4:]...)
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the second double-click brought the sheet up)\n%s", r.rc, r.out)
	}
	want := []string{
		"open x-apple.systempreferences:com.apple.Profiles-Settings.extension",
		"open -a System Settings",
		"open " + filepath.Join(r.dir, "home", "Desktop", "mdm_enroll.mobileconfig"),
		"action", "right", "action",
		"click twice relaxed", "click twice relaxed",
		"action", "left", "action",
	}
	sameEvents(t, r.events, want, r.out)
	if n := strings.Count(r.out, "not found after 40 s"); n != 1 {
		t.Errorf("the sheet wait ran %d times, want 1 (no second wait when the first one found it)\n%s", n, r.out)
	}
}

// When the sheet never shows, rc 5 comes only after the second 40 s wait.
func TestVOPhase2ReturnsFiveOnlyAfterTheSecondWait(t *testing.T) {
	queue := append([]string{}, phase2Happy[:4]...)
	for i := 0; i < 80; i++ {
		queue = append(queue, "Dialog\tBusy")
	}
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "5" {
		t.Fatalf("phase2=%q, want 5 (the sheet never came)\n%s", r.rc, r.out)
	}
	if n := strings.Count(r.out, "not found after 40 s"); n != 2 {
		t.Errorf("the sheet wait ran %d times, want 2\n%s", n, r.out)
	}
	clicks := 0
	for _, e := range r.events {
		if e == "click twice relaxed" {
			clicks++
		}
	}
	if clicks != 2 {
		t.Errorf("double-clicks=%d, want 2\n%s", clicks, r.out)
	}
	if !strings.Contains(r.out, "the install sheet was not reached") {
		t.Errorf("the not-reached message is missing:\n%s", r.out)
	}
}

// The unsigned-profile warning can show late: 20 busy reads, then the warning. The
// loop waits up to 40 s, so it still sees the warning and presses Install.
func TestVOPhase2WaitsUpTo40sForTheUnsignedWarning(t *testing.T) {
	queue := append([]string{}, phase2Happy[:5]...) // alert, profile row, confirmation sheet
	for i := 0; i < 20; i++ {
		queue = append(queue, "Busy\t")
	}
	queue = append(queue, phase2Happy[5:]...) // warning, Cancel, Install button
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0\n%s", r.rc, r.out)
	}
	if strings.Contains(r.out, "neither the unsigned-profile warning") {
		t.Errorf("the warning loop gave up before the late warning showed:\n%s", r.out)
	}
	sameEvents(t, r.events, append(phase2Events(r.dir), "left", "action"), r.out)
}

// When neither the warning nor the install shows, the loop runs out its 40 s, logs
// the real number, and the enrollment check decides. No Install walk happens.
func TestVOPhase2LogsTheWarningWaitAfter40s(t *testing.T) {
	queue := append([]string{}, phase2Happy[:5]...)
	queue = append(queue, "Busy\t") // the last line repeats for the rest of the loop
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the enrollment check decides)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, "neither the unsigned-profile warning nor the install showed within 40 s; the enrollment check decides") {
		t.Errorf("the warning wait message does not name 40 s:\n%s", r.out)
	}
	sameEvents(t, r.events, phase2Events(r.dir), r.out)
}

// The else branch is the Phase 2 text that macOS 27.2 and earlier run, so it
// must stay byte for byte as it was before the VoiceOver branch was added.
func TestVOPhase2ElseBranchIsTheOldBlockByteForByte(t *testing.T) {
	if want := "else\n" + phase2OldBlock + "fi\n"; !strings.Contains(autoEnrollScript, want) {
		t.Fatal("the else branch is not the old Phase 2 text byte for byte")
	}
}

// The VoiceOver branch tells the guest why Phase 2 failed. Codes 4 to 7 show the
// Enrollment failed notice with the reason and the log pointer. Code 0 shows nothing.
func TestVOPhase2FailureCodesShowAGuestNotice(t *testing.T) {
	const start = `if [ "$VO_MODE" = "1" ]; then` + "\n"
	const end = "\nelse\n"
	i := strings.Index(autoEnrollScript, start)
	if i < 0 {
		t.Fatal("autoEnrollScript has no VO_MODE branch")
	}
	j := strings.Index(autoEnrollScript[i:], end)
	if j < 0 {
		t.Fatal("no else after the VO_MODE branch")
	}
	// The branch body ends with the fi of its P2 checks. Close the outer if here.
	branch := autoEnrollScript[i:i+j+1] + "fi\n"
	const pointer = " See /tmp/auto_enroll.log on the guest."
	reasons := map[int]string{
		4: "The profile row was not found.",
		5: "The install sheet did not open.",
		6: "The Install button was not found.",
		7: "The authorization right could not be saved.",
	}
	for code := 0; code <= 7; code++ {
		harness := "set -u\n" +
			"VO_MODE=1\n" +
			"log() { :; }\n" +
			"notice() { echo \"NOTICE $1 | $2 | ${3:-}\"; }\n" +
			"right_restore() { :; }\n" +
			"phase2_voiceover() { return " + fmt.Sprint(code) + "; }\n" +
			branch
		out, _ := exec.Command("/bin/bash", "-c", harness).CombinedOutput()
		reason, failed := reasons[code]
		if !failed {
			if strings.Contains(string(out), "Enrollment failed") {
				t.Errorf("code %d: a success or unknown code must not show the failure notice\n%s", code, out)
			}
			continue
		}
		want := "NOTICE Enrollment failed | " + reason + pointer + " | 15\n"
		if !strings.Contains(string(out), want) {
			t.Errorf("code %d: want the notice %q, got:\n%s", code, want, out)
		}
		if !strings.Contains(string(out), "RESULT=NOT_ENROLLED") {
			t.Errorf("code %d: want RESULT=NOT_ENROLLED, got:\n%s", code, out)
		}
	}
}

func TestVOModeSelectsTheVoiceOverBranchFrom27_3(t *testing.T) {
	const start = "VO_MODE=0\n"
	const end = "VO_MODE=1; fi\n"
	i := strings.Index(autoEnrollScript, start)
	if i < 0 {
		t.Fatal("autoEnrollScript has no VO_MODE=0 assignment")
	}
	j := strings.Index(autoEnrollScript[i:], end)
	if j < 0 {
		t.Fatal("no end to the VO_MODE test")
	}
	snippet := autoEnrollScript[i : i+j+len(end)]
	cases := []struct{ version, mode string }{
		{"26.6.2", "0"}, {"27.2", "0"}, {"27.3", "1"}, {"27.3.1", "1"}, {"27.10", "1"},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "sw_vers"), []byte("#!/bin/sh\necho "+tc.version+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("/bin/bash", "-c", "set -u\n"+snippet+"echo \"VO_MODE=$VO_MODE\"\n")
		cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("macOS %s: bash: %v\n%s", tc.version, err, out)
		}
		if !strings.Contains(string(out), "VO_MODE="+tc.mode+"\n") {
			t.Errorf("macOS %s: want VO_MODE=%s, got:\n%s", tc.version, tc.mode, out)
		}
	}
}

func TestVOPhase2BranchExitsWithItsResultCodes(t *testing.T) {
	for _, want := range []string{`if [ "$VO_MODE" = "1" ]; then`, `echo "RESULT=VO_NOT_READY"`, `echo "RESULT=NOT_ENROLLED"`} {
		if !strings.Contains(autoEnrollScript, want) {
			t.Errorf("autoEnrollScript lacks %q", want)
		}
	}
}

func TestVOPhase2BlockIsDelimitedRightAfterTheHelpers(t *testing.T) {
	block := scriptSection(t, "# ---- VO-PHASE2-BEGIN ----", "# ---- VO-PHASE2-END ----")
	if !strings.Contains(block, "phase2_voiceover() {") {
		t.Error("the VO-PHASE2 block lacks phase2_voiceover")
	}
	if !strings.Contains(autoEnrollScript, "# ---- VO-HELPERS-END ----\n# ---- VO-PHASE2-BEGIN ----\n") {
		t.Error("VO-PHASE2-BEGIN does not directly follow VO-HELPERS-END")
	}
}

// Phase 3 puts the right back as soon as enrollment shows, so the window closes
// before the success notice.
func TestVOPhase3RestoresTheRightBeforeTheSuccessNotice(t *testing.T) {
	i := strings.Index(autoEnrollScript, `log "ENROLLED: $STATUS"`)
	if i < 0 {
		t.Fatal("no ENROLLED log line")
	}
	rest := autoEnrollScript[i:]
	j := strings.Index(rest, `notice "Enrollment complete"`)
	if j < 0 {
		t.Fatal("no success notice after the ENROLLED log line")
	}
	if !strings.Contains(rest[:j], "right_restore") {
		t.Errorf("right_restore is not called between the ENROLLED log line and the success notice")
	}
}

// TestEnrollResultErrorMessages pins the error text autoEnroll returns for each
// outcome of the enrollment script. Only RESULT=ENROLLED is success. The
// RESULT codes win over the exec error, because the script exits non-zero
// with a RESULT line and the specific message is the useful one.
func TestEnrollResultErrorMessages(t *testing.T) {
	cases := []struct {
		name      string
		stdout    string
		execError string
		wantNil   bool
		wantErr   string
	}{
		{
			name:    "enrolled is success",
			stdout:  "log line\nRESULT=ENROLLED\n",
			wantNil: true,
		},
		{
			name:      "enrolled wins over a stray exec error",
			stdout:    "RESULT=ENROLLED\n",
			execError: "exit status 1",
			wantNil:   true,
		},
		{
			name:      "vo not ready names the setup steps",
			stdout:    "RESULT=VO_NOT_READY\n",
			execError: "exit status 3",
			wantErr:   "this base VM is not set up for auto enroll with VoiceOver: open VM Management, Prepare VM for Jamf, and run Enable Auto-Enrollment Capabilities on Base VM on the base VM first",
		},
		{
			name:      "screen locked names the unlock step",
			stdout:    "RESULT=SCREEN_LOCKED\n",
			execError: "exit status 4",
			wantErr:   "the VM's screen is locked, so enrollment cannot drive it. Unlock the VM (for example from Screen Sharing or its window) and run Auto Enroll again. A VM that starts with nobody at the screen can lock right after autologin",
		},
		{
			name:      "oobe timeout",
			stdout:    "RESULT=OOBE_TIMEOUT\n",
			execError: "exit status 2",
			wantErr:   "Setup Assistant did not finish in time",
		},
		{
			name:      "exec error without a result code",
			stdout:    "some output\n",
			execError: "ssh: connect to host timed out",
			wantErr:   "enrollment script failed: ssh: connect to host timed out",
		},
		{
			name:    "no result and no exec error",
			stdout:  "some output\n",
			wantErr: "enrollment did not complete — see the task log",
		},
		{
			name:      "not enrolled falls through to the generic text",
			stdout:    "RESULT=NOT_ENROLLED\n",
			execError: "exit status 1",
			wantErr:   "enrollment script failed: exit status 1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := enrollResultError(tc.stdout, tc.execError)
			if tc.wantNil {
				if err != nil {
					t.Fatalf("enrollResultError() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("enrollResultError() = nil, want %q", tc.wantErr)
			}
			if err.Error() != tc.wantErr {
				t.Errorf("enrollResultError() = %q, want %q", err.Error(), tc.wantErr)
			}
		})
	}
}

// TestEnrollRetryable pins which script outcomes get another automatic run.
// "Guest not ready yet" codes retry, and so does a missed install sheet
// (NOT_ENROLLED). A run that enrolled, or that may have left the authorization
// right changed, never retries.
func TestEnrollRetryable(t *testing.T) {
	cases := []struct {
		name   string
		stdout string
		want   bool
	}{
		{name: "vo not ready retries", stdout: "RESULT=VO_NOT_READY\n", want: true},
		{name: "screen locked retries", stdout: "RESULT=SCREEN_LOCKED\n", want: true},
		{name: "not enrolled retries", stdout: "RESULT=NOT_ENROLLED\n", want: true},
		{name: "enrolled does not retry", stdout: "RESULT=ENROLLED\n", want: false},
		{name: "oobe timeout does not retry", stdout: "RESULT=OOBE_TIMEOUT\n", want: false},
		{name: "vo not ready with right not restored does not retry", stdout: "RESULT=VO_NOT_READY\nWARNING=RIGHT_NOT_RESTORED\n", want: false},
		{name: "not enrolled with right not restored does not retry", stdout: "RESULT=NOT_ENROLLED\nWARNING=RIGHT_NOT_RESTORED\n", want: false},
		{name: "empty does not retry", stdout: "", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := enrollRetryable(tc.stdout); got != tc.want {
				t.Errorf("enrollRetryable(%q) = %v, want %v", tc.stdout, got, tc.want)
			}
		})
	}
}

// TestEnrollMaxRunsIsThree pins the retry budget: at most three script runs per
// enrollment, with a positive boot settle before enrollment and after each guest
// restart. The waits themselves need a live guest, so they have no unit test.
func TestEnrollMaxRunsIsThree(t *testing.T) {
	if enrollMaxRuns != 3 {
		t.Errorf("enrollMaxRuns = %d, want 3", enrollMaxRuns)
	}
	if enrollBootSettle <= 0 {
		t.Errorf("enrollBootSettle = %v, want > 0", enrollBootSettle)
	}
}

// TestSettleRemaining pins how much of the boot settle is still left. A zero or
// future start time counts as unknown and waits nothing. The result is never
// negative and never more than settle.
func TestSettleRemaining(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	const settle = 90 * time.Second
	cases := []struct {
		name      string
		startedAt time.Time
		settle    time.Duration
		want      time.Duration
	}{
		{"zero start time is unknown", time.Time{}, settle, 0},
		{"started 10 s ago leaves 80 s", now.Add(-10 * time.Second), settle, 80 * time.Second},
		{"just started leaves the full settle", now, settle, settle},
		{"started 120 s ago leaves nothing", now.Add(-120 * time.Second), settle, 0},
		{"started exactly settle ago leaves nothing", now.Add(-settle), settle, 0},
		{"start in the future is treated as unknown", now.Add(5 * time.Second), settle, 0},
		{"settle 0 waits nothing", now, 0, 0},
		{"negative settle waits nothing", now, -time.Second, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := settleRemaining(tc.startedAt, now, tc.settle)
			if got != tc.want {
				t.Errorf("settleRemaining(%v, now, %v) = %v, want %v", tc.startedAt, tc.settle, got, tc.want)
			}
			if got < 0 || (tc.settle > 0 && got > tc.settle) {
				t.Errorf("settleRemaining = %v is outside [0, %v]", got, tc.settle)
			}
		})
	}
}

// TestRestartedSince pins when a retry counts as a real restart: the VM's
// StartedAt must be newer than the one read before the stop. A zero StartedAt
// means the VM is not running, so it never counts.
func TestRestartedSince(t *testing.T) {
	prev := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		prev time.Time
		cur  time.Time
		want bool
	}{
		{"zero and zero is not a restart", time.Time{}, time.Time{}, false},
		{"no earlier start and a start now is a restart", time.Time{}, prev, true},
		{"a later start is a restart", prev, prev.Add(time.Minute), true},
		{"the same start is not a restart", prev, prev, false},
		{"an earlier start is not a restart", prev, prev.Add(-time.Minute), false},
		{"a zero start after an earlier one is not a restart", prev, time.Time{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := restartedSince(tc.prev, tc.cur); got != tc.want {
				t.Errorf("restartedSince(%v, %v) = %v, want %v", tc.prev, tc.cur, got, tc.want)
			}
		})
	}
}

// TestEnrollRestartError pins the message autoEnroll returns when a retry could
// not restart the VM. It replaces the previous run's result, so the reason must
// show.
func TestEnrollRestartError(t *testing.T) {
	cases := []struct {
		reason string
		want   string
	}{
		{"the VM was busy", "enrollment did not complete, and the VM could not be restarted for another try: the VM was busy"},
		{"the VM did not start again", "enrollment did not complete, and the VM could not be restarted for another try: the VM did not start again"},
		{"the guest did not answer after the restart", "enrollment did not complete, and the VM could not be restarted for another try: the guest did not answer after the restart"},
		{"the task was cancelled", "enrollment did not complete, and the VM could not be restarted for another try: the task was cancelled"},
	}
	for _, tc := range cases {
		t.Run(tc.reason, func(t *testing.T) {
			err := enrollRestartError(tc.reason)
			if err == nil {
				t.Fatal("enrollRestartError returned nil, want an error")
			}
			if err.Error() != tc.want {
				t.Errorf("enrollRestartError(%q) = %q, want %q", tc.reason, err.Error(), tc.want)
			}
		})
	}
}

// withTimeoutFunc returns the with_timeout function alone, so a test can run it
// without the rest of the VO block.
func withTimeoutFunc(t *testing.T) string {
	t.Helper()
	block := voBlock(t)
	i := strings.Index(block, "with_timeout() {")
	if i < 0 {
		t.Fatal("VO helper block has no with_timeout() {")
	}
	end := strings.Index(block[i:], "\n}\n")
	if end < 0 {
		t.Fatal("with_timeout has no closing brace at column 0")
	}
	return block[i : i+end+3]
}

// TestVOWithTimeoutReportsTimeoutUnderLoad runs 12 timeouts at once, three batches
// over. Under load the kill can wake the caller's wait before the timeout marker
// exists, so a timed-out command used to report 143 instead of 124.
func TestVOWithTimeoutReportsTimeoutUnderLoad(t *testing.T) {
	script := withTimeoutFunc(t) + "\nwith_timeout 1 /bin/sleep 30; echo \"rc=$?\"\n"
	const n = 12
	for batch := 1; batch <= 3; batch++ {
		outs := make([]string, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				raw, err := exec.Command("/bin/bash", "-c", script).CombinedOutput()
				outs[i], errs[i] = string(raw), err
			}(i)
		}
		wg.Wait()
		for i := 0; i < n; i++ {
			if errs[i] != nil {
				t.Errorf("batch %d process %d: %v\n%s", batch, i, errs[i], outs[i])
				continue
			}
			if got := harnessValue(outs[i], "rc"); got != "124" {
				t.Errorf("batch %d process %d: rc=%q, want 124\n%s", batch, i, got, outs[i])
			}
		}
	}
}

// TestVOWithTimeoutReturnsZeroWhenTheCommandSucceeds checks that a quick success
// keeps status 0 and is not turned into a timeout.
func TestVOWithTimeoutReturnsZeroWhenTheCommandSucceeds(t *testing.T) {
	out, _ := runVOHarness(t, []string{"x"}, `with_timeout 5 sh -c 'exit 0'; echo "rc=$?"`)
	if got := harnessValue(out, "rc"); got != "0" {
		t.Fatalf("rc=%q, want the command's own status 0\n%s", got, out)
	}
}

// TestVOWithTimeoutKeepsASelfSignalStatusWithoutATimeout checks that a command
// that dies of SIGTERM on its own, before any timeout, keeps 143.
func TestVOWithTimeoutKeepsASelfSignalStatusWithoutATimeout(t *testing.T) {
	out, _ := runVOHarness(t, []string{"x"}, `with_timeout 5 sh -c 'kill -TERM $$'; echo "rc=$?"`)
	if got := harnessValue(out, "rc"); got != "143" {
		t.Fatalf("rc=%q, want the command's own status 143 (no timeout)\n%s", got, out)
	}
}

// phase2Fillers returns n reads that show neither the alert nor the profile row.
// Each text is unique, so vo_goto_text only ever moves right.
func phase2Fillers(prefix string, n int) []string {
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, fmt.Sprintf("%s %d\t", prefix, i))
	}
	return out
}

// phase2LateAlert is the vostate queue of a run whose Profile Downloaded alert is
// not up during the 12 s wait. The first walk to the row reads 40 times and misses.
// Then the alert shows with the cursor on its heading: the late-alert check reads
// it, the walk to the OK button reads the heading once more (one move right), and
// the next read is the OK button.
func phase2LateAlert(rest []string) []string {
	queue := phase2Fillers("Wait", 12)
	queue = append(queue, phase2Fillers("Miss", 40)...)
	queue = append(queue, "Downloaded\tProfile Downloaded", "Downloaded\tProfile Downloaded", "OK default button\tProfile Downloaded")
	return append(queue, rest...)
}

// The alert is absent: the wait gives up after 12 s, not 30, and the flow still
// reaches the profile row. The alert's "action" is not in the events.
func TestVOPhase2AbsentAlertWaitsAtMostTwelveSeconds(t *testing.T) {
	queue := append(phase2Fillers("Wait", 12), phase2Happy[2:]...)
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the row is reached without the alert)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, `"Profile Downloaded" not found after 12 s`) {
		t.Errorf("the alert wait did not stop after 12 s:\n%s", r.out)
	}
	if strings.Contains(r.out, "after 30 s") {
		t.Errorf("the alert wait still runs 30 s:\n%s", r.out)
	}
	// Reads: 12 for the alert wait, then the walk to the row, the sheet, the
	// warning, the Cancel and Install reads, and the last state read. 19 in all.
	if got := readCount(t, r.dir, "vostate"); got != 19 {
		t.Errorf("state reads=%d, want 19 (12 for the alert wait)\n%s", got, r.out)
	}
	want := []string{
		"open x-apple.systempreferences:com.apple.Profiles-Settings.extension",
		"open -a System Settings",
		"open " + filepath.Join(r.dir, "home", "Desktop", "mdm_enroll.mobileconfig"),
		"right", "action", "click twice relaxed", "action", "left", "action",
	}
	sameEvents(t, r.events, want, r.out)
}

// The alert comes late and its heading holds the cursor. The first walk misses the
// row, the script walks one step right to the OK button and presses it once (not
// the heading), and the second walk reaches the row.
func TestVOPhase2LateAlertIsPressedOnceAndTheRowIsReachedAfterward(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: phase2LateAlert(phase2Happy[2:]),
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the second walk reaches the row)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, "the Profile Downloaded alert came late and holds the cursor; pressing its OK button") {
		t.Errorf("the late-alert branch was not logged:\n%s", r.out)
	}
	want := []string{"open x-apple.systempreferences:com.apple.Profiles-Settings.extension", "open -a System Settings", "open " + filepath.Join(r.dir, "home", "Desktop", "mdm_enroll.mobileconfig")}
	for i := 0; i < 40; i++ {
		want = append(want, "right")
	}
	want = append(want, "right", "action", "right", "action", "click twice relaxed", "action", "left", "action")
	sameEvents(t, r.events, want, r.out)
}

// The alert comes late, its OK button is pressed, and the row is still missing:
// rc 4, the alert pressed once, and the right never relaxed.
func TestVOPhase2LateAlertAndStillNoRowReturnsFourAndLeavesTheRightAlone(t *testing.T) {
	queue := phase2LateAlert(phase2Fillers("Miss2", 40))
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "4" {
		t.Fatalf("phase2=%q, want 4 (the row is still missing after the late alert)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, "the MDM profile row was not found after the late alert was handled") {
		t.Errorf("the second-walk miss is not logged:\n%s", r.out)
	}
	actions, clicks := 0, 0
	for _, e := range r.events {
		switch {
		case e == "action":
			actions++
		case strings.HasPrefix(e, "click"):
			clicks++
		}
	}
	if actions != 1 || clicks != 0 {
		t.Errorf("actions=%d clicks=%d, want 1 and 0 (the alert pressed once, no double-click)\n%s", actions, clicks, r.out)
	}
	if r.state != authUserPlist {
		t.Errorf("the right changed although the row was never reached:\n%q", r.state)
	}
}

// The alert shows with the cursor on its heading. The script walks right to the
// OK button (two moves), presses it once, and only then walks to the row. A press
// on the heading would do nothing, so there is exactly one action before the row.
func TestVOPhase2AlertCursorOnHeadingWalksToOKAndPressesOnce(t *testing.T) {
	queue := []string{
		"Heading\tProfile Downloaded",
		"Heading\tProfile Downloaded",
		"Message\tProfile Downloaded",
		"OK default button\tProfile Downloaded",
	}
	queue = append(queue, phase2Happy[2:]...)
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0\n%s", r.rc, r.out)
	}
	want := []string{
		"open x-apple.systempreferences:com.apple.Profiles-Settings.extension",
		"open -a System Settings",
		"open " + filepath.Join(r.dir, "home", "Desktop", "mdm_enroll.mobileconfig"),
		"right", "right", "action",
		"right", "action", "click twice relaxed", "action", "left", "action",
	}
	sameEvents(t, r.events, want, r.out)
}

// The alert shows with the cursor already on its OK button: the script presses it
// at once, with no move before the press.
func TestVOPhase2AlertCursorOnOKPressesAtOnceWithoutMoves(t *testing.T) {
	queue := []string{
		"OK default button\tProfile Downloaded",
		"OK default button\tProfile Downloaded",
	}
	queue = append(queue, phase2Happy[2:]...)
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, `VoiceOver: reached "OK default button" at step 1`) {
		t.Errorf("the OK button was not reached on the first read:\n%s", r.out)
	}
	sameEvents(t, r.events, append(phase2Events(r.dir), "left", "action"), r.out)
}

// The OK button cannot be reached in 6 steps: nothing is pressed for the alert,
// the log says so, and the flow goes on to the profile row as before.
func TestVOPhase2AlertOKUnreachableIsNotPressedAndFlowContinues(t *testing.T) {
	queue := []string{"Heading\tProfile Downloaded"}
	queue = append(queue, phase2Fillers("Other", 6)...)
	queue = append(queue, phase2Happy[2:]...)
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the flow goes on to the row)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, "the OK default button was not reached in 6 steps; not pressing") {
		t.Errorf("the unreachable OK button is not logged:\n%s", r.out)
	}
	want := []string{
		"open x-apple.systempreferences:com.apple.Profiles-Settings.extension",
		"open -a System Settings",
		"open " + filepath.Join(r.dir, "home", "Desktop", "mdm_enroll.mobileconfig"),
	}
	for i := 0; i < 6; i++ {
		want = append(want, "right")
	}
	want = append(want, "right", "action", "click twice relaxed", "action", "left", "action")
	sameEvents(t, r.events, want, r.out)
}

// accessPromptEvents is the event list of a run whose access prompt is answered
// once: one move right to Allow, the press, then the usual profile row.
func accessPromptEvents(dir string) []string {
	return []string{
		"open x-apple.systempreferences:com.apple.Profiles-Settings.extension",
		"open -a System Settings",
		"open " + filepath.Join(dir, "home", "Desktop", "mdm_enroll.mobileconfig"),
		"right", "action", // Don't Allow to Allow, then the press on Allow
		"right", "action", "click twice relaxed", "action", "left", "action",
	}
}

// The access prompt shows during the 12 s alert wait. The read on the message
// starts the walk: one move past Don't Allow, one press on Allow. The read after
// the press is the wait's look 2, and the wait's other 10 looks follow it. The
// row is then reached as before.
func TestVOPhase2AccessPromptDuringAlertWaitIsAllowedOnce(t *testing.T) {
	queue := []string{
		"Help button\t",
		"Msg\twants access to control VoiceOver",
		"Don't Allow button\t",
		"Allow default button\t",
	}
	queue = append(queue, phase2Fillers("Wait", 11)...) // the re-read, then the other 10 looks
	queue = append(queue, phase2Happy[2:]...)
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the prompt is allowed and the row is reached)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, "asks to let tart-guest-agent control VoiceOver") {
		t.Errorf("the access prompt is not logged:\n%s", r.out)
	}
	sameEvents(t, r.events, accessPromptEvents(r.dir), r.out)
}

// The access prompt shows after the 12 s alert wait, while the walk to the profile
// row runs. The walk allows it once and then reaches the row. The read after the
// press is the row's "Row A" read, which the walk moves past, so the row is
// reached at step 2: the prompt read is not a step of its own.
func TestVOPhase2AccessPromptDuringRowWalkIsAllowedOnce(t *testing.T) {
	queue := phase2Fillers("Wait", 12)
	queue = append(queue,
		"Msg\twants access to control VoiceOver",
		"Don't Allow button\t",
		"Allow default button\t",
	)
	queue = append(queue, phase2Happy[2:]...)
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the prompt is allowed and the row is reached)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, "asks to let tart-guest-agent control VoiceOver") {
		t.Errorf("the access prompt is not logged:\n%s", r.out)
	}
	if !strings.Contains(r.out, `VoiceOver: reached "Profile not installed" at step 2`) {
		t.Errorf("the row is not reached at step 2; the prompt read must not count as a walk step:\n%s", r.out)
	}
	sameEvents(t, r.events, accessPromptEvents(r.dir), r.out)
}

// Allow is not reached in 8 steps: nothing is pressed for the prompt, the walk
// logs that, and the flow goes on to the profile row.
func TestVOPhase2AccessPromptAllowUnreachableIsNotPressed(t *testing.T) {
	queue := phase2Fillers("Wait", 12)
	queue = append(queue, "Msg\twants access to control VoiceOver")
	queue = append(queue, phase2Fillers("Other", 8)...)
	queue = append(queue, phase2Happy[2:]...)
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the flow goes on to the row)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, `"Allow default button" not reached in 8 steps`) {
		t.Errorf("the unreachable Allow button is not logged:\n%s", r.out)
	}
	// The read after the failed walk is the re-read, and it is the walk's step 1.
	if !strings.Contains(r.out, `VoiceOver: reached "Profile not installed" at step 2`) {
		t.Errorf("the row is not reached at step 2; the re-read after the failed walk must be step 1:\n%s", r.out)
	}
	want := []string{
		"open x-apple.systempreferences:com.apple.Profiles-Settings.extension",
		"open -a System Settings",
		"open " + filepath.Join(r.dir, "home", "Desktop", "mdm_enroll.mobileconfig"),
	}
	for i := 0; i < 8; i++ {
		want = append(want, "right") // the walk moves past each of the 8 reads
	}
	want = append(want, "right", "action", "click twice relaxed", "action", "left", "action")
	sameEvents(t, r.events, want, r.out)
}

// While the prompt is being walked, the last phrase can still hold the prompt's
// text. That read must not start a second prompt walk (which would return at once
// and burn a step without moving). The walk goes on as usual: one move past Don't
// Allow, one press on Allow.
func TestVOPhase2AccessPromptStillInPhraseWhileWalkingStillReachesAllow(t *testing.T) {
	queue := phase2Fillers("Wait", 12)
	queue = append(queue,
		"Msg\twants access to control VoiceOver",
		"Don't Allow button\tVoiceOver wants access to control VoiceOver",
		"Allow default button\t",
	)
	queue = append(queue, phase2Happy[2:]...)
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the prompt is allowed and the row is reached)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, `VoiceOver: reached "Profile not installed" at step 2`) {
		t.Errorf("the row is not reached at step 2; the prompt read must not count as a walk step:\n%s", r.out)
	}
	sameEvents(t, r.events, accessPromptEvents(r.dir), r.out)
}

// The access prompt shows on a read of the 40 s unsigned-profile warning loop. The
// read starts the walk to Allow, and its re-read is the warning text, so the loop
// sees the warning and the Install button is still pressed.
func TestVOPhase2AccessPromptDuringWarningLoopIsAllowed(t *testing.T) {
	queue := append([]string{}, phase2Happy[:5]...) // alert, profile row, confirmation sheet
	queue = append(queue,
		"Msg\twants access to control VoiceOver",
		"Don't Allow button\t",
		"Allow default button\t",
	)
	queue = append(queue, phase2Happy[5:]...) // warning, Cancel, Install button
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the prompt is allowed and the Install button is pressed)\n%s", r.rc, r.out)
	}
	if !strings.Contains(r.out, "VoiceOver: Allow pressed") {
		t.Errorf("the Allow press is not logged:\n%s", r.out)
	}
	want := append(phase2Events(r.dir),
		"right", "action", // the prompt walk: past Don't Allow, then Allow
		"left", "action", // the Install walk moves from Cancel to Install, then the press
	)
	sameEvents(t, r.events, want, r.out)
}

// The access prompt shows on a vo_text read of the Install button walk. That read
// starts the walk to Allow, and its re-read is the Install button, so the walk
// presses the button and never treats the prompt text as a cursor position.
func TestVOPhase2AccessPromptDuringInstallButtonWalkIsAllowed(t *testing.T) {
	queue := append([]string{}, phase2Happy[:7]...) // through the Cancel read that the walk moves past
	queue = append(queue,
		"Msg\twants access to control VoiceOver",
		"Don't Allow button\t",
		"Allow default button\t",
	)
	queue = append(queue, phase2Happy[7:]...) // the Install button
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: queue,
		running: true,
		initial: authUserPlist,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the walk goes on and the Install button is pressed)\n%s", r.rc, r.out)
	}
	if strings.Count(r.out, "VoiceOver: Allow pressed") != 1 {
		t.Errorf("want exactly one Allow press logged:\n%s", r.out)
	}
	want := append(phase2Events(r.dir),
		"left",            // the Install walk's first read is Cancel: one move left
		"right", "action", // the prompt read: past Don't Allow, then Allow
		"action", // the press on Install
	)
	sameEvents(t, r.events, want, r.out)
}

// readCount returns how many reads the stub counted for name in dir.
func readCount(t *testing.T, dir, name string) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "n-"+name))
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if _, err := fmt.Sscan(string(raw), &n); err != nil {
		t.Fatal(err)
	}
	return n
}

// rightBackupFile is the backup right_backup writes, inside the temp dir that
// stands for /var/db/tart-oven.
func rightBackupFile(dir string) string {
	return filepath.Join(dir, "root", "right-orig.plist")
}

// builtinRightCopy returns what right_builtin_plist prints.
func builtinRightCopy(t *testing.T) string {
	t.Helper()
	dir := newAuthDir(t, authUserPlist)
	runAuthIn(t, dir, false, `right_builtin_plist > "$DIR/builtin.plist"`)
	raw, err := os.ReadFile(filepath.Join(dir, "builtin.plist"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// readRightState returns the right as the harness security stub left it.
func readRightState(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Item 2 of the security review: the built-in copy must carry the standard
// keys, since it is what gets written back when no backup survives.
func TestVOAuthBuiltinRightCopyHasTheStandardKeys(t *testing.T) {
	plist := builtinRightCopy(t)
	want := map[string]string{
		"allow-root":        `<false/>`,
		"authenticate-user": `<true/>`,
		"class":             `<string>user</string>`,
		"comment":           `<string>This right is used by UserManagement to ask for an admin password.</string>`,
		"group":             `<string>admin</string>`,
		"password-only":     `<true/>`,
		"session-owner":     `<false/>`,
		"shared":            `<false/>`,
		"timeout":           `<integer>2147483647</integer>`,
		"tries":             `<integer>10000</integer>`,
		"version":           `<integer>1</integer>`,
	}
	for key, value := range want {
		re := regexp.MustCompile(`<key>` + regexp.QuoteMeta(key) + `</key>\s*` + regexp.QuoteMeta(value))
		if !re.MatchString(plist) {
			t.Errorf("built-in copy lacks %s = %s\n%s", key, value, plist)
		}
	}
}

// The backup lives in the root-owned directory, is hashed when taken, and the
// hash is the one right_restore compares against.
func TestVOAuthBackupIsHashedInTheRootDirectory(t *testing.T) {
	if !strings.Contains(autoEnrollScript, "RIGHT_BACKUP=/var/db/tart-oven/right-orig.plist") {
		t.Fatal("RIGHT_BACKUP is not in /var/db/tart-oven")
	}
	if !strings.Contains(autoEnrollScript, "root install -d -m 700 -o root") {
		t.Fatal("the backup directory is not created as root with mode 700")
	}
	dir := newAuthDir(t, authUserPlist)
	// The backup is removed on exit (cleanup), so copy it while the run is live.
	out := runAuthIn(t, dir, false, `right_backup; echo "backup=$?"; echo "sha=$RIGHT_BACKUP_SHA"; cp "$RIGHT_BACKUP" "$DIR/copy-of-backup"`)
	if got := harnessValue(out, "backup"); got != "0" {
		t.Fatalf("backup=%q, want 0\n%s", got, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "copy-of-backup"))
	if err != nil {
		t.Fatalf("backup not written: %v", err)
	}
	if string(raw) != authUserPlist {
		t.Errorf("backup bytes differ from the original:\n%q", raw)
	}
	sum := sha256.Sum256(raw)
	if got, want := harnessValue(out, "sha"), hex.EncodeToString(sum[:]); got != want {
		t.Errorf("RIGHT_BACKUP_SHA=%q, want %q", got, want)
	}
}

// Item 3: a backup replaced between backup and restore is not written back.
// The built-in copy is written instead, and the right ends as the built-in copy.
func TestVOAuthTamperedBackupFallsBackToTheBuiltInCopy(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	out := runAuthIn(t, dir, false, `
right_backup && right_relax
printf '%s\n' '<plist>replaced by the user</plist>' > "$RIGHT_BACKUP"
right_restore; echo "restore=$?"`)
	if got := harnessValue(out, "restore"); got != "0" {
		t.Errorf("restore=%q, want 0\n%s", got, out)
	}
	if !strings.Contains(out, "built-in copy") {
		t.Errorf("no log line saying the built-in copy was used:\n%s", out)
	}
	if got := harnessAuthState(t, out); got != builtinRightCopy(t) {
		t.Errorf("right after a tampered backup is not the built-in copy:\n%q", got)
	}
}

// Item 2: after a reboot /tmp is empty and the backup may be gone, while the
// right still reads as class rule. Recovery writes back the built-in copy.
func TestVOAuthRebootWithoutBackupRestoresTheBuiltInCopy(t *testing.T) {
	dir := newAuthDir(t, authRulePlist)
	out := runAuthIn(t, dir, false, `right_recover_stale; echo "recover=$?"`)
	if got := harnessValue(out, "recover"); got != "0" {
		t.Fatalf("recover=%q, want 0\n%s", got, out)
	}
	if !strings.Contains(out, "built-in copy") {
		t.Errorf("no log line naming the built-in copy:\n%s", out)
	}
	if got := harnessAuthState(t, out); got != builtinRightCopy(t) {
		t.Errorf("right after recovery without a backup is not the built-in copy:\n%q", got)
	}
}

// Item 6: when the right cannot be read (no root access) recovery says so and
// does not claim that an earlier run left the right relaxed.
func TestVOAuthRecoverStaleSkipsWhenTheRightCannotBeRead(t *testing.T) {
	dir := newAuthDir(t, authRulePlist)
	if err := os.WriteFile(rightBackupFile(dir), []byte(authUserPlist), 0o600); err != nil {
		t.Fatal(err)
	}
	out := runAuthIn(t, dir, false, `touch "$DIR/fail-read"; right_recover_stale; echo "recover=$?"`)
	if got := harnessValue(out, "recover"); got != "1" {
		t.Errorf("recover=%q, want 1\n%s", got, out)
	}
	if !strings.Contains(out, "cannot read the authorization right (no root access); skipping recovery") {
		t.Errorf("no skip message:\n%s", out)
	}
	if strings.Contains(out, "previous run") {
		t.Errorf("claims a previous run left the right relaxed although it was never read:\n%s", out)
	}
	if got := readRightState(t, dir); got != authRulePlist {
		t.Errorf("the right changed although it could not be read:\n%q", got)
	}
}

// A stale backup with the right already user is removed, so none is left behind.
func TestVOAuthRecoverStaleRemovesAStaleBackupWhenTheRightIsUser(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	if err := os.WriteFile(rightBackupFile(dir), []byte(authUserPlist), 0o600); err != nil {
		t.Fatal(err)
	}
	out := runAuthIn(t, dir, false, `right_recover_stale; echo "recover=$?"`)
	if got := harnessValue(out, "recover"); got != "0" {
		t.Errorf("recover=%q, want 0\n%s", got, out)
	}
	if _, err := os.Stat(rightBackupFile(dir)); !os.IsNotExist(err) {
		t.Errorf("stale backup left behind (err=%v)", err)
	}
}

// Item 1: each signal that can end the run must reach the EXIT trap and put the
// right back. The run is relaxed, then sent the signal while it waits.
func relaxThenSignal(t *testing.T, sig syscall.Signal) (state, out string) {
	t.Helper()
	dir := newAuthDir(t, authUserPlist)
	body := `right_backup && right_relax
: > "$DIR/ready"
/bin/sleep 20 >/dev/null 2>&1 &
echo $! > "$DIR/sleeppid"
wait`
	cmd := exec.Command("/bin/bash", "-c", authScript(t, dir, false, body))
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pid, err := os.ReadFile(filepath.Join(dir, "sleeppid")); err == nil {
			_ = exec.Command("kill", strings.TrimSpace(string(pid))).Run()
		}
	})
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("script never reached its wait:\n%s", buf.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := readRightState(t, dir); got == authUserPlist {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("the right was not relaxed before the signal; the test would prove nothing\n%s", buf.String())
	}
	if err := cmd.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	return readRightState(t, dir), buf.String()
}

func TestVOAuthEachEndingSignalRestoresTheRight(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGPIPE} {
		t.Run(sig.String(), func(t *testing.T) {
			got, out := relaxThenSignal(t, sig)
			if got != authUserPlist {
				t.Errorf("after %s the right is %q, want the original\n%s", sig, got, out)
			}
		})
	}
}

// A run whose stdout is closed (the host went away) hits SIGPIPE on its next
// echo. That must still end in the restore.
func TestVOAuthClosedStdoutStillRestoresTheRight(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	body := `right_backup && right_relax
i=0
while [ "$i" -lt 100000 ]; do echo "RESULT=NOT_ENROLLED"; i=$((i + 1)); done
exit 1`
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	cmd := exec.Command("/bin/bash", "-c", authScript(t, dir, false, body))
	cmd.Stdout = w
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	_ = cmd.Wait()
	if got := readRightState(t, dir); got != authUserPlist {
		t.Errorf("with stdout closed the right is %q, want the original\n%s", got, errBuf.String())
	}
}

// Item 1: the script traps SIGPIPE next to the others.
func TestVOAuthScriptTrapsSIGPIPE(t *testing.T) {
	if !strings.Contains(autoEnrollScript, "trap 'exit 141' PIPE") {
		t.Error("autoEnrollScript lacks trap 'exit 141' PIPE")
	}
}

// Item 1: every RESULT line that can follow a relax calls right_restore first,
// so the restore does not depend on the EXIT trap alone. OOBE_TIMEOUT never
// relaxes and is left out.
func TestVOAuthResultLinesFollowAnExplicitRestore(t *testing.T) {
	lines := strings.Split(autoEnrollScript, "\n")
	checked := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, `echo "RESULT=`) || strings.Contains(trimmed, "OOBE_TIMEOUT") {
			continue
		}
		checked++
		found := false
		for j := i - 4; j < i && j >= 0; j++ {
			if strings.TrimSpace(lines[j]) == "right_restore" {
				found = true
			}
		}
		if !found {
			t.Errorf("line %d (%s) is not preceded by right_restore", i+1, trimmed)
		}
	}
	if checked != 5 {
		t.Errorf("checked %d RESULT lines, want 5 (VO_NOT_READY, SCREEN_LOCKED, NOT_ENROLLED twice, ENROLLED)", checked)
	}
}

// The stub sudo is strict like the real one: prime and use must share one shell,
// and a repeated -S or -p is a usage error.
func TestVOAuthSudoStubIsStrictLikeRealSudo(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	out := runAuthIn2(t, dir, "", `
sudo -n true >/dev/null 2>&1; echo "cold=$?"
printf '%s\n' test-pass | sudo -S -p '' -v >/dev/null 2>&1; echo "prime=$?"
sudo -n true >/dev/null 2>&1; echo "warm=$?"
echo "fresh=$(sudo -n true >/dev/null 2>&1; echo $?)"
printf '%s\n' test-pass | sudo -S -p '' -S -p '' -v >/dev/null 2>&1; echo "repeat=$?"`)
	for key, want := range map[string]string{"cold": "1", "prime": "0", "warm": "0", "fresh": "1", "repeat": "1"} {
		if got := harnessValue(out, key); got != want {
			t.Errorf("%s=%q, want %q\n%s", key, got, want, out)
		}
	}
}

// Item 5(b): the helpers still work when every sudo reads its password from
// stdin, as rewriteSudoForStdin makes them. The VO block must give the rewrite
// nothing to match: every sudo is written as "sudo", with the quote right after
// the word, so no -S or -p is doubled and no sudo -S is left unquoted.
func TestVOAuthHelpersWorkWithSudoRewrittenForStdin(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	block := voBlock(t)
	if strings.Contains(block, "-S -p '' -S") {
		t.Error("the VO block repeats -S -p '' -S, which real sudo rejects")
	}
	if strings.Contains(block, "sudo -S") {
		t.Error("the VO block has an unquoted sudo -S, which rewriteSudoForStdin rewrites")
	}
	section := rewriteSudoForStdin(scriptSection(t, `NOTICE_PID=""`, "# ---- VO-HELPERS-END ----"))
	for i, line := range strings.Split(block, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue // comments are not run; the rewrite may touch them harmlessly
		}
		if rewriteSudoForStdin(line) != line {
			t.Errorf("rewriteSudoForStdin changes VO block line %d: %s", i+1, strings.TrimSpace(line))
		}
	}
	out := runAuthIn2(t, dir, section, `
right_backup; echo "backup=$?"
right_relax; echo "relax=$?"
echo "mid=$(right_current_class)"
right_restore; echo "restore=$?"`)
	for key, want := range map[string]string{"backup": "0", "relax": "0", "mid": "rule", "restore": "0"} {
		if got := harnessValue(out, key); got != want {
			t.Errorf("%s=%q, want %q\n%s", key, got, want, out)
		}
	}
	if got := harnessAuthState(t, out); got != authUserPlist {
		t.Errorf("the right did not end restored:\n%q\n%s", got, out)
	}
}

// runAuthIn2 is runAuthIn for a section that has already been transformed.
func runAuthIn2(t *testing.T, dir, section, body string) string {
	t.Helper()
	out, err := exec.Command("/bin/bash", "-c", authScriptWith(t, dir, section, false, body)).CombinedOutput()
	if err != nil {
		t.Fatalf("harness: %v\n%s", err, out)
	}
	return string(out)
}

// Item 5(a): log, notice and echo messages never say "sudo " followed by a
// space, because rewriteSudoForStdin would rewrite it into a command on the guest.
func TestVOAuthMessagesNeverSayRunSudo(t *testing.T) {
	for i, line := range strings.Split(autoEnrollScript, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if !strings.Contains(line, "sudo ") {
			continue
		}
		if strings.HasPrefix(trimmed, "log ") || strings.HasPrefix(trimmed, "notice ") || strings.HasPrefix(trimmed, "echo ") {
			t.Errorf("line %d is a message that says sudo: %s", i+1, trimmed)
		}
	}
}

// Item 4: a failed restore prints WARNING=RIGHT_NOT_RESTORED on stdout, so the
// caller can tell a relaxed right from a restored one.
func TestVOAuthFailedRestorePrintsTheWarningLine(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	out := runAuthIn(t, dir, false, `right_backup && right_relax
touch "$DIR/fail-write"
right_restore; echo "restore=$?"`)
	if got := harnessValue(out, "restore"); got != "1" {
		t.Fatalf("restore=%q, want 1\n%s", got, out)
	}
	found := false
	for _, line := range strings.Split(out, "\n") {
		if line == "WARNING=RIGHT_NOT_RESTORED" {
			found = true
		}
	}
	if !found {
		t.Errorf("no WARNING=RIGHT_NOT_RESTORED line on stdout:\n%s", out)
	}
	if !strings.Contains(out, "Run as root: security authorizationdb write com.apple.configurationprofiles.deviceenrollment.install") {
		t.Errorf("the message does not say how to restore by hand:\n%s", out)
	}
}

// Item 7: a backup taken but never relaxed (an early exit after the backup) is
// deleted on the way out.
func TestVOAuthCleanupRemovesAnUnrelaxedBackup(t *testing.T) {
	dir := newAuthDir(t, authUserPlist)
	out := runAuthIn(t, dir, true, `right_backup; exit 4`)
	if got := harnessValue(out, "rc"); got != "4" {
		t.Errorf("rc=%q, want 4\n%s", got, out)
	}
	if _, err := os.Stat(rightBackupFile(dir)); !os.IsNotExist(err) {
		t.Errorf("unrelaxed backup left behind after an early exit (err=%v)", err)
	}
	if got := harnessAuthState(t, out); got != authUserPlist {
		t.Errorf("the right changed although it was never relaxed:\n%q", got)
	}
}

// Item 4: the Go side reports a failed restore even when the script also
// printed RESULT=ENROLLED. The enrollment itself is still recorded by autoEnroll.
func TestEnrollResultRestoreWarning(t *testing.T) {
	const fix = "restore it on the guest as root: security authorizationdb write com.apple.configurationprofiles.deviceenrollment.install < /var/db/tart-oven/right-orig.plist"
	cases := []struct {
		name    string
		stdout  string
		wantErr string
	}{
		{
			name:    "enrolled but the right stayed relaxed",
			stdout:  "log\nWARNING=RIGHT_NOT_RESTORED\nRESULT=ENROLLED\n",
			wantErr: "enrolled, but the authorization right com.apple.configurationprofiles.deviceenrollment.install could not be restored; " + fix,
		},
		{
			name:    "not enrolled and the right stayed relaxed",
			stdout:  "WARNING=RIGHT_NOT_RESTORED\nRESULT=NOT_ENROLLED\n",
			wantErr: "the enrollment did not complete, and the authorization right com.apple.configurationprofiles.deviceenrollment.install could not be restored; " + fix,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := enrollResultError(tc.stdout, "")
			if err == nil {
				t.Fatalf("enrollResultError() = nil, want %q", tc.wantErr)
			}
			if err.Error() != tc.wantErr {
				t.Errorf("enrollResultError() = %q, want %q", err.Error(), tc.wantErr)
			}
			if strings.Contains(err.Error(), "sudo ") {
				t.Errorf("the message says sudo: %q", err.Error())
			}
		})
	}
}

// A session that is still locked when the flow starts can unlock during the
// wait. Then the flow goes on as usual: no locked-screen notice and no return 8.
// ioreg is checked once at the start and again every 2 s, so a session locked for
// 3 checks is seen unlocked on the 4th read, after about 6 s.
func TestVOPhase2WaitsForTheSessionToUnlock(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:        []string{"ok"},
		vostate:      phase2Happy,
		running:      false,
		initial:      authUserPlist,
		lockedChecks: 3,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the session unlocked during the wait)\n%s", r.rc, r.out)
	}
	if n := strings.Count(r.out, "The VM's screen is locked; waiting up to 90 s for the session"); n != 1 {
		t.Errorf("the wait line appears %d times, want 1\n%s", n, r.out)
	}
	if !strings.Contains(r.out, "The VM's screen unlocked after about 6 s") {
		t.Errorf("the unlocked line is missing or has the wrong time\n%s", r.out)
	}
	if strings.Contains(r.out, "screen is locked, so enrollment cannot drive it") {
		t.Errorf("the locked-screen failure was logged although the session unlocked:\n%s", r.out)
	}
	if raw, err := os.ReadFile(filepath.Join(r.dir, "ioreg-calls")); err != nil || strings.TrimSpace(string(raw)) != "4" {
		t.Errorf("ioreg was read %q times (err %v), want 4 (the start check and 3 re-checks)\n%s", raw, err, r.out)
	}
	want := append([]string{"open -a VoiceOver"}, phase2Events(r.dir)...)
	want = append(want, "left", "action")
	sameEvents(t, r.events, want, r.out)
	if r.state != authUserPlist {
		t.Errorf("right after the trap is not the original:\n%q", r.state)
	}
}

// The login session can still be loading when the flow starts: lsappinfo names no
// front app until it is up. The flow waits for it (logging the wait once), then
// goes on as the happy path does.
func TestVOPhase2WaitsForTheLoginSession(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:        []string{"ok"},
		vostate:      phase2Happy,
		running:      true,
		initial:      authUserPlist,
		sessionEmpty: 3,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0\n%s", r.rc, r.out)
	}
	if n := strings.Count(r.out, "The login session is not up yet; waiting up to 120 s"); n != 1 {
		t.Errorf("the wait line appears %d times, want 1\n%s", n, r.out)
	}
	if n := strings.Count(r.out, "The login session is up after about"); n != 1 {
		t.Errorf("the up line appears %d times, want 1\n%s", n, r.out)
	}
	if !strings.Contains(r.out, "The login session is up after about 6 s") {
		t.Errorf("the up line is missing or has the wrong time\n%s", r.out)
	}
	if strings.Contains(r.out, "did not come up") {
		t.Errorf("the session gave up although it came up:\n%s", r.out)
	}
	if raw, err := os.ReadFile(filepath.Join(r.dir, "lsappinfo-calls")); err != nil || strings.TrimSpace(string(raw)) != "4" {
		t.Errorf("frontproc_vo was read %q times (err %v), want 4 (the start check and 3 re-checks)\n%s", raw, err, r.out)
	}
	want := append(phase2Events(r.dir), "left", "action")
	sameEvents(t, r.events, want, r.out)
	if r.state != authUserPlist {
		t.Errorf("right after the trap is not the original:\n%q", r.state)
	}
}

// A session that never shows a front app must not fail the flow. It logs that it
// is continuing after 120 s and finishes as the happy path does.
func TestVOPhase2ContinuesWhenTheSessionNeverComesUp(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:        []string{"ok"},
		vostate:      phase2Happy,
		running:      true,
		initial:      authUserPlist,
		sessionEmpty: 1000,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0 (the flow goes on without a session)\n%s", r.rc, r.out)
	}
	if n := strings.Count(r.out, "The login session is not up yet; waiting up to 120 s"); n != 1 {
		t.Errorf("the wait line appears %d times, want 1\n%s", n, r.out)
	}
	if n := strings.Count(r.out, "The login session did not come up in 120 s; continuing"); n != 1 {
		t.Errorf("the continuing line appears %d times, want 1\n%s", n, r.out)
	}
	if strings.Contains(r.out, "is up after") {
		t.Errorf("the up line was logged although no session came up:\n%s", r.out)
	}
	if raw, err := os.ReadFile(filepath.Join(r.dir, "lsappinfo-calls")); err != nil || strings.TrimSpace(string(raw)) != "61" {
		t.Errorf("frontproc_vo was read %q times (err %v), want 61 (the start check and 60 re-checks)\n%s", raw, err, r.out)
	}
	want := append(phase2Events(r.dir), "left", "action")
	sameEvents(t, r.events, want, r.out)
	if r.state != authUserPlist {
		t.Errorf("right after the trap is not the original:\n%q", r.state)
	}
}

// At login VoiceOver can start by itself a few seconds after the desktop appears.
// The flow waits for it first and starts it only if it still has not come up.
func TestVOPhase2WaitsForVoiceOverToStartAtLogin(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:         []string{"ok"},
		vostate:       phase2Happy,
		running:       false,
		initial:       authUserPlist,
		voStartsAfter: 2,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0\n%s", r.rc, r.out)
	}
	if n := strings.Count(r.out, "VoiceOver is not running; waiting up to 20 s for it to start at login"); n != 1 {
		t.Errorf("the autostart wait line appears %d times, want 1\n%s", n, r.out)
	}
	if !strings.Contains(r.out, "VoiceOver started by itself") {
		t.Errorf("the started-by-itself line is missing:\n%s", r.out)
	}
	if strings.Contains(r.out, "VoiceOver is not running; starting it") {
		t.Errorf("VoiceOver was started by the flow although it started by itself:\n%s", r.out)
	}
	if strings.Contains(r.out, "restarting VoiceOver") {
		t.Errorf("VoiceOver was restarted:\n%s", r.out)
	}
	for _, c := range voCalls(t, r.dir) {
		if strings.Contains(c, "open -a VoiceOver") {
			t.Errorf("the flow called open -a VoiceOver: %q\n%s", c, r.out)
		}
	}
	want := append(phase2Events(r.dir), "left", "action")
	sameEvents(t, r.events, want, r.out)
}

// The login helper (com.tartoven.voiceover-off) closes VoiceOver at login on
// purpose, so waiting for VoiceOver to start by itself only delays the start. With
// its plist installed the flow skips the wait and starts VoiceOver at once.
func TestVOPhase2SkipsTheAutostartWaitWhenTheLoginHelperIsInstalled(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:       []string{"ok"},
		vostate:     phase2Happy,
		running:     false,
		initial:     authUserPlist,
		loginHelper: true,
	})
	if r.rc != "0" {
		t.Fatalf("phase2=%q, want 0\n%s", r.rc, r.out)
	}
	if strings.Contains(r.out, "waiting up to 20 s") {
		t.Errorf("the flow waited for VoiceOver to start at login although the login helper is installed:\n%s", r.out)
	}
	if n := strings.Count(r.out, "VoiceOver is closed at login on this VM; starting it"); n != 1 {
		t.Errorf("the closed-at-login line appears %d times, want 1\n%s", n, r.out)
	}
	if n := strings.Count(r.out, "VoiceOver is not running; starting it"); n != 0 {
		t.Errorf("the generic start line appears %d times, want 0\n%s", n, r.out)
	}
	starts := 0
	for _, c := range voCalls(t, r.dir) {
		if strings.Contains(c, "open -a VoiceOver") {
			starts++
		}
	}
	if starts != 1 {
		t.Errorf("open -a VoiceOver was called %d times, want 1\n%s", starts, r.out)
	}
	want := append([]string{"open -a VoiceOver"}, append(phase2Events(r.dir), "left", "action")...)
	sameEvents(t, r.events, want, r.out)
}

// A locked session cannot be driven by VoiceOver, so phase2_voiceover checks
// ioreg first. Nothing else may happen: no VoiceOver start, no mute, no root
// call and no change to the authorization right. Only the notice is shown.
func TestVOPhase2LockedScreenReturnsEightBeforeAnyChange(t *testing.T) {
	r := runPhase2(t, phase2Opts{
		ready:   []string{"ok"},
		vostate: phase2Happy,
		running: false,
		initial: authUserPlist,
		locked:  true,
	})
	if r.rc != "8" {
		t.Fatalf("phase2=%q, want 8 (screen locked)\n%s", r.rc, r.out)
	}
	sameEvents(t, r.events, []string{
		"notice Enrollment failed | The VM's screen is locked. See /tmp/auto_enroll.log on the guest. | 15",
	}, r.out)
	if !strings.Contains(r.out, "The VM's screen is locked, so enrollment cannot drive it.") {
		t.Errorf("the locked-screen log line is missing:\n%s", r.out)
	}
	if strings.Contains(r.out, "VoiceOver is not ready") {
		t.Errorf("a locked screen must not be reported as VoiceOver not ready:\n%s", r.out)
	}
	if r.state != authUserPlist {
		t.Errorf("the right changed on a locked screen:\n%q", r.state)
	}
}

// The VO branch turns return code 8 into RESULT=SCREEN_LOCKED and exits 4.
// phase2_voiceover is stubbed to return 8, and the process must end with 4
// before the line after the branch runs.
func TestVOPhase2BranchMapsScreenLockedToResultAndExitFour(t *testing.T) {
	const start = `if [ "$VO_MODE" = "1" ]; then` + "\n"
	const end = "\nelse\n"
	i := strings.Index(autoEnrollScript, start)
	if i < 0 {
		t.Fatal("autoEnrollScript has no VO_MODE branch")
	}
	j := strings.Index(autoEnrollScript[i:], end)
	if j < 0 {
		t.Fatal("no else after the VO_MODE branch")
	}
	branch := autoEnrollScript[i:i+j+1] + "fi\n"
	harness := "set -u\n" +
		"VO_MODE=1\n" +
		"log() { :; }\n" +
		"notice() { echo \"NOTICE $1 | $2 | ${3:-}\"; }\n" +
		"right_restore() { :; }\n" +
		"phase2_voiceover() { return 8; }\n" +
		branch +
		"echo UNREACHED\n"
	cmd := exec.Command("/bin/bash", "-c", harness)
	out, _ := cmd.CombinedOutput()
	if code := cmd.ProcessState.ExitCode(); code != 4 {
		t.Fatalf("exit status %d, want 4\n%s", code, out)
	}
	if !strings.Contains(string(out), "RESULT=SCREEN_LOCKED\n") {
		t.Errorf("want RESULT=SCREEN_LOCKED, got:\n%s", out)
	}
	if strings.Contains(string(out), "UNREACHED") {
		t.Errorf("the branch did not exit:\n%s", out)
	}
	if strings.Contains(string(out), "RESULT=NOT_ENROLLED") {
		t.Errorf("a locked screen must not report NOT_ENROLLED:\n%s", out)
	}
}

// wholeRun is what one run of autoEnrollScript left behind.
type wholeRun struct {
	out      string   // stdout and stderr of the run
	exitCode int      // the script's exit status
	calls    []string // the arguments of each osascript call, joined by spaces
	log      string   // the guest log the run wrote
}

// runWholeEnrollScript runs autoEnrollScript from its first line to its exit in
// bash, with every outside command stubbed. The script's /tmp paths and its root
// directory are rewritten into a temp dir, and HOME, TMPDIR and PATH point into
// it, so the run never touches the real /tmp or a real VM. sw_vers answers
// version, lsappinfo answers frontApp as the front app, and sleep returns at
// once. The guest password comes on stdin, as the app sends it.
func runWholeEnrollScript(t *testing.T, version, frontApp string) wholeRun {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	home := filepath.Join(dir, "home")
	for _, d := range []string{bin, home, filepath.Join(dir, "tmp"), filepath.Join(dir, "var")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	calls := filepath.Join(dir, "calls")
	stub := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/bash\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Each osascript call is one record ending in RS (0x1e), so a -e text with
	// newlines stays one entry.
	stub("osascript", `printf '%s\036' "$*" >> "$STUB_CALLS"
case "$*" in
  *"volume settings"*) echo false ;;
  *frontmost*) echo "$FRONT_APP" ;;
  *sheetstate*) echo "rights=1" ;;
esac
exit 0`)
	stub("lsappinfo", `case "$1" in
  front) echo 'ASN:0x0-0x1:' ;;
  info) echo "\"LSDisplayName\"=\"$FRONT_APP\"" ;;
esac
exit 0`)
	stub("sw_vers", `echo "$STUB_VERSION"`)
	stub("profiles", `echo "MDM enrollment: No"`)
	stub("pgrep", `exit 1`)
	stub("sudo", `[ "$1" = "-n" ] && [ "$2" = "true" ] && exit 0; exit 1`)
	for _, name := range []string{"ioreg", "open", "killall", "defaults", "security", "sleep"} {
		stub(name, `exit 0`)
	}

	text := strings.ReplaceAll(autoEnrollScript, "/tmp/", dir+"/tmp/")
	text = strings.ReplaceAll(text, "/var/db/tart-oven", dir+"/var/db/tart-oven")
	script := filepath.Join(dir, "enroll.sh")
	if err := os.WriteFile(script, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/bash", script)
	cmd.Env = []string{
		"HOME=" + home,
		"TMPDIR=" + dir,
		"PATH=" + bin + ":/usr/bin:/bin",
		"STUB_CALLS=" + calls,
		"STUB_VERSION=" + version,
		"FRONT_APP=" + frontApp,
		"SHEET_WAIT_SECS=2",
	}
	cmd.Stdin = strings.NewReader("guest-pass\n")
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("the run did not finish in 90 s:\n%s", out)
	}
	if _, ok := err.(*exec.ExitError); err != nil && !ok {
		t.Fatal(err)
	}
	logText, _ := os.ReadFile(filepath.Join(dir, "tmp", "auto_enroll.log"))
	raw, _ := os.ReadFile(calls)
	run := wholeRun{out: string(out), exitCode: cmd.ProcessState.ExitCode(), log: string(logText)}
	for _, rec := range strings.Split(string(raw), "\x1e") {
		if rec != "" {
			run.calls = append(run.calls, rec)
		}
	}
	return run
}

// appTargetRE matches the application an AppleScript or JavaScript-for-Automation
// text sends its events to.
var appTargetRE = regexp.MustCompile(`(?:tell application|Application\()\s*"([^"]*)"`)

// foreignAppleEvents lists the osascript calls of a run, and the script files
// they run, that name System Events or any application other than VoiceOver.
func foreignAppleEvents(run wholeRun) []string {
	var found []string
	check := func(source, text string) {
		if strings.Contains(text, "System Events") {
			found = append(found, source+": names System Events")
		}
		for _, m := range appTargetRE.FindAllStringSubmatch(text, -1) {
			if m[1] != "VoiceOver" {
				found = append(found, fmt.Sprintf("%s: targets %q", source, m[1]))
			}
		}
	}
	for _, call := range run.calls {
		check("osascript "+call, call)
		for _, f := range strings.Fields(call) {
			if strings.HasSuffix(f, ".scpt") || strings.HasSuffix(f, ".js") {
				if b, err := os.ReadFile(f); err == nil {
					check(f, string(b))
				}
			}
		}
	}
	return found
}

// scriptFunc returns the shell function of autoEnrollScript that starts with
// head, from its first line to its closing brace.
func scriptFunc(t *testing.T, head string) string {
	t.Helper()
	i := strings.Index(autoEnrollScript, "\n"+head+"\n")
	if i < 0 {
		i = strings.Index(autoEnrollScript, "\n"+head)
	}
	if i < 0 {
		t.Fatalf("autoEnrollScript has no function %q", head)
	}
	start := i + 1
	end := strings.Index(autoEnrollScript[start:], "\n}\n")
	if end < 0 {
		t.Fatalf("function %q has no closing brace", head)
	}
	return autoEnrollScript[start : start+end+3]
}

// From 27.3 on, the enrollment run must send no Apple event to System Events,
// and none to any app but VoiceOver. A System Events request makes macOS ask
// "tart-guest-agent wants access to control System Events", and the base VM
// prep does not allow that, so the run stalls until someone clicks Allow.
func TestVOModeRunSendsNoAppleEventOutsideVoiceOver(t *testing.T) {
	for _, version := range []string{"27.3.0", "28.1"} {
		t.Run(version, func(t *testing.T) {
			run := runWholeEnrollScript(t, version, "Finder")
			if !strings.Contains(run.log, "Phase 2 (VoiceOver)") {
				t.Fatalf("the run did not take the VoiceOver path (exit %d)\nlog:\n%s\noutput:\n%s", run.exitCode, run.log, run.out)
			}
			if found := foreignAppleEvents(run); len(found) > 0 {
				t.Errorf("VoiceOver mode sent Apple events outside VoiceOver:\n%s\nlog:\n%s", strings.Join(found, "\n"), run.log)
			}
		})
	}
}

// Before 27.3 the front-app check still asks System Events, and the run keeps
// the System Settings steps.
func TestPre273RunStillAsksSystemEventsForTheFrontApp(t *testing.T) {
	run := runWholeEnrollScript(t, "26.6.2", "Finder")
	if strings.Contains(run.log, "Phase 2 (VoiceOver)") {
		t.Fatalf("26.6.2 took the VoiceOver path\nlog:\n%s", run.log)
	}
	if !strings.Contains(run.log, "Phase 2: navigating to Device Management") {
		t.Fatalf("26.6.2 did not reach the System Settings steps\nlog:\n%s\noutput:\n%s", run.log, run.out)
	}
	asked := false
	for _, c := range run.calls {
		if strings.Contains(c, `tell application "System Events" to name of first process whose frontmost is true`) {
			asked = true
		}
	}
	if !asked {
		t.Errorf("26.6.2 did not ask System Events for the front app; calls:\n%s", strings.Join(run.calls, "\n"))
	}
}

// In VO mode the front app comes from lsappinfo. Setup Assistant in front means
// the VoiceOver path cannot finish OOBE, so the run stops before touching anything.
func TestVOModeStopsWhenSetupAssistantIsFront(t *testing.T) {
	run := runWholeEnrollScript(t, "28.1", "Setup Assistant")
	if run.exitCode != 2 {
		t.Errorf("exit status = %d, want 2\noutput:\n%s", run.exitCode, run.out)
	}
	if !strings.Contains(run.out, "RESULT=OOBE_TIMEOUT\n") {
		t.Errorf("want RESULT=OOBE_TIMEOUT, got:\n%s", run.out)
	}
	if !strings.Contains(run.log, "Setup Assistant is showing; finish it before enrolling.") {
		t.Errorf("the log lacks the Setup Assistant message:\n%s", run.log)
	}
	if strings.Contains(run.log, "Phase 2") {
		t.Errorf("Phase 2 ran after Setup Assistant was found in front:\n%s", run.log)
	}
	if found := foreignAppleEvents(run); len(found) > 0 {
		t.Errorf("Apple events outside VoiceOver:\n%s", strings.Join(found, "\n"))
	}
}

// frontproc_vo reads the front app name from lsappinfo and nothing else.
func TestVOFrontAppParsesLsappinfoOutput(t *testing.T) {
	fn := scriptFunc(t, "frontproc_vo() {")
	cases := []struct{ name, info, want string }{
		{"quoted name", `"LSDisplayName"="Finder"`, "Finder"},
		{"name with spaces", `"LSDisplayName"="Setup Assistant"`, "Setup Assistant"},
		{"trailing newline", "\"LSDisplayName\"=\"Safari\"\n", "Safari"},
		{"no output", "", ""},
		{"no quotes", "error -600", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			stub := "#!/bin/bash\ncase \"$1\" in\n  front) echo 'ASN:0x0-0x1:' ;;\n  info) printf '%s' \"$STUB_INFO\" ;;\nesac\n"
			if err := os.WriteFile(filepath.Join(dir, "lsappinfo"), []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("/bin/bash", "-c", "set -u\n"+fn+"frontproc_vo\n")
			cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "STUB_INFO=" + tc.info}
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("bash: %v", err)
			}
			if string(out) != tc.want {
				t.Errorf("frontproc_vo = %q, want %q", out, tc.want)
			}
		})
	}
}

// VO_MODE is decided before Phase 1, where the front-app check reads it, and is
// computed once.
func TestVOModeIsDecidedBeforePhase1(t *testing.T) {
	if n := strings.Count(autoEnrollScript, "VO_MODE=0\n"); n != 1 {
		t.Errorf("VO_MODE=0 is assigned %d times, want 1", n)
	}
	i := strings.Index(autoEnrollScript, "VO_MODE=0\n")
	p := strings.Index(autoEnrollScript, "# ---------- Phase 1:")
	if i < 0 || p < 0 || i > p {
		t.Errorf("VO_MODE is not computed before Phase 1 (VO_MODE at %d, Phase 1 at %d)", i, p)
	}
}

// The VoiceOver path must not ask System Settings to activate itself by Apple
// event: open -a does the same without one.
func TestVOPhase2BlockDoesNotActivateSystemSettingsByAppleEvent(t *testing.T) {
	block := scriptSection(t, "# ---- VO-PHASE2-BEGIN ----", "# ---- VO-PHASE2-END ----")
	if strings.Contains(block, `tell application "System Settings"`) {
		t.Errorf("the VO-PHASE2 block sends an Apple event to System Settings")
	}
	if !strings.Contains(block, `open -a "System Settings"`) {
		t.Errorf("the VO-PHASE2 block does not open System Settings with open -a")
	}
}
