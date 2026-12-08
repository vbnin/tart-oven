package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testUser = "tester"
	testUID  = 501
)

// fakeMac is an installed Tart Oven in a temp folder. Every installer path is
// under root (the uninstall's prefix), and the user's home folder is root/home/tester.
// The outside actions are recorded in log instead of being run.
type fakeMac struct {
	t       *testing.T
	root    string // resolved temp folder, the prefix of every installer path
	home    string
	storage string // VM storage folder, saved in state.json
	shared  string // shared folder, saved in state.json
	log     []string
	vms     []string
	vmErr   error
	stopErr error
	out     bytes.Buffer
	u       *selfUninstall
}

func newFakeMac(t *testing.T) *fakeMac {
	t.Helper()
	f := &fakeMac{t: t, root: tempDir(t)}
	f.home = filepath.Join(f.root, "home", testUser)
	// The storage folder sits under the home folder, a place --all accepts
	// (storagePathProblem). A folder directly under the temp root is refused.
	f.storage = filepath.Join(f.home, "Tart")
	f.shared = filepath.Join(f.storage, "Resources")
	f.u = &selfUninstall{
		prefix:   f.root,
		euid:     0,
		sudoUser: testUser,
		out:      &f.out,
		lookupUser: func(name string) (int, string, error) {
			if name != testUser {
				return 0, "", errors.New("no such user")
			}
			return testUID, f.home, nil
		},
		run: func(name string, args ...string) error {
			f.log = append(f.log, strings.Join(append([]string{name}, args...), " "))
			return nil
		},
		runningVMs: func() ([]string, error) { return f.vms, f.vmErr },
		stopServer: func() error {
			f.log = append(f.log, "stop server")
			return f.stopErr
		},
	}
	f.install()
	return f
}

// install lays down what a Tart Oven install and its first run leave behind.
func (f *fakeMac) install() {
	f.t.Helper()
	f.mkfile(f.at(agentPlist), "plist")
	f.mkfile(f.at(appBinary), "binary")
	f.mkfile(f.at(appBundle)+"/Contents/Info.plist", "info")
	f.mkfile(f.at(outLogPath), "out log")
	f.mkfile(f.at(errLogPath), "err log")
	f.mkfile(filepath.Join(f.home, ".tart-oven", "tokens"), "token")
	f.writeState(f.storage, f.shared)
	f.mkfile(filepath.Join(f.shared, guestAgentName), "guest agent")
	f.mkfile(filepath.Join(f.storage, "web", "disk.img"), "vm disk")
	f.mkfile(filepath.Join(f.home, ".tart", "cache", "image"), "image cache")
	if err := os.MkdirAll(filepath.Dir(f.at(appLink)), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Symlink(f.at(appBinary), f.at(appLink)); err != nil {
		f.t.Fatal(err)
	}
}

// at puts an installer path under the fake root, as the uninstall does.
func (f *fakeMac) at(p string) string {
	return f.root + p
}

func (f *fakeMac) mkfile(p, body string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// writeState writes the data folder's state.json with the given folders.
func (f *fakeMac) writeState(storage, shared string) {
	f.t.Helper()
	state := map[string]any{"config": map[string]string{"vmStoragePath": storage, "sharedDir": shared}}
	raw, err := json.Marshal(state)
	if err != nil {
		f.t.Fatal(err)
	}
	f.mkfile(filepath.Join(f.home, ".tart-oven", "state.json"), string(raw))
}

// moveAndLink moves the folder at from to into, and leaves a symlink at from
// that points at it.
func moveAndLink(t *testing.T, from, into string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(into), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, into); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(into, from); err != nil {
		t.Fatal(err)
	}
}

func assertGone(t *testing.T, p string) {
	t.Helper()
	if pathExists(p) {
		t.Errorf("%s was not removed", p)
	}
}

func assertKept(t *testing.T, p string) {
	t.Helper()
	if !pathExists(p) {
		t.Errorf("%s was removed, but it must be kept", p)
	}
}

// assertInstallRemoved checks that every file of the install and the settings folder are gone.
func (f *fakeMac) assertInstallRemoved() {
	f.t.Helper()
	for _, p := range []string{
		f.at(agentPlist), f.at(appLink), f.at(appFolder), f.at(appBundle),
		f.at(outLogPath), f.at(errLogPath), filepath.Join(f.shared, guestAgentName),
		filepath.Join(f.home, ".tart-oven"),
	} {
		assertGone(f.t, p)
	}
}

// assertNothingRemoved checks that a refused or declined uninstall left the install alone.
func (f *fakeMac) assertNothingRemoved() {
	f.t.Helper()
	for _, p := range []string{f.at(agentPlist), f.at(appBinary), f.at(appLink), f.at(outLogPath), filepath.Join(f.home, ".tart-oven", "state.json"), filepath.Join(f.storage, "web", "disk.img")} {
		assertKept(f.t, p)
	}
	if len(f.log) != 0 {
		f.t.Errorf("outside actions ran although nothing should change: %v", f.log)
	}
}

func TestUninstallArgs(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		all, yes bool
		wantErr  bool
	}{
		{"no flags", nil, false, false, false},
		{"yes", []string{"--yes"}, false, true, false},
		{"all", []string{"--all"}, true, false, false},
		{"all and yes", []string{"--all", "--yes"}, true, true, false},
		{"order does not matter", []string{"--yes", "--all"}, true, true, false},
		{"repeated flag", []string{"--all", "--all"}, true, false, false},
		{"unknown flag", []string{"--bogus"}, false, false, true},
		{"short flag", []string{"-y"}, false, false, true},
		{"flag with a value", []string{"--all=true"}, false, false, true},
		{"positional word", []string{"web"}, false, false, true},
		{"known flag and an unknown one", []string{"--all", "--force"}, false, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			all, yes, err := uninstallArgs(c.args)
			if c.wantErr {
				if err == nil || err.Error() != uninstallUsage {
					t.Fatalf("err = %v, want the usage text", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if all != c.all || yes != c.yes {
				t.Errorf("all, yes = %v, %v; want %v, %v", all, yes, c.all, c.yes)
			}
		})
	}
}

func TestUninstallNeedsRoot(t *testing.T) {
	f := newFakeMac(t)
	f.u.euid = testUID
	f.u.yes = true
	err := f.u.uninstall()
	if err == nil || !strings.Contains(err.Error(), "sudo tart-oven uninstall") {
		t.Fatalf("err = %v, want a hint to run with sudo", err)
	}
	f.assertNothingRemoved()
}

func TestUninstallDefaultKeepsVMsAndImageCache(t *testing.T) {
	f := newFakeMac(t)
	f.u.yes = true
	if err := f.u.uninstall(); err != nil {
		t.Fatal(err)
	}
	f.assertInstallRemoved()
	assertKept(t, filepath.Join(f.storage, "web", "disk.img"))
	assertKept(t, filepath.Join(f.home, ".tart", "cache", "image"))

	want := []string{
		"launchctl bootout gui/501/com.tartoven.agent",
		"stop server",
		"pkgutil --forget com.tartoven.pkg",
	}
	if strings.Join(f.log, "\n") != strings.Join(want, "\n") {
		t.Errorf("outside actions = %q, want %q", f.log, want)
	}
	out := f.out.String()
	for _, s := range []string{
		"Tart Oven uninstall (user: tester)",
		f.at(agentPlist),
		"(links to the app)",
		"the installer receipt com.tartoven.pkg",
		"Keeps Tart, every VM and the image cache.",
		"Forgot installer receipt: com.tartoven.pkg",
		"Done.",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q:\n%s", s, out)
		}
	}
}

func TestUninstallAllRemovesVMsAndImageCache(t *testing.T) {
	f := newFakeMac(t)
	f.u.all = true
	f.u.yes = true
	if err := f.u.uninstall(); err != nil {
		t.Fatal(err)
	}
	f.assertInstallRemoved()
	assertGone(t, f.storage)
	assertGone(t, filepath.Join(f.home, ".tart"))
	if out := f.out.String(); !strings.Contains(out, "Will also delete every VM in the storage folder") || !strings.Contains(out, f.storage) {
		t.Errorf("plan does not name the storage folder:\n%s", out)
	}
}

func TestUninstallAllRefusesRunningVM(t *testing.T) {
	f := newFakeMac(t)
	f.vms = []string{"web"}
	f.u.all = true
	f.u.yes = true
	err := f.u.uninstall()
	if err == nil || err.Error() != "--all refused: VM web is running. Stop it first." {
		t.Fatalf("err = %v", err)
	}
	f.assertNothingRemoved()
}

func TestUninstallAllStopsWhenRunningVMsCannotBeChecked(t *testing.T) {
	f := newFakeMac(t)
	f.vmErr = errors.New("tart not found")
	f.u.all = true
	f.u.yes = true
	err := f.u.uninstall()
	if err == nil || !strings.Contains(err.Error(), "check the running VMs") {
		t.Fatalf("err = %v", err)
	}
	f.assertNothingRemoved()
}

func TestUninstallWithoutAllContinuesPastRunningVM(t *testing.T) {
	f := newFakeMac(t)
	f.vms = []string{"web"}
	f.u.yes = true
	if err := f.u.uninstall(); err != nil {
		t.Fatal(err)
	}
	if out := f.out.String(); !strings.Contains(out, "Note: VM web is running. Stopping Tart Oven may stop it.") {
		t.Errorf("output lacks the running VM note:\n%s", out)
	}
	f.assertInstallRemoved()
	assertKept(t, filepath.Join(f.storage, "web", "disk.img"))
}

// A storage folder that is too broad is refused under --all, and only then,
// because only --all deletes it.
func TestUninstallRefusesTooBroadStorageFolder(t *testing.T) {
	cases := []struct {
		name    string
		storage func(f *fakeMac) string
	}{
		{"root", func(*fakeMac) string { return "/" }},
		{"Users", func(*fakeMac) string { return "/Users" }},
		{"Users/Shared", func(*fakeMac) string { return "/Users/Shared" }},
		{"Volumes", func(*fakeMac) string { return "/Volumes" }},
		{"Applications", func(*fakeMac) string { return "/Applications" }},
		{"relative", func(*fakeMac) string { return "Tart" }},
		{"the home folder", func(f *fakeMac) string { return f.home }},
		{"the folder above home", func(f *fakeMac) string { return filepath.Dir(f.home) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeMac(t)
			f.writeState(c.storage(f), f.shared)
			f.u.all = true
			f.u.yes = true
			err := f.u.uninstall()
			if err == nil || !strings.Contains(err.Error(), "refusing to delete the VM folder") {
				t.Fatalf("err = %v, want a refusal", err)
			}
			f.assertNothingRemoved()
		})
	}
}

func TestUninstallWithoutAllIgnoresStorageFolder(t *testing.T) {
	f := newFakeMac(t)
	f.writeState("/", f.shared)
	f.u.yes = true
	if err := f.u.uninstall(); err != nil {
		t.Fatalf("without --all the storage folder is not deleted, so it is not checked: %v", err)
	}
	f.assertInstallRemoved()
}

// Each case puts a symlink where the uninstall would delete, and the folder it
// points at must come through untouched.
func TestUninstallRefusesSymlinks(t *testing.T) {
	cases := []struct {
		name  string
		all   bool
		setup func(f *fakeMac, elsewhere string) (kept string)
	}{
		{"data folder is a symlink", false, func(f *fakeMac, e string) string {
			moveAndLink(f.t, filepath.Join(f.home, ".tart-oven"), filepath.Join(e, "data"))
			return filepath.Join(e, "data", "tokens")
		}},
		{"a folder above the LaunchAgents plist is a symlink", false, func(f *fakeMac, e string) string {
			moveAndLink(f.t, f.at("/Library"), filepath.Join(e, "Library"))
			return filepath.Join(e, agentPlist)
		}},
		{"link folder is a symlink", false, func(f *fakeMac, e string) string {
			moveAndLink(f.t, f.at("/usr/local/bin"), filepath.Join(e, "bin"))
			return filepath.Join(e, "bin", "tart-oven")
		}},
		{"VM storage folder is a symlink", true, func(f *fakeMac, e string) string {
			moveAndLink(f.t, f.storage, filepath.Join(e, "vms"))
			// The shared folder moves out of the storage folder, so the storage
			// check is the one that refuses.
			f.writeState(f.storage, filepath.Join(e, "shared"))
			return filepath.Join(e, "vms", "web", "disk.img")
		}},
		{"image cache folder is a symlink", true, func(f *fakeMac, e string) string {
			moveAndLink(f.t, filepath.Join(f.home, ".tart"), filepath.Join(e, "tart"))
			return filepath.Join(e, "tart", "cache", "image")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeMac(t)
			elsewhere := tempDir(t)
			kept := c.setup(f, elsewhere)
			f.u.all = c.all
			f.u.yes = true
			err := f.u.uninstall()
			if err == nil || !strings.Contains(err.Error(), "symlink") {
				t.Fatalf("err = %v, want a symlink refusal", err)
			}
			if len(f.log) != 0 {
				t.Errorf("outside actions ran: %v", f.log)
			}
			assertKept(t, kept)
		})
	}
}

// A link that points at some other file is kept, and so is its target.
func TestUninstallKeepsLinkToAnotherFile(t *testing.T) {
	f := newFakeMac(t)
	other := f.at("/opt/other-tool")
	f.mkfile(other, "other")
	if err := os.Remove(f.at(appLink)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, f.at(appLink)); err != nil {
		t.Fatal(err)
	}
	f.u.yes = true
	if err := f.u.uninstall(); err != nil {
		t.Fatal(err)
	}
	assertKept(t, f.at(appLink))
	assertKept(t, other)
	if out := f.out.String(); !strings.Contains(out, "Keeps "+f.at(appLink)+": it is not a link to the app") {
		t.Errorf("output does not say the link is kept:\n%s", out)
	}
}

func TestUninstallWithoutTerminalExplainsHowToProceed(t *testing.T) {
	cases := []struct {
		name     string
		terminal bool
		in       bool
	}{
		{"no terminal", false, true},
		{"terminal without input", true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeMac(t)
			f.u.terminal = c.terminal
			if c.in {
				f.u.in = strings.NewReader("y\n")
			}
			err := f.u.uninstall()
			if err == nil || !strings.Contains(err.Error(), "nothing removed: there is no terminal to ask on. Run again with --yes") {
				t.Fatalf("err = %v", err)
			}
			f.assertNothingRemoved()
		})
	}
}

func TestUninstallConfirmation(t *testing.T) {
	cases := []struct {
		name    string
		all     bool
		answer  string
		removed bool
		prompt  string
	}{
		{"y", false, "y\n", true, "Continue? [y/N] "},
		{"yes", false, "yes\n", true, "Continue? [y/N] "},
		{"capital Y", false, "Y\n", true, "Continue? [y/N] "},
		{"empty answer", false, "\n", false, "Continue? [y/N] "},
		{"no", false, "n\n", false, "Continue? [y/N] "},
		{"DELETE is not asked without --all", false, "DELETE\n", false, "Continue? [y/N] "},
		{"DELETE with --all", true, "DELETE\n", true, "Type DELETE to continue: "},
		{"y is rejected with --all", true, "y\n", false, "Type DELETE to continue: "},
		{"delete in lower case is rejected with --all", true, "delete\n", false, "Type DELETE to continue: "},
		{"empty answer with --all", true, "\n", false, "Type DELETE to continue: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeMac(t)
			f.u.terminal = true
			f.u.in = strings.NewReader(c.answer)
			f.u.all = c.all
			if err := f.u.uninstall(); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(f.out.String(), c.prompt) {
				t.Errorf("output lacks the prompt %q:\n%s", c.prompt, f.out.String())
			}
			if c.removed {
				f.assertInstallRemoved()
				if c.all {
					assertGone(t, f.storage)
				}
				return
			}
			if !strings.Contains(f.out.String(), "Nothing done.") {
				t.Errorf("output lacks \"Nothing done.\":\n%s", f.out.String())
			}
			f.assertNothingRemoved()
		})
	}
}

// An unanswered prompt (input ends before any line) is an error, not a "no".
func TestUninstallNoAnswerIsAnError(t *testing.T) {
	for _, all := range []bool{false, true} {
		name := "without --all"
		if all {
			name = "with --all"
		}
		t.Run(name, func(t *testing.T) {
			f := newFakeMac(t)
			f.u.terminal = true
			f.u.in = strings.NewReader("")
			f.u.all = all
			err := f.u.uninstall()
			const want = "nothing removed: no answer was given. Run again with --yes"
			if err == nil || err.Error() != want {
				t.Fatalf("err = %v, want %q", err, want)
			}
			f.assertNothingRemoved()
		})
	}
}

// assertInstallKept checks that the install, the settings and the VM disk are
// still there after a refused uninstall. Unlike assertNothingRemoved it does not
// look at the outside actions.
func (f *fakeMac) assertInstallKept() {
	f.t.Helper()
	for _, p := range []string{
		f.at(agentPlist), f.at(appBinary), f.at(appLink), f.at(outLogPath),
		filepath.Join(f.home, ".tart-oven", "state.json"),
		filepath.Join(f.storage, "web", "disk.img"),
		filepath.Join(f.home, ".tart", "cache", "image"),
	} {
		assertKept(f.t, p)
	}
}

// With --all the running VMs are checked again after the server stops. A VM
// that is found then stops the uninstall before anything else is removed.
func TestUninstallAllRechecksRunningVMsAfterStop(t *testing.T) {
	f := newFakeMac(t)
	calls := 0
	f.u.runningVMs = func() ([]string, error) {
		calls++
		if calls == 2 {
			return []string{"web"}, nil
		}
		return nil, nil
	}
	f.u.all = true
	f.u.yes = true
	err := f.u.uninstall()
	if err == nil || !strings.Contains(err.Error(), "VM web is running") || !strings.Contains(err.Error(), "Nothing else was removed") {
		t.Fatalf("err = %v, want a refusal that names the VM and says nothing else was removed", err)
	}
	if calls != 2 {
		t.Errorf("runningVMs was called %d times, want 2", calls)
	}
	want := []string{"launchctl bootout gui/501/com.tartoven.agent", "stop server"}
	if strings.Join(f.log, "\n") != strings.Join(want, "\n") {
		t.Errorf("outside actions = %q, want %q", f.log, want)
	}
	f.assertInstallKept()
	assertKept(t, f.storage)
}

// If the second check cannot run, the uninstall stops in the same way.
func TestUninstallAllStopsWhenRecheckFails(t *testing.T) {
	f := newFakeMac(t)
	calls := 0
	f.u.runningVMs = func() ([]string, error) {
		calls++
		if calls == 2 {
			return nil, errors.New("tart not found")
		}
		return nil, nil
	}
	f.u.all = true
	f.u.yes = true
	err := f.u.uninstall()
	if err == nil || !strings.Contains(err.Error(), "check the running VMs") || !strings.Contains(err.Error(), "Nothing else was removed") {
		t.Fatalf("err = %v", err)
	}
	f.assertInstallKept()
	assertKept(t, f.storage)
}

// A shared folder given as a relative path is not resolved against the folder
// the command runs in. The guest agent is skipped, and the rest is removed.
func TestUninstallSkipsRelativeSharedFolder(t *testing.T) {
	f := newFakeMac(t)
	f.writeState(f.storage, "Resources")
	f.u.yes = true
	if err := f.u.uninstall(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertGone(t, f.at(agentPlist))
	assertGone(t, f.at(appBundle))
	assertGone(t, f.at(appFolder))
	assertGone(t, filepath.Join(f.home, ".tart-oven"))
	assertKept(t, filepath.Join(f.shared, guestAgentName))
	if strings.Contains(f.out.String(), "guest agent staged") {
		t.Errorf("plan names the guest agent although its folder is relative:\n%s", f.out.String())
	}
}

// If the server does not stop, nothing else is removed and the receipt stays.
func TestUninstallStopsWhenServerDoesNotStop(t *testing.T) {
	f := newFakeMac(t)
	f.stopErr = errors.New("still answering")
	f.u.yes = true
	err := f.u.uninstall()
	if err == nil || !strings.Contains(err.Error(), "the server did not stop") {
		t.Fatalf("err = %v", err)
	}
	want := []string{"launchctl bootout gui/501/com.tartoven.agent", "stop server"}
	if strings.Join(f.log, "\n") != strings.Join(want, "\n") {
		t.Errorf("outside actions = %q, want %q", f.log, want)
	}
	assertKept(t, f.at(agentPlist))
	assertKept(t, filepath.Join(f.home, ".tart-oven", "state.json"))
}

func TestUninstallUserNames(t *testing.T) {
	cases := []struct {
		name    string
		sudo    string
		console func() (string, error)
		wantErr string
	}{
		{"no sudo user and no console user", "", nil, "No logged-in user found"},
		{"console owner is root", "", func() (string, error) { return "root", nil }, "No logged-in user found"},
		{"console owner is loginwindow", "", func() (string, error) { return "loginwindow", nil }, "No logged-in user found"},
		{"console owner is _mbsetupuser", "", func() (string, error) { return "_mbsetupuser", nil }, "No logged-in user found"},
		{"path in the name", "../etc", nil, "bad user name"},
		{"console owner is used without sudo", "", func() (string, error) { return testUser, nil }, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeMac(t)
			f.u.sudoUser = c.sudo
			f.u.consoleUser = c.console
			f.u.yes = true
			err := f.u.uninstall()
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("err = %v, want %q", err, c.wantErr)
			}
			f.assertNothingRemoved()
		})
	}
}

// remove never touches a path outside the prefix, nor the prefix itself.
func TestRemoveRefusesPathsOutsidePrefix(t *testing.T) {
	f := newFakeMac(t)
	outside := filepath.Join(tempDir(t), "keep.txt")
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{outside, f.root, "/", filepath.Dir(f.root)} {
		if err := f.u.remove(p); err == nil {
			t.Errorf("remove(%q) returned no error", p)
		}
	}
	assertKept(t, outside)
	assertKept(t, f.root)
	assertKept(t, f.at(appBinary))
}
