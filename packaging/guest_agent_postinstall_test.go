package packaging

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// plistArgs returns the ProgramArguments of a launchd plist, in order.
func plistArgs(t *testing.T, plist string) []string {
	t.Helper()
	var args []string
	for i := 0; ; i++ {
		out, err := exec.Command("plutil", "-extract", "ProgramArguments."+string(rune('0'+i)), "raw", "-o", "-", plist).Output()
		if err != nil {
			return args
		}
		args = append(args, strings.TrimSpace(string(out)))
	}
}

func TestGuestAgentPostinstallWritesBootTimeExecLayout(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses plutil")
	}
	stubs := t.TempDir()
	calls := filepath.Join(stubs, "calls")
	for _, tool := range []string{"launchctl", "pkill", "stat"} {
		writeScript(t, filepath.Join(stubs, tool), `echo "`+tool+` $*" >> "`+calls+`"`)
	}
	root := t.TempDir()

	// Installer's arguments: package, install location, target volume.
	cmd := exec.Command("./guest-agent-postinstall.sh", "pkg", "/", root)
	cmd.Env = []string{"PATH=" + stubs + ":/usr/bin:/bin", "HOME=" + t.TempDir()}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("postinstall failed: %v\n%s", err, out)
	}

	daemon := filepath.Join(root, "Library/LaunchDaemons/org.cirruslabs.tart-guest-daemon.plist")
	agent := filepath.Join(root, "Library/LaunchAgents/org.cirruslabs.tart-guest-agent.plist")
	for _, p := range []string{daemon, agent} {
		if err := exec.Command("plutil", "-lint", p).Run(); err != nil {
			t.Fatalf("%s is not a valid plist: %v", p, err)
		}
	}
	// Exec and IP resolution come from the root daemon, so they work from boot.
	if got := strings.Join(plistArgs(t, daemon), " "); got != "/usr/local/bin/tart-guest-agent --run-daemon --run-rpc" {
		t.Errorf("daemon runs %q", got)
	}
	// The user agent must not serve exec as well: both would claim the same port.
	got := strings.Join(plistArgs(t, agent), " ")
	if got != "/usr/local/bin/tart-guest-agent --run-vdagent" || strings.Contains(got, "--run-rpc") || strings.Contains(got, "--run-agent") {
		t.Errorf("user agent runs %q", got)
	}
	// Installing onto another volume must leave the running system's launchd alone.
	if b, _ := os.ReadFile(calls); len(b) != 0 {
		t.Errorf("launchd was touched while installing onto another volume:\n%s", b)
	}
}

func TestGuestAgentPostinstallStopsTheOldAgentBeforeStartingTheDaemon(t *testing.T) {
	b, err := os.ReadFile("guest-agent-postinstall.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(b)
	order := []string{
		`launchctl bootout gui/"$CONSOLE_UID"/"$AGENT_LABEL"`, // old per-user agent
		`pkill -f 'tart-guest-agent --run-agent'`,             // any other session's copy
		`launchctl bootstrap system "$DAEMON_PLIST"`,          // daemon takes over exec
		`launchctl bootstrap gui/"$CONSOLE_UID" "$AGENT_PLIST"`,
	}
	last := -1
	for _, step := range order {
		i := strings.Index(script, step)
		if i < 0 {
			t.Fatalf("postinstall is missing %q", step)
		}
		if i < last {
			t.Errorf("%q must come later in the script", step)
		}
		last = i
	}
}

func TestAgentPackageBuildUsesThePostinstallFile(t *testing.T) {
	b, err := os.ReadFile("build-agent-pkg.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `guest-agent-postinstall.sh" "$SCRIPTS_DIR/postinstall"`) {
		t.Error("build-agent-pkg.sh does not install guest-agent-postinstall.sh as the package's postinstall")
	}
	if strings.Contains(string(b), "--run-agent") {
		t.Error("build-agent-pkg.sh still carries its own copy of the old plists")
	}
}

// build-pkg.sh reuses packaging/build/tart-guest-agent-*.pkg; one built before the
// layout changed must be rebuilt rather than bundled.
func TestPkgBuildRebuildsAStaleAgentPackage(t *testing.T) {
	b, err := os.ReadFile("build-pkg.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `guest-agent-postinstall.sh" -nt "$AGENT_PKG"`) {
		t.Error("build-pkg.sh does not rebuild an agent package that is older than guest-agent-postinstall.sh")
	}
}

// The agent package is always unsigned and never notarized. The binary keeps the
// upstream Cirrus Labs signature, and Vincent's Developer ID stays off the VM.
func TestAgentPackageBuildIsAlwaysUnsigned(t *testing.T) {
	b, err := os.ReadFile("build-agent-pkg.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(b)
	for _, banned := range []string{"codesign", "--sign", "notarytool", "stapler", "Developer ID", "lib-signing.sh"} {
		if strings.Contains(script, banned) {
			t.Errorf("build-agent-pkg.sh still contains %q; the agent package must be built unsigned", banned)
		}
	}
}

// build-pkg.sh calls the agent build with no signing or notarization settings.
func TestPkgBuildCallsTheAgentBuildWithoutSigning(t *testing.T) {
	b, err := os.ReadFile("build-pkg.sh")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.Contains(line, `"$REPO/packaging/build-agent-pkg.sh"`) {
			continue
		}
		calls++
		for _, setting := range []string{"APP_SIGN_IDENTITY", "PKG_SIGN_IDENTITY", "SIGN_PKG", "NOTARIZE"} {
			if strings.Contains(line, setting) {
				t.Errorf("the agent build call passes %s: %s", setting, strings.TrimSpace(line))
			}
		}
	}
	if calls == 0 {
		t.Error("build-pkg.sh never calls build-agent-pkg.sh")
	}
}

// A signed agent package left in packaging/build is rebuilt unsigned, whether or
// not this build signs the main PKG.
func TestPkgBuildRebuildsASignedAgentPackage(t *testing.T) {
	b, err := os.ReadFile("build-pkg.sh")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, line := range strings.Split(string(b), "\n") {
		if !strings.Contains(line, "pkgutil --check-signature") {
			continue
		}
		found = true
		if !strings.Contains(line, "Developer ID Installer") {
			t.Errorf("the signed-package check does not look for Developer ID Installer: %s", strings.TrimSpace(line))
		}
		if strings.Contains(line, "DO_SIGN") {
			t.Errorf("the signed-package check is still tied to DO_SIGN: %s", strings.TrimSpace(line))
		}
	}
	if !found {
		t.Error("build-pkg.sh does not check whether the agent package is signed")
	}
}

// The notary rejects an unsigned installer package nested in the payload, so the
// Tart Oven PKG ships a kit and its postinstall builds the agent PKG.
func TestPkgShipsAgentKitNotANestedPackage(t *testing.T) {
	b, err := os.ReadFile("build-pkg.sh")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `install -m 644 "$AGENT_PKG"`) {
		t.Error("build-pkg.sh still ships the unsigned agent PKG inside the payload")
	}
	if !strings.Contains(string(b), "guest-agent/kit/tart-guest-agent") {
		t.Error("build-pkg.sh does not require the agent kit binary")
	}
	p, err := os.ReadFile("scripts/postinstall")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(p), "pkgbuild --root") || !strings.Contains(string(p), "$GA/kit/tart-guest-agent") {
		t.Error("the Tart Oven postinstall does not build the agent PKG from the kit")
	}
}
