package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// What the installer and the first run put on this Mac. agentLabel and
// agentPlist are in cli.go.
const (
	appFolder      = "/Library/Application Support/Tart Oven"
	appBinary      = appFolder + "/tart-oven"
	appLink        = "/usr/local/bin/tart-oven"
	appBundle      = "/Applications/Tart Oven.app"
	receiptID      = "com.tartoven.pkg"
	outLogPath     = "/Users/Shared/tart-oven.out.log"
	errLogPath     = "/Users/Shared/tart-oven.err.log"
	guestAgentName = "tart-guest-agent"
	uninstallUsage = "usage: sudo tart-oven uninstall [--all] [--yes]"
)

// uninstallArgs reads the flags of "tart-oven uninstall". Only --all and --yes
// are accepted. Anything else is a usage error.
func uninstallArgs(args []string) (all, yes bool, err error) {
	for _, a := range args {
		switch a {
		case "--all":
			all = true
		case "--yes":
			yes = true
		default:
			return false, false, errors.New(uninstallUsage)
		}
	}
	return all, yes, nil
}

// selfUninstall removes Tart Oven from this Mac. Everything it does to the
// outside world goes through a field, so the tests run in a temp folder with a
// fake runner and never reach launchctl, pkgutil, the real server or the real
// data folders.
type selfUninstall struct {
	prefix   string // "" on a Mac; a temp folder in tests. Installer paths are joined under it.
	all      bool   // also delete every VM in the storage folder and the image cache
	yes      bool   // do not ask first
	terminal bool   // a terminal is attached, so the question can be asked
	in       io.Reader
	out      io.Writer

	euid     int
	sudoUser string // SUDO_USER, "" when not run through sudo

	consoleUser func() (string, error)
	lookupUser  func(name string) (uid int, home string, err error)
	run         func(name string, args ...string) error

	// runningVMs lists the VMs that are running. An error means they could not
	// be checked.
	runningVMs func() (names []string, err error)
	// stopServer stops the Tart Oven server.
	stopServer func() error
	// statePath gives the path of state.json in the user's home folder. Nil
	// means ~/.tart-oven/state.json.
	statePath func(home string) string
}

func (u *selfUninstall) uninstall() error {
	if u.euid != 0 {
		return errors.New("run: sudo tart-oven uninstall")
	}
	name, err := u.userName()
	if err != nil {
		return err
	}
	uid, home, err := u.lookupUser(name)
	if err != nil {
		return fmt.Errorf("find user %s: %w", name, err)
	}
	statePath := filepath.Join(home, ".tart-oven", "state.json")
	if u.statePath != nil {
		statePath = u.statePath(home)
	}
	storage, shared := savedPaths(statePath)

	data := filepath.Join(home, ".tart-oven")
	tartHome := filepath.Join(home, ".tart")
	plist := u.at(agentPlist)
	link := u.at(appLink)
	bin := u.at(appBinary)
	app := u.at(appFolder)
	bundle := u.at(appBundle)
	logs := []string{u.at(outLogPath), u.at(errLogPath)}
	// The guest agent is removed only from an absolute shared folder. A relative
	// path would be resolved against the folder the command runs in.
	guest := ""
	if filepath.IsAbs(shared) {
		guest = filepath.Join(shared, guestAgentName)
	}

	// Refuse before anything is changed. A path is refused when it is, or sits
	// behind, a symlink, because root would then delete what the link points at.
	for _, p := range append([]string{plist, bundle, app, data, guest}, logs...) {
		if err := refuseSymlink(p); err != nil {
			return err
		}
	}
	linkIsApp := isLinkTo(link, bin)
	if linkIsApp && viaSymlink(filepath.Dir(link)) {
		return fmt.Errorf("refusing: %s sits behind a symlink. Nothing was removed", filepath.Dir(link))
	}
	if u.all {
		if why := storagePathProblem(storage, home); why != "" {
			return fmt.Errorf("refusing to delete the VM folder %s: %s. Nothing was removed", storage, why)
		}
		for _, p := range []string{storage, tartHome} {
			if err := refuseSymlink(p); err != nil {
				return err
			}
		}
	}

	running, vmErr := u.runningVMs()
	if vmErr != nil && u.all {
		return fmt.Errorf("check the running VMs: %w. Nothing was removed", vmErr)
	}
	if u.all && len(running) > 0 {
		return fmt.Errorf("--all refused: VM %s is running. Stop it first.", strings.Join(running, ", "))
	}

	// Plan.
	fmt.Fprintf(u.out, "Tart Oven uninstall (user: %s)\n\n", name)
	fmt.Fprintln(u.out, "  Will stop the server and remove:")
	fmt.Fprintf(u.out, "    %s\n", plist)
	switch {
	case linkIsApp:
		fmt.Fprintf(u.out, "    %s   (links to the app)\n", link)
	case pathExists(link):
		fmt.Fprintf(u.out, "  Keeps %s: it is not a link to the app\n", link)
	}
	fmt.Fprintf(u.out, "    %s\n", bundle)
	for _, l := range logs {
		fmt.Fprintf(u.out, "    %s\n", l)
	}
	if guest != "" {
		fmt.Fprintf(u.out, "    %s   (the guest agent staged for VMs)\n", guest)
	}
	fmt.Fprintf(u.out, "    %s   (settings, tokens, certificate)\n", data)
	fmt.Fprintf(u.out, "    %s   (the app folder, last)\n", app)
	fmt.Fprintf(u.out, "    the installer receipt %s\n", receiptID)
	if vmErr != nil {
		fmt.Fprintf(u.out, "  Could not check for running VMs (%v). Stop them yourself if any run.\n", vmErr)
	}
	if len(running) > 0 {
		fmt.Fprintf(u.out, "  Note: VM %s is running. Stopping Tart Oven may stop it.\n", strings.Join(running, ", "))
	}
	if u.all {
		fmt.Fprintf(u.out, "  Will also delete every VM in the storage folder and the image cache:\n    %s\n    %s\n", storage, tartHome)
	} else {
		fmt.Fprintln(u.out, "  Keeps Tart, every VM and the image cache.")
	}
	fmt.Fprintln(u.out)

	// Ask.
	if !u.yes {
		if !u.terminal || u.in == nil {
			return errors.New("nothing removed: there is no terminal to ask on. Run again with --yes")
		}
		// --all deletes VMs, so it needs the exact word DELETE. "y" is not enough.
		question, want := "Continue? [y/N] ", []string{"y", "yes"}
		if u.all {
			question, want = "Type DELETE to continue: ", []string{"DELETE"}
		}
		fmt.Fprint(u.out, question)
		line, err := bufio.NewReader(u.in).ReadString('\n')
		if line == "" && err != nil {
			// Input ended before any answer. That is not a "no".
			return errors.New("nothing removed: no answer was given. Run again with --yes")
		}
		answer := strings.TrimSpace(line)
		if !u.all {
			answer = strings.ToLower(answer)
		}
		if !oneOf(want, answer) {
			fmt.Fprintln(u.out, "Nothing done.")
			return nil
		}
	}

	// Do. The agent is unloaded before the server stops, so launchd does not
	// start the server again. A missing agent is not an error.
	_ = u.run("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", uid, agentLabel))
	if err := u.stopServer(); err != nil {
		return fmt.Errorf("the server did not stop (%v). Nothing else was removed; stop it with: tart-oven stop, then run this again", err)
	}
	// With --all, a VM that is running now (it started after the first check)
	// stops the uninstall before any file is removed.
	if u.all {
		still, err := u.runningVMs()
		if err != nil {
			return fmt.Errorf("check the running VMs after the server stopped: %w. Nothing else was removed", err)
		}
		if len(still) > 0 {
			return fmt.Errorf("--all refused: VM %s is running after the server stopped. Nothing else was removed. Stop it, then run this again", strings.Join(still, ", "))
		}
	}
	if err := u.removeLink(link, bin); err != nil {
		return err
	}
	for _, p := range append([]string{plist}, logs...) {
		if err := u.remove(p); err != nil {
			return err
		}
	}
	for _, p := range []string{guest, data, bundle, app} {
		if p == "" { // the guest agent was skipped above
			continue
		}
		if err := u.remove(p); err != nil {
			return err
		}
	}
	if err := u.run("pkgutil", "--forget", receiptID); err == nil {
		fmt.Fprintf(u.out, "Forgot installer receipt: %s\n", receiptID)
	}
	if u.all {
		for _, p := range []string{storage, tartHome} {
			if err := u.remove(p); err != nil {
				return err
			}
		}
	}
	fmt.Fprintln(u.out, "Done.")
	return nil
}

// userName is the user whose agent and folders are removed: SUDO_USER, else
// the owner of /dev/console.
func (u *selfUninstall) userName() (string, error) {
	name := u.sudoUser
	if name == "" && u.consoleUser != nil {
		name, _ = u.consoleUser()
	}
	switch {
	case name == "", name == "root", name == "loginwindow", name == "_mbsetupuser":
		return "", errors.New("No logged-in user found. Run this with sudo from the user's Terminal.")
	case strings.ContainsAny(name, "/\\\x00"), name == ".", name == "..":
		return "", fmt.Errorf("bad user name %q", name)
	}
	return name, nil
}

// at puts an installer path under the test prefix. In production it is empty.
func (u *selfUninstall) at(p string) string {
	return u.prefix + p
}

// refuseSymlink returns an error when p exists and is, or sits behind, a
// symlink. A path that does not exist is not refused.
func refuseSymlink(p string) error {
	if pathExists(p) && viaSymlink(p) {
		return fmt.Errorf("refusing: %s is a symlink or sits behind one. Nothing was removed", p)
	}
	return nil
}

// isLinkTo reports whether link is a symbolic link whose target is target.
func isLinkTo(link, target string) bool {
	fi, err := os.Lstat(link)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return false
	}
	got, err := os.Readlink(link)
	return err == nil && got == target
}

// removeLink deletes the command-line link, but only when it points at the
// app. Only the link is removed, never its target.
func (u *selfUninstall) removeLink(link, bin string) error {
	if !isLinkTo(link, bin) {
		return nil
	}
	if err := os.Remove(link); err != nil {
		return err
	}
	fmt.Fprintf(u.out, "Removed: %s\n", link)
	return nil
}

// remove deletes target and everything in it. Each path is checked again
// before it is removed. In tests, a path outside the prefix is refused, so a
// wrong path cannot reach the rest of the disk.
func (u *selfUninstall) remove(target string) error {
	clean := filepath.Clean(target)
	if clean == "/" {
		return errors.New("refusing to remove /")
	}
	if u.prefix != "" && (!within(u.prefix, clean) || clean == filepath.Clean(u.prefix)) {
		return fmt.Errorf("refusing to remove %s: it is outside %s", target, u.prefix)
	}
	if !pathExists(clean) {
		return nil
	}
	if viaSymlink(clean) {
		return fmt.Errorf("refusing to remove %s: it is a symlink or sits behind one", clean)
	}
	if err := os.RemoveAll(clean); err != nil {
		return fmt.Errorf("remove %s: %w", clean, err)
	}
	fmt.Fprintf(u.out, "Removed: %s\n", clean)
	return nil
}

// oneOf reports whether s is one of list.
func oneOf(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
