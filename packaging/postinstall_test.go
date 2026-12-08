package packaging

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// logLoop returns the "Pre-create world-writable logs" for loop from the
// postinstall, so a test can run it against a temp dir instead of /Users/Shared.
func logLoop(t *testing.T, script string) string {
	t.Helper()
	start := strings.Index(script, "for f in /Users/Shared/tart-oven.out.log")
	if start < 0 {
		t.Fatal("postinstall has no log loop over /Users/Shared/tart-oven.*.log")
	}
	end := strings.Index(script[start:], "\ndone\n")
	if end < 0 {
		t.Fatal("postinstall log loop has no closing done")
	}
	return script[start : start+end+len("\ndone\n")]
}

// A symlink planted at a log path must not let root chmod its target. The
// loop runs against a temp dir, never the real /Users/Shared.
func TestPostinstallLogLoopDoesNotFollowSymlink(t *testing.T) {
	b, err := os.ReadFile("scripts/postinstall")
	if err != nil {
		t.Fatal(err)
	}
	loop := logLoop(t, string(b))

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(dir, "victim")
	if err := os.WriteFile(victim, []byte("not a log"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(victim, 0o600); err != nil {
		t.Fatal(err)
	}
	outLog := filepath.Join(dir, "tart-oven.out.log")
	if err := os.Symlink(victim, outLog); err != nil {
		t.Fatal(err)
	}

	script := strings.ReplaceAll(loop, "/Users/Shared/", dir+"/")
	if out, err := exec.Command("bash", "-c", script).CombinedOutput(); err != nil {
		t.Fatalf("log loop: %v\n%s", err, out)
	}

	info, err := os.Stat(victim)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("symlink target mode = %o, want 600: the loop chmodded through the symlink", got)
	}
	link, err := os.Lstat(outLog)
	if err != nil {
		t.Fatal(err)
	}
	if link.Mode()&os.ModeSymlink != 0 {
		t.Errorf("%s is still a symlink", outLog)
	}
	if link.Mode().Perm() != 0o666 {
		t.Errorf("log mode = %o, want 666", link.Mode().Perm())
	}
}

// The -L check must come before the touch, or touch and chmod already follow
// the symlink.
func TestPostinstallRemovesSymlinkBeforeTouch(t *testing.T) {
	b, err := os.ReadFile("scripts/postinstall")
	if err != nil {
		t.Fatal(err)
	}
	script := string(b)
	guard := strings.Index(script, `[ -L "$f" ] && rm -f "$f"`)
	touch := strings.Index(script, `touch "$f"`)
	if guard < 0 {
		t.Fatal(`postinstall has no symlink guard: [ -L "$f" ] && rm -f "$f"`)
	}
	if touch < 0 || guard > touch {
		t.Errorf("the symlink guard must come before touch \"$f\"")
	}
}

// Setup Assistant's _mbsetupuser owns /dev/console at first boot. It is not a
// person, so the postinstall must not load the agent for it.
func TestPostinstallExcludesSetupUser(t *testing.T) {
	b, err := os.ReadFile("scripts/postinstall")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `[ "$consoleUser" = "_mbsetupuser" ]`) {
		t.Error("postinstall does not exclude _mbsetupuser from console users")
	}
}

// The Tart Oven PKG postinstall must parse as bash.
func TestPostinstallSyntax(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the postinstall targets macOS")
	}
	if out, err := exec.Command("bash", "-n", "scripts/postinstall").CombinedOutput(); err != nil {
		t.Fatalf("bash -n scripts/postinstall: %v\n%s", err, out)
	}
}

// The postinstall waits for the server instead of sleeping for a fixed time and
// guessing the dashboard URL. The CLI reads the saved address instead.
func TestPostinstallNoFixedSleepOrURLGuess(t *testing.T) {
	b, err := os.ReadFile("scripts/postinstall")
	if err != nil {
		t.Fatal(err)
	}
	script := string(b)
	for _, banned := range []string{"sleep 5", "dashboard_url", "DEFAULT_URL"} {
		if strings.Contains(script, banned) {
			t.Errorf("postinstall still contains %q", banned)
		}
	}
}
