package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestSettleNoticeText(t *testing.T) {
	for _, tc := range []struct {
		secs int
		want string
	}{
		{45, "Enrollment process starting in 45 seconds, please wait..."},
		{2, "Enrollment process starting in 2 seconds, please wait..."},
		{1, "Enrollment process starting in 1 second, please wait..."},
		{0, "Enrollment process starting now..."},
		{-3, "Enrollment process starting now..."},
	} {
		if got := settleNoticeText(tc.secs); got != tc.want {
			t.Errorf("settleNoticeText(%d) = %q, want %q", tc.secs, got, tc.want)
		}
	}
}

// The command is run by /bin/sh inside the guest. It must parse, write the
// JavaScript to settleNoticePath through a heredoc, and start osascript with
// the seconds as its argument.
func TestSettleNoticeCommandSyntax(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	path := filepath.Join(t.TempDir(), "settle.sh")
	if err := os.WriteFile(path, []byte(settleNoticeCommand(45)), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("sh", "-n", path).CombinedOutput(); err != nil {
		t.Fatalf("sh -n: %v\n%s", err, out)
	}
}

func TestSettleNoticeCommandContents(t *testing.T) {
	cmd := settleNoticeCommand(45)
	for _, want := range []string{
		settleNoticePath,
		"mkdir -p /tmp/ae",
		"/usr/bin/osascript -l JavaScript " + settleNoticePath + " 45",
		settleNoticeJS,
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("settleNoticeCommand(45) lacks %q", want)
		}
	}
	if !strings.Contains(cmd, "exec /usr/bin/osascript") {
		t.Errorf("settleNoticeCommand(45) should exec osascript so the notice is the process that gets killed")
	}
	if !strings.Contains(settleNoticeCommand(7), " 7\n") {
		t.Errorf("settleNoticeCommand(7) does not pass 7 seconds to osascript")
	}
}

// The heredoc terminator must not appear as a line of the JavaScript, or the
// JavaScript would be cut short and the rest run as shell.
func TestSettleNoticeHeredocTerminatorNotInJS(t *testing.T) {
	for _, line := range strings.Split(settleNoticeJS, "\n") {
		if line == settleNoticeTerminator {
			t.Fatalf("settleNoticeJS contains the heredoc terminator %q as a line", settleNoticeTerminator)
		}
	}
	if !strings.Contains(settleNoticeCommand(1), "<< '"+settleNoticeTerminator+"'") {
		t.Errorf("settleNoticeCommand does not use a quoted heredoc with terminator %q", settleNoticeTerminator)
	}
}

// Like notice.js in TestAutoEnrollScriptAppleScriptsCompile (autoenroll_script_test.go),
// this compiles the JavaScript with osacompile.
func TestSettleNoticeJSCompiles(t *testing.T) {
	if _, err := exec.LookPath("osacompile"); err != nil {
		t.Skip("osacompile not available")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "settle-notice.js")
	if err := os.WriteFile(in, []byte(settleNoticeJS), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("osacompile", "-l", "JavaScript", "-o", filepath.Join(dir, "settle-notice.scpt"), in).CombinedOutput(); err != nil {
		t.Errorf("settleNoticeJS does not compile: %v\n%s", err, out)
	}
}

// The popup is a window only. It must not send AppleEvents, which could raise
// an Automation permission prompt on the guest.
func TestSettleNoticeJSSendsNoAppleEvents(t *testing.T) {
	for _, banned := range []string{"tell application", "Application("} {
		if strings.Contains(settleNoticeJS, banned) {
			t.Errorf("settleNoticeJS contains %q; it must not send AppleEvents", banned)
		}
	}
}

// The JavaScript computes its own wording, so it must carry the same strings
// as settleNoticeText.
func TestSettleNoticeJSWordingMatchesGo(t *testing.T) {
	for _, want := range []string{
		"Enrollment starting soon",
		"Enrollment process starting in ",
		" second",
		", please wait...",
		"Enrollment process starting now...",
		"end + 30000",
	} {
		if !strings.Contains(settleNoticeJS, want) {
			t.Errorf("settleNoticeJS lacks %q", want)
		}
	}
}

// The window's hard stop is 30 s after the countdown ends. A 180 s cap let a
// popup that started after the enrollment script's pkill stay up over System
// Settings for the whole cap.
func TestSettleNoticeJSCapIs30SecondsAfterCountdown(t *testing.T) {
	if strings.Contains(settleNoticeJS, "180000") {
		t.Errorf("settleNoticeJS still carries the 180 s cap (180000 ms); the hard stop must be end + 30000")
	}
}

// The enrollment script must dismiss the popup before its own notices. The
// popup it starts must not outlive the script's first notice.
func TestAutoEnrollScriptDismissesSettleNoticeFirst(t *testing.T) {
	kill := "/usr/bin/pkill -f '" + settleNoticePattern + "' >/dev/null 2>&1 || true"
	i := strings.Index(autoEnrollScript, kill)
	if i < 0 {
		t.Fatalf("autoEnrollScript lacks the line %q", kill)
	}
	if !strings.Contains(kill, settleNoticePath) {
		t.Fatalf("the pkill line does not name settleNoticePath %q", settleNoticePath)
	}
	readAt := strings.Index(autoEnrollScript, "\nIFS= read -r VMPASS\n")
	first := strings.Index(autoEnrollScript, `notice "Enrollment in progress"`)
	if readAt < 0 || first < 0 {
		t.Fatalf("autoEnrollScript lacks the VMPASS read or the first notice (read %d, notice %d)", readAt, first)
	}
	if !(readAt < i && i < first) {
		t.Errorf("pkill line at %d must follow the VMPASS read (%d) and precede the first notice (%d)", i, readAt, first)
	}
}

// The pkill pattern is anchored to the popup's own command line. Matching the
// bare path would also match the shell that carries autoEnrollScript (its argv
// holds the whole script), and pkill would kill the enrollment run.
func TestSettleNoticePatternMatchesOnlyThePopup(t *testing.T) {
	re := regexp.MustCompile(settleNoticePattern)
	popup := "/usr/bin/osascript -l JavaScript " + settleNoticePath + " 45"
	if !re.MatchString(popup) {
		t.Errorf("pattern %q does not match the popup's command line %q", settleNoticePattern, popup)
	}
	shell := "/bin/sh -c " + autoEnrollScript
	if re.MatchString(shell) {
		t.Errorf("pattern %q matches the shell that runs autoEnrollScript", settleNoticePattern)
	}
	dismiss := "/bin/sh -c " + settleNoticeDismissCommand
	if re.MatchString(dismiss) {
		t.Errorf("pattern %q matches the shell that runs the dismiss command", settleNoticePattern)
	}
}
