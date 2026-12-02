package server

import (
	"context"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
	"tart-oven/internal/mdm"
	"time"
)

// copyMDMProfileToVM obtains a fresh (unexpired) enrollment profile and copies
// it to name's Desktop, mirroring handleMDMProfile's target-selection and
// transfer logic so both the manual "Copy MDM profile" panel and the
// auto-enroll flow push the same kind of profile the same way. Kept separate
// from handleMDMProfile (rather than factored out of it) to avoid touching the
// heavily-tested HTTP handler for this first version; the Jamf School branch
// below deliberately repeats the handler's, and the two should be kept in step.
//
// A Jamf Pro profile is generated locally; a Jamf School profile is downloaded,
// and every download mints a fresh client identity (a device record) in the
// tenant. So nothing that can fail cheaply may be left until after the fetch.
//
// The error text from here becomes Task.Error, an m.logs line and the process
// log, all of which reach every browser over SSE. For School that text is built
// from the failed stage alone (safeMDMStageError), never from an underlying
// error, because those can carry the profile: it embeds a PKCS#12 identity and
// that identity's cleartext password.
func (m *Manager) copyMDMProfileToVM(ctx context.Context, name, profileID, sshUserOverride, sshPasswordOverride string) (path, payloadUUID string, err error) {
	m.mu.Lock()
	cfg := m.cfg
	vm := m.vms[name]
	var vmCopy VM
	if vm != nil {
		vmCopy = *vm
	}
	m.mu.Unlock()
	if vm == nil {
		return "", "", fmt.Errorf("VM %q not found", name)
	}

	var targetProfile JamfProfile
	profileFound := false
	if profileID != "" {
		targetProfile, profileFound = jamfProfileByID(cfg, profileID)
		if !profileFound {
			return "", "", fmt.Errorf("selected Jamf server profile no longer exists")
		}
	}
	if !profileFound && len(cfg.JamfProfiles) > 0 {
		targetProfile = cfg.JamfProfiles[0]
		profileFound = true
	}
	if !profileFound {
		targetProfile = JamfProfile{
			Name:           "Default Server",
			Kind:           JamfKindPro, // the legacy single-server config is always Jamf Pro
			BaseURL:        cfg.JamfBaseURL,
			InvitationCode: cfg.JamfInvitationCode,
		}
	}

	username, password := effectiveSSHCredentials(cfg, &vmCopy)
	if strings.TrimSpace(sshUserOverride) != "" {
		username = strings.TrimSpace(sshUserOverride)
	}
	if sshPasswordOverride != "" {
		password = sshPasswordOverride
	}
	sshTimeout := cfg.SSHTimeoutSec
	if sshTimeout < 1 {
		sshTimeout = 30
	}
	// A VM with a working guest agent needs neither SSH credentials nor an IP.
	viaAgent := vmCopy.State == "running" && m.guestAgentAvailable(name)
	baseURL, baseURLErr := normalizeJamfBaseURL(targetProfile.BaseURL)
	// Each kind stores only the secrets it uses. Anything that is not explicitly
	// School is treated as Pro, as in handleMDMProfile.
	isSchool := targetProfile.Kind == JamfKindSchool
	secretsMissing := strings.TrimSpace(targetProfile.InvitationCode) == ""
	secretsName := "invitation code"
	if isSchool {
		secretsMissing = strings.TrimSpace(targetProfile.Network) == "" ||
			strings.TrimSpace(targetProfile.Location) == ""
		secretsName = "network or location"
	}
	if baseURLErr != nil || baseURL == "" || secretsMissing ||
		(!viaAgent && (strings.TrimSpace(username) == "" || strings.TrimSpace(password) == "")) {
		return "", "", fmt.Errorf("MDM profile configuration is incomplete (Jamf server URL, %s, or SSH credentials missing)", secretsName)
	}
	if vmCopy.State != "running" {
		return "", "", fmt.Errorf("VM is not running")
	}

	ip := strings.TrimSpace(vmCopy.IP)
	if ip == "" && !viaAgent {
		if m.mdmResolveIP == nil {
			return "", "", fmt.Errorf("IP resolver unavailable")
		}
		ip, err = m.mdmResolveIP(ctx, name, cfg.VMStoragePath)
		if err != nil || strings.TrimSpace(ip) == "" {
			return "", "", fmt.Errorf("could not resolve VM IP: %w", err)
		}
		ip = strings.TrimSpace(ip)
	}

	// Checked before the profile exists, not after: see the note on mint-then-fail above.
	if m.mdmCopier == nil && !viaAgent {
		return "", "", fmt.Errorf("profile copy service unavailable")
	}

	var profile []byte
	var uuid string
	if isSchool {
		if m.schoolFetcher == nil {
			return "", "", errors.New("Jamf School profile service unavailable")
		}
		// Three sequential HTTPS round-trips to the tenant's server. m.mu was released
		// above and everything since works from the cfg/vmCopy snapshots, which is what
		// keeps this off the lock; tart.go:24 forbids network IO while holding it.
		// Guarded by TestCopyMDMProfileToVMFetchesSchoolProfileWithoutHoldingManagerLock.
		// Trimmed to match the validation above, which tests the trimmed values.
		profile, err = m.schoolFetcher.FetchProfile(ctx, mdm.SchoolInput{
			BaseURL:  baseURL,
			Network:  strings.TrimSpace(targetProfile.Network),
			Location: strings.TrimSpace(targetProfile.Location),
		})
		if err != nil {
			// internal/mdm types every error on this path with the step that failed.
			// StageDownload is a floor for an untyped one, not a diagnosis.
			stage := mdm.StageDownload
			var stageErr *mdm.StageError
			if errors.As(err, &stageErr) {
				stage = stageErr.Stage
			}
			_, message := safeMDMStageError(stage)
			return "", "", errors.New(message)
		}
		// uuid stays empty: the server generated this profile, and it normally arrives
		// as signed DER we deliberately do not parse. See CopyAndVerify.
	} else {
		profile, uuid, err = mdm.GenerateProfile(mdm.ProfileInput{
			BaseURL:        baseURL,
			InvitationCode: targetProfile.InvitationCode,
		}, cryptorand.Reader)
		if err != nil {
			return "", "", fmt.Errorf("generate profile: %w", err)
		}
	}

	target := mdm.TransferTarget{
		Address:  net.JoinHostPort(ip, "22"),
		Username: username,
		Password: password,
		Timeout:  time.Duration(sshTimeout) * time.Second,
	}
	if err := m.copyProfile(ctx, name, viaAgent, target, profile, uuid); err != nil {
		if isSchool {
			// The transport's own text (guest stderr, which can echo the command line
			// holding the profile; SSH addresses) stays out of anything that is published.
			stage := mdm.StageSFTP
			if viaAgent {
				stage = mdm.StageAgent
			}
			var stageErr *mdm.StageError
			if errors.As(err, &stageErr) {
				stage = stageErr.Stage
			}
			_, message := safeMDMStageError(stage)
			return "", "", errors.New(message)
		}
		return "", "", fmt.Errorf("copy profile: %w", err)
	}
	m.recordEnrollProfile(name, profile, isSchool)
	return mdm.ProfileDisplayPath, uuid, nil
}

// desktopProfileProbe says what lies at ~/Desktop/mdm_enroll.mobileconfig on the
// guest: "no" (nothing there), "yes" (a plain XML plist with no PKCS#12 identity
// payload, such as the Jamf Pro profile Tart Oven generates), or "identity
// <sha256>" for everything else.
//
// It fails closed. A Jamf School profile is signed (binary), and whether its
// PKCS#12 payload type stays readable to grep inside that envelope is unconfirmed,
// so "carries an identity" is also assumed for any file that is not plain XML, or
// that grep could not read (exit status other than 1). The cost of a false
// "identity" is an error asking the user to choose a profile; the cost of a false
// "yes" would be clones silently sharing one device identity.
const desktopProfileProbe = `f="$HOME/` + mdm.ProfileRemotePath + `"; if [ ! -f "$f" ]; then echo no; else /usr/bin/grep -aq com.apple.security.pkcs12 "$f"; rc=$?; first=$(/usr/bin/head -c 1 "$f" 2>/dev/null); if [ "$rc" -ne 1 ] || [ "$first" != "<" ]; then echo "identity $(/usr/bin/shasum -a 256 "$f" | /usr/bin/cut -d' ' -f1)"; else echo yes; fi; fi`

// identitySHA256 is how a pushed profile is fingerprinted: for the record on the VM and for the copy check.
func identitySHA256(profile []byte) string {
	sum := sha256.Sum256(profile)
	return hex.EncodeToString(sum[:])
}

// desktopProfileDecision turns the probe answer into what auto-enroll does with
// the profile it found. reuse: enroll with it. foreignIdentity: it carries a
// device identity this VM was not given by Tart Oven (a clone of a VM that held
// one), so it must not be used: two VMs presenting one identity collide their
// records in Jamf School. recorded is VM.EnrollIdentitySHA256.
func desktopProfileDecision(probeOutput, recorded string) (reuse, foreignIdentity bool) {
	answer := strings.TrimSpace(probeOutput)
	if i := strings.LastIndex(answer, "\n"); i >= 0 {
		answer = strings.TrimSpace(answer[i+1:])
	}
	switch {
	case answer == "yes":
		return true, false
	case answer == "identity" || strings.HasPrefix(answer, "identity "):
		// "identity" alone: the file could not be read to fingerprint it, which is
		// no reason to trust it.
		sha := strings.TrimSpace(strings.TrimPrefix(answer, "identity"))
		if recorded != "" && sha == recorded {
			return true, false
		}
		return false, true
	}
	return false, false
}

// recordEnrollProfile remembers which device identity, if any, now sits on the
// VM's Desktop. A Jamf Pro profile replaces (and so forgets) a School one.
func (m *Manager) recordEnrollProfile(name string, profile []byte, isSchool bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	vm := m.vms[name]
	if vm == nil {
		return
	}
	if isSchool {
		vm.EnrollIdentitySHA256 = identitySHA256(profile)
	} else {
		vm.EnrollIdentitySHA256 = ""
	}
	m.save()
}

// copyProfile puts the enrollment profile on the guest's Desktop and checks it
// arrived intact: through the guest agent when viaAgent, otherwise over SFTP.
func (m *Manager) copyProfile(ctx context.Context, name string, viaAgent bool, target mdm.TransferTarget, profile []byte, payloadUUID string) error {
	if viaAgent {
		return m.copyProfileViaAgent(ctx, name, profile)
	}
	return m.mdmCopier.CopyAndVerify(ctx, target, profile, payloadUUID)
}

// copyProfileViaAgent is the guest-agent counterpart of the SFTP copier: it
// writes the profile through a shell command and checks it arrived intact.
//
// The profile travels on the command's stdin, as one line of base64, never in
// the command line: a Jamf School profile holds a private key and its cleartext
// password, and `tart exec` arguments are visible to every local user in the
// host's process list. The command reads one line instead of waiting for end of
// input, because `tart exec -i` is not known to deliver one. umask 077 keeps the
// file private from its first byte, and the check compares a SHA-256 taken in
// the guest, so no profile data comes back over stdout and a binary (DER)
// profile needs no special handling.
func (m *Manager) copyProfileViaAgent(ctx context.Context, name string, profile []byte) error {
	const remote = `"$HOME/` + mdm.ProfileRemotePath + `"`
	// Decoded into a temporary file and moved into place, so a short or damaged
	// line, or an agent that drops mid-stream, never leaves a truncated profile
	// where the next run would find and reuse it, and an older file or symlink at
	// the target is replaced rather than written through.
	write := `umask 077; tmp="$HOME/Desktop/.mdm_enroll.$$"; IFS= read -r line && mkdir -p "$HOME/Desktop" && printf %s "$line" | /usr/bin/base64 -D > "$tmp" && chmod 600 "$tmp" && mv -f "$tmp" ` + remote + ` || { rm -f "$tmp"; exit 1; }`
	// `tart exec -i` is not known to deliver the line on every host; without a
	// bound the read would wait for as long as the task runs.
	ctx, cancel := context.WithTimeout(ctx, agentPushTimeout)
	defer cancel()
	res, handled := m.execViaAgentInput(ctx, name, write, base64.StdEncoding.EncodeToString(profile)+"\n")
	switch {
	case !handled:
		return &mdm.StageError{Stage: mdm.StageAgent, Err: errors.New("the guest agent did not respond")}
	case res.Error != "":
		return &mdm.StageError{Stage: mdm.StageAgent, Err: fmt.Errorf("write remote profile: %s", res.Error)}
	case res.ExitCode != 0:
		return &mdm.StageError{Stage: mdm.StageAgent, Err: fmt.Errorf("write remote profile: exit %d: %s", res.ExitCode, strings.TrimSpace(res.Stderr))}
	}

	res, handled = m.execViaAgent(ctx, name, "/usr/bin/shasum -a 256 "+remote, "")
	if !handled || res.Error != "" || res.ExitCode != 0 {
		return &mdm.StageError{Stage: mdm.StageVerification, Err: errors.New("read remote profile failed")}
	}
	if fields := strings.Fields(res.Stdout); len(fields) == 0 || fields[0] != identitySHA256(profile) {
		return &mdm.StageError{Stage: mdm.StageVerification, Err: errors.New("remote profile does not match generated profile")}
	}
	return nil
}

// autoEnrollScript drives a guest end-to-end from wherever it currently is —
// possibly mid Setup-Assistant (macOS re-runs the full first-boot OOBE whenever
// --random-serial gives it a hardware identity it has never seen, even on a VM
// that already booted once before) — through to installing the
// ~/Desktop/mdm_enroll.mobileconfig profile already placed there by
// copyMDMProfileToVM, and on to a confirmed MDM enrollment.
//
// It is one long UI-scripting recipe rather than a handful of clean AppleEvents
// because most of the controls involved (System Settings' Device Management
// list, the Setup Assistant FileVault sheet) are SwiftUI views that don't expose
// accessible names and, in one case, don't even respond to synthetic AXPress —
// only to a real Tab-then-Return keyboard focus change. Every quirk below (the
// unlabeled-button ordinal matching, the "+" add-profile flow instead of the
// unresponsive list row, the SecurityAgent panel living outside System
// Settings' own window) was found and confirmed by hand against a real VM
// before being folded in here; see the design discussion for the dead ends
// (VNC-level input, direct TCC.db writes) that were deliberately not taken.
//
// Runs as a single guest exec, over the guest agent or SSH (mirrors sshExec's
// one-shot model): the script
// writes its own AppleScript helper files under /tmp/ae on the guest via
// heredocs, so no separate file transfer is needed. The guest's sudo/SecurityAgent
// password is read from stdin (fed the same way execInGuest already feeds a
// sudo password) rather than embedded in the script text, so it never appears in
// argv or in the "ssh sudo exec" log line.
//
// Exits 0 and prints RESULT=ENROLLED on success; a non-zero exit with
// RESULT=NOT_ENROLLED, RESULT=OOBE_TIMEOUT or RESULT=VO_NOT_READY (VoiceOver
// did not answer on macOS 27.3 and later) reports the failure mode.
const autoEnrollScript = `#!/bin/bash
set -u
# Send stderr into stdout, so lines written with >&2 (vo_allow_prompt) keep their
# order in the task log. Command substitutions capture stdout only, so $(vo_state)
# still gets just the state text.
exec 2>&1
IFS= read -r VMPASS
# The boot settle countdown popup (settle_notice.go) is replaced by the
# "Enrollment in progress" notice below. The pattern is anchored so it matches
# only the popup's osascript, not this shell, whose argv holds this script.
/usr/bin/pkill -f '^/usr/bin/osascript -l JavaScript /tmp/ae/settle-notice.js' >/dev/null 2>&1 || true
LOG=/tmp/auto_enroll.log
echo "=== auto-enroll run $(date) ===" > "$LOG"

mkdir -p /tmp/ae
cat > /tmp/ae/dumpproc.scpt << 'EOF'
on run argv
  set procName to item 1 of argv
  tell application "System Events"
    tell process procName
      set out to ""
      set allEls to entire contents of window 1
      repeat with el in allEls
        set r to ""
        set n to ""
        try
          set r to (role of el) as string
        end try
        try
          set n to (name of el) as string
        end try
        if n is not "" and n is not "missing value" then
          set out to out & r & ": " & n & linefeed
        end if
      end repeat
      return out
    end tell
  end tell
end run
EOF

cat > /tmp/ae/clickcontains.scpt << 'EOF'
on run argv
  set targetSubstr to item 1 of argv
  set procName to item 2 of argv
  tell application "System Events"
    tell process procName
      set allEls to entire contents of window 1
      repeat with el in allEls
        set n to ""
        try
          set n to (name of el) as string
        end try
        if n contains targetSubstr then
          click el
          return "clicked: " & n
        end if
      end repeat
      return "not found"
    end tell
  end tell
end run
EOF

cat > /tmp/ae/clickexact.scpt << 'EOF'
on run argv
  set targetName to item 1 of argv
  set procName to item 2 of argv
  tell application "System Events"
    tell process procName
      set allEls to entire contents of window 1
      repeat with el in allEls
        set r to ""
        set n to ""
        try
          set r to (role of el) as string
        end try
        try
          set n to (name of el) as string
        end try
        if r is "AXButton" and n is targetName then
          click el
          return "clicked exact: " & n
        end if
      end repeat
      return "not found"
    end tell
  end tell
end run
EOF

# Clicks the Nth (1-indexed) unlabeled AXButton (name missing, description
# "button" — the generic SwiftUI buttons System Settings doesn't expose a
# title for). idx: positive = from start, negative = from end (-1 = last
# = the sheet's primary/rightmost action, e.g. Continue or Install).
cat > /tmp/ae/clickgeneric.scpt << 'EOF'
on run argv
  set idx to (item 1 of argv) as integer
  set procName to item 2 of argv
  tell application "System Events"
    tell process procName
      set allEls to entire contents of window 1
      set candidates to {}
      repeat with el in allEls
        set r to ""
        set d to ""
        set n to "x"
        try
          set r to (role of el) as string
        end try
        try
          set d to (description of el) as string
        end try
        try
          set n to (name of el) as string
        end try
        if r is "AXButton" and d is "button" and (n is "missing value" or n is "") then
          set end of candidates to el
        end if
      end repeat
      set c to count of candidates
      if c is 0 then return "no candidates"
      if idx > 0 then
        set target to idx
      else
        set target to c + idx + 1
      end if
      if target < 1 or target > c then return "index out of range (n=" & c & ")"
      click (item target of candidates)
      return "clicked generic #" & target & " of " & c
    end tell
  end tell
end run
EOF

# Reports, in one pass over window 1, what the profile-install wait needs:
# rights=1 when an element's name contains "Rights" (the Jamf Pro profile
# sheet), and anon=<n>, the number of unnamed buttons, counted exactly as
# clickgeneric.scpt counts them. One pass, because walking the entire contents
# of System Settings takes seconds (about 8 s per pass in a 2026-11-07 run).
cat > /tmp/ae/sheetstate.scpt << 'EOF'
on run argv
  set procName to item 1 of argv
  tell application "System Events"
    tell process procName
      set allEls to entire contents of window 1
      set rights to 0
      set anon to 0
      repeat with el in allEls
        set r to ""
        set d to ""
        set n to "x"
        try
          set r to (role of el) as string
        end try
        try
          set d to (description of el) as string
        end try
        try
          set n to (name of el) as string
        end try
        if n contains "Rights" then set rights to 1
        if r is "AXButton" and d is "button" and (n is "missing value" or n is "") then set anon to anon + 1
      end repeat
      return "rights=" & rights & " anon=" & anon
    end tell
  end tell
end run
EOF

# Clicks the "+" (add profile) button under General > Device Management.
# macOS 26/27's redesigned System Settings sidebar renders its ~30 nav rows
# as anonymous AXButtons (no name, description "button") — the same shape
# clickgeneric.scpt matches on — so an unscoped "click generic #1" now hits a
# sidebar row instead of "+". Addressing the sidebar/detail split by AXGroup
# class (e.g. "group 1 of splitter group 1 of ...") turned out unreliable —
# it intermittently reports empty groups depending on window/render state —
# so this filters by on-screen position instead: the sidebar's anonymous
# buttons sit within ~220px of the window's left edge; "+"/"-" sit well to
# the right of that, in the detail pane. Falls back to the old unscoped
# whole-window search if position data isn't available for some reason.
cat > /tmp/ae/clickaddprofile.scpt << 'EOF'
on run argv
  set procName to item 1 of argv
  tell application "System Events"
    tell process procName
      set candidates to {}
      -- The window's position/geometry can be momentarily unavailable right
      -- after System Settings launches or navigates (its AX tree is still
      -- settling), which would otherwise make the position filter below spuriously
      -- see zero candidates on a "cold" call. Give it a few short retries before
      -- falling back to the unscoped (less reliable, ordinal-only) search.
      repeat with attempt from 1 to 4
        try
          -- Splitting the property-get from the indexing matters here:
          -- "item 1 of (position of window 1)" throws "can't make ... into
          -- type specifier" (-1700) because System Events hands back a live
          -- property reference, not a plain list, until it's captured into a
          -- variable first. Combining them in one expression silently aborts
          -- this whole try block on every call, which is what was actually
          -- causing the permanent fallback to the unscoped ordinal search.
          set winPos to position of window 1
          set winX to item 1 of winPos
          set allEls to entire contents of window 1
          repeat with el in allEls
            set r to ""
            set d to ""
            set n to "x"
            try
              set r to (role of el) as string
            end try
            try
              set d to (description of el) as string
            end try
            try
              set n to (name of el) as string
            end try
            if r is "AXButton" and d is "button" and (n is "missing value" or n is "") then
              try
                set elPos to position of el
                set elX to item 1 of elPos
                if elX > (winX + 220) then
                  set end of candidates to el
                end if
              end try
            end if
          end repeat
        end try
        if (count of candidates) > 0 then exit repeat
        delay 1
      end repeat
      if (count of candidates) is 0 then
        set allEls to entire contents of window 1
        repeat with el in allEls
          set r to ""
          set d to ""
          set n to "x"
          try
            set r to (role of el) as string
          end try
          try
            set d to (description of el) as string
          end try
          try
            set n to (name of el) as string
          end try
          if r is "AXButton" and d is "button" and (n is "missing value" or n is "") then
            set end of candidates to el
          end if
        end repeat
      end if
      set c to count of candidates
      if c is 0 then return "no candidates"
      click (item 1 of candidates)
      return "clicked add-profile button (" & c & " candidates in scope)"
    end tell
  end tell
end run
EOF

# Last-resort fallback for a pane with exactly one enabled button, whatever
# it's called (e.g. a single "Continue" on an informational pane we don't
# otherwise recognize, such as "Software Update Complete").
cat > /tmp/ae/clickonlybutton.scpt << 'EOF'
on run argv
  set procName to item 1 of argv
  tell application "System Events"
    tell process procName
      set allEls to entire contents of window 1
      set candidates to {}
      repeat with el in allEls
        set r to ""
        try
          set r to (role of el) as string
        end try
        if r is "AXButton" then
          set isEnabled to true
          try
            set isEnabled to (enabled of el)
          end try
          if isEnabled then set end of candidates to el
        end if
      end repeat
      set c to count of candidates
      if c is 1 then
        click (item 1 of candidates)
        return "clicked only button"
      end if
      return "not exactly one enabled button (n=" & c & ")"
    end tell
  end tell
end run
EOF

cat > /tmp/ae/clickanyrole.scpt << 'EOF'
on run argv
  set targetName to item 1 of argv
  set procName to item 2 of argv
  tell application "System Events"
    tell process procName
      set allEls to entire contents of window 1
      repeat with el in allEls
        set n to ""
        try
          set n to (name of el) as string
        end try
        if n is targetName then
          click el
          return "clicked any-role: " & n
        end if
      end repeat
      return "not found"
    end tell
  end tell
end run
EOF

# setcheckbox.scpt LABEL WANT PROC: sets the AXCheckBox whose name contains
# LABEL to WANT (1 or 0) by pressing it only when its value differs.
cat > /tmp/ae/setcheckbox.scpt << 'EOF'
on run argv
  set targetSubstr to item 1 of argv
  set wantVal to (item 2 of argv) as integer
  set procName to item 3 of argv
  tell application "System Events"
    tell process procName
      set allEls to entire contents of window 1
      repeat with el in allEls
        set r to ""
        set n to ""
        try
          set r to (role of el) as string
        end try
        try
          set n to (name of el) as string
        end try
        if r is "AXCheckBox" and n contains targetSubstr then
          set v to -1
          try
            set v to (value of el) as integer
          end try
          if v is not wantVal then
            click el
            return "toggled checkbox: " & n
          end if
          return "checkbox already at " & wantVal & ": " & n
        end if
      end repeat
      return "checkbox not found"
    end tell
  end tell
end run
EOF

# notice.js TITLE DETAIL SECONDS: a small floating notice on the guest screen,
# run with osascript -l JavaScript. It is a non-activating panel that ignores
# mouse events, so it never takes keyboard focus or blocks a click on the
# window beneath it. SECONDS 0 keeps it up until the process is killed.
cat > /tmp/ae/notice.js << 'EOF'
ObjC.import('Cocoa');
function run(argv) {
  var title = argv[0] || '';
  var detail = argv[1] || '';
  var secs = parseFloat(argv[2] || '0');
  $.NSApplication.sharedApplication;
  $.NSApp.setActivationPolicy($.NSApplicationActivationPolicyAccessory);
  var w = 480, h = 92;
  var sf = $.NSScreen.mainScreen.visibleFrame;
  var rect = $.NSMakeRect(sf.origin.x + (sf.size.width - w) / 2,
                          sf.origin.y + sf.size.height - h - 24, w, h);
  var win = $.NSPanel.alloc.initWithContentRectStyleMaskBackingDefer(
    rect, $.NSWindowStyleMaskBorderless | $.NSWindowStyleMaskNonactivatingPanel,
    $.NSBackingStoreBuffered, false);
  win.level = $.NSFloatingWindowLevel;
  win.hidesOnDeactivate = false;
  win.ignoresMouseEvents = true;
  win.becomesKeyOnlyIfNeeded = true;
  win.hasShadow = true;
  win.opaque = true;
  win.backgroundColor = $.NSColor.windowBackgroundColor;
  var t = $.NSTextField.alloc.initWithFrame($.NSMakeRect(18, 12, w - 36, h - 24));
  t.stringValue = title + '\n' + detail;
  t.editable = false;
  t.selectable = false;
  t.bezeled = false;
  t.drawsBackground = false;
  t.font = $.NSFont.systemFontOfSize(14);
  win.contentView.addSubview(t);
  win.orderFrontRegardless;
  if (secs > 0) {
    $.NSRunLoop.currentRunLoop.runUntilDate($.NSDate.dateWithTimeIntervalSinceNow(secs));
  } else {
    // Stops after 20 minutes even if the shell that started it is gone and
    // the EXIT trap never killed it: longer than the whole enrollment run.
    var end = Date.now() + 1200000;
    while (Date.now() < end) {
      $.NSRunLoop.currentRunLoop.runUntilDate($.NSDate.dateWithTimeIntervalSinceNow(1));
    }
  }
  win.orderOut(null);
  return 'ok';
}
EOF

# notice TITLE DETAIL [SECONDS]: replaces any notice still up. With no SECONDS
# (or 0) it returns at once and the notice stays until the next call or the
# script exits; with SECONDS it blocks for that long, so the final result is
# seen before the script returns. A failed notice never fails the run.
NOTICE_PID=""
notice() {
  [ -n "$NOTICE_PID" ] && kill "$NOTICE_PID" 2>/dev/null
  NOTICE_PID=""
  if [ "${3:-0}" = "0" ]; then
    osascript -l JavaScript /tmp/ae/notice.js "$1" "$2" 0 >/dev/null 2>&1 &
    NOTICE_PID=$!
  else
    osascript -l JavaScript /tmp/ae/notice.js "$1" "$2" "$3" >/dev/null 2>&1 || true
  fi
}
# cleanup runs on every exit path: EXIT, and the INT, TERM and HUP traps below,
# which exit through it. It is idempotent: each step clears its state as it runs.
# right_restore is looked up by name because the VO block that defines it comes
# after this point in the script.
cleanup() {
  if [ -n "${NOTICE_PID:-}" ]; then
    kill "$NOTICE_PID" 2>/dev/null
    NOTICE_PID=""
  fi
  if declare -F right_restore >/dev/null; then right_restore; fi
  # A backup taken but never relaxed (an early exit after right_backup) is not
  # needed any more, so it is removed rather than left in the root directory.
  if [ "${RIGHT_BACKED_UP:-0}" = 1 ] && [ "${RIGHT_RELAXED:-0}" = 0 ]; then
    RIGHT_BACKED_UP=0
    root rm -f "$RIGHT_BACKUP" 2>/dev/null
  fi
  # VoiceOver is stopped whenever this flow used it, even if it was already running
  # before the flow began (it launches at login on a prepared VM). Quit first, then
  # killall, then killall -9 once VO_KILL_WAIT_SECS have passed with it still there.
  if [ "${VO_USED:-0}" = 1 ]; then
    local i=0
    VO_USED=0
    with_timeout 10 osascript -e 'tell application "VoiceOver" to quit' >/dev/null 2>&1
    if pgrep -x VoiceOver >/dev/null 2>&1; then
      killall VoiceOver >/dev/null 2>&1
      while [ "$i" -lt "$VO_KILL_WAIT_SECS" ] && pgrep -x VoiceOver >/dev/null 2>&1; do
        sleep 1
        i=$((i + 1))
      done
      if pgrep -x VoiceOver >/dev/null 2>&1; then
        killall -9 VoiceOver >/dev/null 2>&1
      fi
    fi
    if pgrep -x VoiceOver >/dev/null 2>&1; then
      log "VoiceOver is still running after killall -9"
    else
      log "VoiceOver stopped"
    fi
  fi
  if [ "${VO_AUDIO_WAS_MUTED:-}" = false ]; then
    VO_AUDIO_WAS_MUTED=""
    osascript -e 'set volume without output muted' >/dev/null 2>&1
    log "sound restored after the VoiceOver run"
  fi
  return 0
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP
trap 'exit 141' PIPE

dumpproc() { osascript /tmp/ae/dumpproc.scpt "$1" 2>&1; }
frontproc() { osascript -e 'tell application "System Events" to name of first process whose frontmost is true' 2>&1; }
# frontproc_vo is the VO-mode front-app check. It asks LaunchServices, not System
# Events, so it sends no Apple event at all. lsappinfo prints the name as
# "LSDisplayName"="Finder"; the name is the text between the last two quotes.
# Output without two quotes (or none at all) gives an empty name.
frontproc_vo() {
  local info
  info=$(lsappinfo info -only name "$(lsappinfo front 2>/dev/null)" 2>/dev/null)
  case "$info" in
    *\"*\"*) info=${info%\"*}; info=${info##*\"} ;;
    *) info="" ;;
  esac
  printf '%s' "$info"
}
log() { echo "[$(date +%T)] $*" | tee -a "$LOG"; }

# ---- VO-HELPERS-BEGIN ----
# VoiceOver helpers. On the macOS 27.3 beta, System Events no longer reaches the
# Device Management pane, so the script drives System Settings through the
# VoiceOver cursor instead. Measured on a 27.3 guest: a move needs about 0.5 s
# before the text under the cursor is current (vomove.scpt waits 0.7 s);
# "move to first item" does not reposition the cursor; "move into item" on a
# button traps the cursor until "move out of item".
cat > /tmp/ae/vostate.scpt << 'EOF'
on run argv
  set cursorText to ""
  set phraseText to ""
  tell application "VoiceOver"
    try
      set cursorText to text under cursor of vo cursor
    end try
    try
      set phraseText to content of last phrase
    end try
  end tell
  if cursorText is missing value then set cursorText to ""
  if phraseText is missing value then set phraseText to ""
  return (cursorText as text) & tab & (phraseText as text)
end run
EOF

cat > /tmp/ae/vomove.scpt << 'EOF'
on run argv
  set dir to item 1 of argv
  tell application "VoiceOver"
    if dir is "left" then
      tell vo cursor to move left
    else if dir is "right" then
      tell vo cursor to move right
    else if dir is "into" then
      tell vo cursor to move into item
    else if dir is "out" then
      tell vo cursor to move out of item
    else if dir is "action" then
      tell vo cursor to perform action
    else
      error "unknown VoiceOver move: " & dir
    end if
  end tell
  delay 0.7
end run
EOF

cat > /tmp/ae/voclick.scpt << 'EOF'
on run argv
  set clickKind to item 1 of argv
  tell application "VoiceOver"
    set b to bounds of vo cursor
  end tell
  set cx to round (((item 1 of b) + (item 3 of b)) / 2)
  set cy to round (((item 2 of b) + (item 4 of b)) / 2)
  tell application "VoiceOver"
    set position of mouse cursor to {cx, cy}
  end tell
  delay 0.5
  tell application "VoiceOver"
    if clickKind is "once" then
      tell mouse cursor to click once
    else if clickKind is "twice" then
      tell mouse cursor to click twice
    else
      error "unknown VoiceOver click: " & clickKind
    end if
  end tell
end run
EOF

# with_timeout SECS CMD...: runs CMD and kills it after SECS seconds, returning
# 124 then, or CMD's own status otherwise. Pure bash, because macOS has no
# timeout(1). The watcher's output goes to /dev/null so it never holds open a
# caller's $(...) capture, and it sleeps with /bin/sleep so that a stubbed sleep
# cannot end the watch early.
with_timeout() {
  local secs=$1 dir rc pid watcher
  shift
  dir=$(mktemp -d) || return 1
  "$@" &
  pid=$!
  ( /bin/sleep "$secs"; : > "$dir/timeout"; kill "$pid" 2>/dev/null ) >/dev/null 2>&1 &
  watcher=$!
  wait "$pid" 2>/dev/null
  rc=$?
  kill "$watcher" 2>/dev/null
  wait "$watcher" 2>/dev/null
  [ -e "$dir/timeout" ] && [ "$rc" -eq 143 ] && rc=124
  rm -rf "$dir"
  return "$rc"
}

# vo_state prints "<text under cursor>TAB<last phrase>" (15 s limit). If the read
# shows the "wants access to control" prompt, it answers it first (log lines go to
# stderr, so callers capturing $(vo_state) never see them) and reads again.
vo_state() {
  local s rc
  s=$(with_timeout 15 osascript /tmp/ae/vostate.scpt 2>/dev/null); rc=$?
  if [ "${VO_PROMPT_BUSY:-0}" != 1 ] && [[ $s == *"wants access to control"* ]]; then
    vo_allow_prompt >&2
    s=$(with_timeout 15 osascript /tmp/ae/vostate.scpt 2>/dev/null); rc=$?
  fi
  printf '%s\n' "$s"
  return $rc
}
vo_text() {
  local s
  s=$(vo_state)
  printf '%s\n' "${s%%$'\t'*}"
}
vo_phrase() {
  local s
  s=$(vo_state)
  case $s in
    *$'\t'*) printf '%s\n' "${s#*$'\t'}" ;;
  esac
}

# vo_move DIR: left, right, into, out or action (20 s limit). Errors go to the log.
vo_move() { with_timeout 20 osascript /tmp/ae/vomove.scpt "$1" 2>>"$LOG"; }
vo_press() { vo_move action; }
vo_dblclick() { with_timeout 20 osascript /tmp/ae/voclick.scpt twice 2>>"$LOG"; }

# vo_wait_text PATTERN SECS: looks once a second. Returns 0 as soon as the text
# or the phrase under the cursor contains PATTERN, 1 after SECS looks.
vo_wait_text() {
  local pat=$1 secs=$2 i s
  for ((i = 0; i < secs; i++)); do
    s=$(vo_state)
    if grep -qF -- "$pat" <<< "$s"; then
      log "VoiceOver: found \"$pat\""
      return 0
    fi
    sleep 1
  done
  log "VoiceOver: \"$pat\" not found after $secs s"
  return 1
}

# vo_goto_text PATTERN MAXSTEPS: walks the VoiceOver cursor until the text or
# phrase under it contains PATTERN. Returns 0 when found, 1 after MAXSTEPS reads.
# It steps into a "scroll area" once, so its rows can be reached, and never into
# an item whose text says "button" (that traps the cursor). If two moves in a
# row leave the text unchanged, it steps out of the item and moves right. A read
# that fails or times out is not a cursor position: it counts as a step, moves
# nothing, and the walk reads again.
vo_goto_text() {
  local pat=$1 max=$2 step s text low prev="" same=0 last=""
  for ((step = 1; step <= max; step++)); do
    if ! s=$(vo_state); then
      log "VoiceOver step $step: the read failed or timed out; reading again without a move"
      continue
    fi
    text=${s%%$'\t'*}
    if grep -qF -- "$pat" <<< "$s"; then
      log "VoiceOver: reached \"$pat\" at step $step"
      return 0
    fi
    if [ "$text" = "$prev" ]; then same=$((same + 1)); else same=0; fi
    prev=$text
    low=$(printf '%s' "$text" | tr 'A-Z' 'a-z')
    if [ "$same" -ge 2 ]; then
      log "VoiceOver step $step: no change on \"$text\"; moving out, then right"
      vo_move out
      vo_move right
      same=0
      last=right
    elif [[ $low == *"scroll area"* && $low != *button* && $last != into ]]; then
      log "VoiceOver step $step: stepping into \"$text\""
      vo_move into
      last=into
    else
      log "VoiceOver step $step: moving right from \"$text\""
      vo_move right
      last=right
    fi
  done
  log "VoiceOver: \"$pat\" not reached in $max steps"
  return 1
}

# vo_allow_prompt: answers the "wants access to control VoiceOver" prompt by
# walking to "Allow default button" and pressing it. "Don't Allow" never matches.
# VO_PROMPT_BUSY keeps a prompt seen during its own walk from starting another.
vo_allow_prompt() {
  if [ "${VO_PROMPT_BUSY:-0}" = 1 ]; then return 0; fi
  VO_PROMPT_BUSY=1
  log "VoiceOver: macOS asks to let tart-guest-agent control VoiceOver; pressing Allow"
  if vo_goto_text "Allow default button" 8; then
    vo_press
    sleep 2
    log "VoiceOver: Allow pressed"
  else
    log "VoiceOver: the Allow button was not reached; not pressing"
  fi
  VO_PROMPT_BUSY=0
}

# Authorization right. On 27.3 the final install asks for the admin password in
# a system dialog that the guest cannot type into. While the install runs, the
# right behind that prompt is set to "allow", then put back exactly as it was.
# cleanup restores it on every exit path, and right_recover_stale undoes a relax
# that an earlier, interrupted run left behind. The backup sits in a root-owned
# directory, so a reboot (which empties /tmp) or a user's edit cannot lose or
# change it. Every file access runs as root (root sh -c for redirects), so the
# user never holds a write path to it.
AUTH_RIGHT=com.apple.configurationprofiles.deviceenrollment.install
RIGHT_DIR=/var/db/tart-oven
RIGHT_BACKUP=/var/db/tart-oven/right-orig.plist
RIGHT_BACKUP_SHA=""
RIGHT_BACKED_UP=0
RIGHT_RELAXED=0
RIGHT_SOURCE=""
VO_STARTED_BY_US=0
# VO_USED is set once phase2_voiceover has passed the locked-screen check, so from
# then on cleanup stops VoiceOver. VO_KILL_WAIT_SECS is how long cleanup waits for
# VoiceOver to exit after killall before it sends killall -9.
VO_USED=0
VO_KILL_WAIT_SECS=3
VO_AUDIO_WAS_MUTED=""

# sudo_prime succeeds when sudo is already allowed without a password, or primes
# the sudo ticket with VMPASS from stdin. VMPASS is never echoed or logged.
# Every sudo here is written as "sudo" with the quote right after the word:
# the app rewrites "sudo" followed by whitespace to add -S -p '' (rewriteSudoForStdin),
# and a second -S -p makes real sudo fail with a usage error.
sudo_prime() {
  if "sudo" -n true 2>/dev/null; then
    return 0
  fi
  printf '%s\n' "$VMPASS" | "sudo" -S -p '' -v 2>/dev/null
}

# root CMD...: runs CMD as root. stdin is left free for the plist redirects.
root() { sudo_prime && "sudo" -n "$@"; }

# plist_class reads a plist on stdin and prints the value of its "class" key.
plist_class() {
  awk '
    /<key>class<\/key>/ { want = 1; next }
    want && /<string>/ {
      s = $0
      sub(/.*<string>/, "", s)
      sub(/<\/string>.*/, "", s)
      print s
      exit
    }
  '
}

# plist_class reads a plist on stdin and prints the value of its "class" key.
plist_class() {
  awk '
    /<key>class<\/key>/ { want = 1; next }
    want && /<string>/ {
      s = $0
      sub(/.*<string>/, "", s)
      sub(/<\/string>.*/, "", s)
      print s
      exit
    }
  '
}

# right_current_class prints the class of the right as it is now: user, rule or nothing.
right_current_class() {
  root security authorizationdb read "$AUTH_RIGHT" 2>/dev/null | plist_class
}

# right_builtin_plist prints the built-in copy of the original right. It is what
# gets written back when no backup survives (a reboot, or a backup that changed).
right_builtin_plist() {
  cat << 'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>allow-root</key>
    <false/>
    <key>authenticate-user</key>
    <true/>
    <key>class</key>
    <string>user</string>
    <key>comment</key>
    <string>This right is used by UserManagement to ask for an admin password.</string>
    <key>group</key>
    <string>admin</string>
    <key>password-only</key>
    <true/>
    <key>session-owner</key>
    <false/>
    <key>shared</key>
    <false/>
    <key>timeout</key>
    <integer>2147483647</integer>
    <key>tries</key>
    <integer>10000</integer>
    <key>version</key>
    <integer>1</integer>
</dict>
</plist>
PLIST
}

# right_write_original writes the original right to the authorization database,
# from the backup file ($1 = backup) or the built-in copy. The backup is read
# by root, so its redirect runs as root.
right_write_original() {
  if [ "$1" = backup ]; then
    root sh -c 'security authorizationdb write "$1" < "$2"' sh "$AUTH_RIGHT" "$RIGHT_BACKUP"
  else
    right_builtin_plist | root security authorizationdb write "$AUTH_RIGHT"
  fi
}

# right_recover_stale runs before a new backup. A right that reads as user needs
# nothing, and a stale backup beside it is removed. A right that reads as anything
# else was left relaxed by an interrupted run: it is put back from the backup when
# the backup is a user right, else from the built-in copy. A right that cannot be
# read is not known to be relaxed, so nothing is claimed about it.
right_recover_stale() {
  local cls
  cls=$(right_current_class)
  if [ -z "$cls" ]; then
    log "cannot read the authorization right (no root access); skipping recovery"
    return 1
  fi
  if [ "$cls" = user ]; then
    root rm -f "$RIGHT_BACKUP" 2>/dev/null
    return 0
  fi
  log "a previous run left the authorization right relaxed (class $cls)"
  RIGHT_SOURCE=built-in
  if [ "$(root cat "$RIGHT_BACKUP" 2>/dev/null | plist_class)" = user ]; then
    RIGHT_SOURCE=backup
  fi
  log "restoring the authorization right from the $RIGHT_SOURCE copy"
  if right_write_original "$RIGHT_SOURCE" && [ "$(right_current_class)" = user ]; then
    root rm -f "$RIGHT_BACKUP" 2>/dev/null
    log "authorization right restored"
    return 0
  fi
  log "COULD NOT RESTORE the authorization right. Run as root: security authorizationdb write $AUTH_RIGHT < $RIGHT_BACKUP"
  echo "WARNING=RIGHT_NOT_RESTORED"
  return 1
}

# right_backup copies the right to RIGHT_BACKUP, in the root-owned directory. Only
# a right of class user is backed up, so the backup is always the original and
# never a relaxed copy. Its SHA-256 is kept, so right_restore can tell whether the
# file is still the one that was taken. On failure the file is deleted and the
# right must not be relaxed.
right_backup() {
  local cls=""
  if ! root install -d -m 700 -o root "$RIGHT_DIR"; then
    log "could not create $RIGHT_DIR for the authorization backup; it will not be relaxed"
    return 1
  fi
  if root sh -c 'umask 077; security authorizationdb read "$1" > "$2"' sh "$AUTH_RIGHT" "$RIGHT_BACKUP" 2>/dev/null; then
    cls=$(root cat "$RIGHT_BACKUP" 2>/dev/null | plist_class)
  fi
  if [ "$cls" != user ]; then
    root rm -f "$RIGHT_BACKUP" 2>/dev/null
    log "could not back up the authorization right (class \"${cls:-unknown}\"); it will not be relaxed"
    return 1
  fi
  RIGHT_BACKUP_SHA=$(root shasum -a 256 "$RIGHT_BACKUP" 2>/dev/null | cut -d' ' -f1)
  if [ -z "$RIGHT_BACKUP_SHA" ]; then
    root rm -f "$RIGHT_BACKUP" 2>/dev/null
    log "could not hash the authorization backup; it will not be relaxed"
    return 1
  fi
  RIGHT_BACKED_UP=1
  return 0
}

# right_relax sets the right to allow. It refuses unless right_backup succeeded.
right_relax() {
  if [ "$RIGHT_BACKED_UP" != 1 ]; then
    log "refusing to relax the authorization right without a backup"
    return 1
  fi
  # RIGHT_RELAXED is set before the write: a write that changes the right and
  # then fails must still be undone by the cleanup trap.
  RIGHT_RELAXED=1
  if root security authorizationdb write "$AUTH_RIGHT" allow; then
    log "authorization right relaxed until enrollment finishes"
    return 0
  fi
  log "could not relax the authorization right; putting the backup back"
  right_restore
  return 1
}

# right_pick_source sets RIGHT_SOURCE to backup while RIGHT_BACKUP still matches
# the hash taken when it was made, and to built-in otherwise. It sets a variable
# rather than printing, so its log lines do not end up in a command substitution.
right_pick_source() {
  RIGHT_SOURCE=built-in
  if [ -z "$RIGHT_BACKUP_SHA" ]; then
    log "no hash was kept for the authorization backup; using the built-in copy"
    return 0
  fi
  if [ "$(root shasum -a 256 "$RIGHT_BACKUP" 2>/dev/null | cut -d' ' -f1)" = "$RIGHT_BACKUP_SHA" ]; then
    RIGHT_SOURCE=backup
    return 0
  fi
  log "the authorization backup at $RIGHT_BACKUP is missing or changed since it was taken; using the built-in copy"
}

# right_restore writes the original right back and checks that the right is user
# again. It does nothing unless right_relax succeeded. On failure the backup is
# kept so the right can be restored by hand, and WARNING=RIGHT_NOT_RESTORED is
# printed so the caller can report it.
right_restore() {
  [ "$RIGHT_RELAXED" = 1 ] || return 0
  right_pick_source
  if right_write_original "$RIGHT_SOURCE" && [ "$(right_current_class)" = user ]; then
    RIGHT_RELAXED=0
    RIGHT_BACKED_UP=0
    RIGHT_BACKUP_SHA=""
    root rm -f "$RIGHT_BACKUP" 2>/dev/null
    log "authorization right restored from the $RIGHT_SOURCE copy"
    return 0
  fi
  log "COULD NOT RESTORE the authorization right. Run as root: security authorizationdb write $AUTH_RIGHT < $RIGHT_BACKUP"
  echo "WARNING=RIGHT_NOT_RESTORED"
  return 1
}
# ---- VO-HELPERS-END ----
# ---- VO-PHASE2-BEGIN ----
# phase2_voiceover installs the profile on macOS 27.3 and later, through VoiceOver.
# It returns 0 when the install was pressed or was already running, 3 when
# VoiceOver is not ready, 4 when the profile row is not found, 5 when the install
# sheet is not reached, 6 when the Install button is not reached, 7 when the
# authorization right could not be backed up or relaxed and 8 when the VM's screen
# is locked. On success it leaves the right relaxed: Phase 3 or the EXIT trap puts
# it back.
phase2_voiceover() {
  local attempt max ready=0 i m found=0 state_seen="" s t started rc
  # How long the install sheet and the unsigned-profile warning are waited for, in
  # seconds. A stalled VoiceOver call can take 45 to 70 s while a macOS dialog is up.
  local sheet_secs=${VO_SHEET_WAIT_SECS:-40} warn_secs=${VO_WARN_WAIT_SECS:-40}
  # vo_restarted is 1 once VoiceOver has been restarted after a fast failure. A run
  # restarts it at most once.
  local vo_restarted=0
  # On a slow boot the guest agent answers before the login session is up, and no
  # front app is named until it is. Wait for one first (up to 120 s, checks 2 s
  # apart). If it never comes up, carry on: the checks below report any real fault.
  if [ -z "$(frontproc_vo)" ]; then
    log "The login session is not up yet; waiting up to 120 s"
    local sess_n sess_max=${VO_SESSION_WAIT_CHECKS:-60} sess_up=0
    for ((sess_n = 1; sess_n <= sess_max; sess_n++)); do
      sleep 2
      if [ -n "$(frontproc_vo)" ]; then
        sess_up=$sess_n
        break
      fi
    done
    if [ "$sess_up" -gt 0 ]; then
      log "The login session is up after about $((sess_up * 2)) s"
    else
      log "The login session did not come up in 120 s; continuing"
    fi
  fi
  # A locked screen cannot be driven: every VoiceOver call fails, and the readiness
  # check below would blame VoiceOver. Check first, before anything is touched.
  # On a slow boot the guest agent answers before the login session is up, and the
  # lock flag can stay set for a while, so wait up to 90 s (45 checks, 2 s apart)
  # before giving up.
  if ioreg -n Root -d1 -l 2>/dev/null | grep -q '"CGSSessionScreenIsLocked"=Yes'; then
    log "The VM's screen is locked; waiting up to 90 s for the session"
    local lock_n lock_max=${VO_LOCK_WAIT_CHECKS:-45} lock_unlocked=0
    for ((lock_n = 1; lock_n <= lock_max; lock_n++)); do
      sleep 2
      if ! ioreg -n Root -d1 -l 2>/dev/null | grep -q '"CGSSessionScreenIsLocked"=Yes'; then
        lock_unlocked=$lock_n
        break
      fi
    done
    if [ "$lock_unlocked" -gt 0 ]; then
      log "The VM's screen unlocked after about $((lock_unlocked * 2)) s"
    else
      log "The VM's screen is locked, so enrollment cannot drive it."
      notice "Enrollment failed" "The VM's screen is locked. See /tmp/auto_enroll.log on the guest." 15
      return 8
    fi
  fi
  VO_USED=1
  # Mute the sound before VoiceOver starts. Only a sound that was on is muted, so
  # cleanup turns it back on only then. An unreadable state is left alone.
  VO_AUDIO_WAS_MUTED=$(osascript -e 'output muted of (get volume settings)' 2>/dev/null)
  if [ "$VO_AUDIO_WAS_MUTED" = false ]; then
    osascript -e 'set volume output muted true' >/dev/null 2>&1
    log "sound muted for the VoiceOver run"
  fi
  if pgrep -x VoiceOver >/dev/null 2>&1; then
    log "VoiceOver was already running"
  else
    VO_OFF_AGENT=${VO_OFF_AGENT:-/Library/LaunchAgents/com.tartoven.voiceover-off.plist}
    if [ -e "$VO_OFF_AGENT" ]; then
      # The login helper closes VoiceOver at login on purpose, so waiting for it to
      # start by itself would only delay the start. Start it now.
      VO_STARTED_BY_US=1
      log "VoiceOver is closed at login on this VM; starting it"
      open -a VoiceOver
      sleep 5
    else
      # VoiceOver starts at login, so it may come up by itself a moment after the
      # desktop. Wait for that first; start it only if it still is not running.
      log "VoiceOver is not running; waiting up to 20 s for it to start at login"
      local vo_n vo_max=${VO_AUTOSTART_WAIT_CHECKS:-10} vo_up=0
      for ((vo_n = 1; vo_n <= vo_max; vo_n++)); do
        sleep 2
        if pgrep -x VoiceOver >/dev/null 2>&1; then
          vo_up=1
          break
        fi
      done
      if [ "$vo_up" = 1 ]; then
        log "VoiceOver started by itself"
      else
        VO_STARTED_BY_US=1
        log "VoiceOver is not running; starting it"
        open -a VoiceOver
        sleep 5
      fi
    fi
  fi
  # On fresh clones the first call can hang 45 to 70 s while a permission prompt waits,
  # so the check is patient: VO_READY_ATTEMPTS (default 7) attempts of 20 s each.
  max=${VO_READY_ATTEMPTS:-7}
  for ((attempt = 1; attempt <= max; attempt++)); do
    started=$SECONDS
    with_timeout 20 osascript -e 'tell application "VoiceOver" to return content of last phrase' >/dev/null 2>&1
    rc=$?
    if [ "$rc" = 0 ]; then
      ready=1
      break
    fi
    log "VoiceOver did not answer (attempt $attempt of $max)"
    # A VoiceOver that started before its AppleScript setting was on answers "return
    # name" but fails every "content of" call at once (error -1728) until it is
    # restarted. A fast failure on any attempt means that, so restart once per run.
    # A timeout (124) may be a permission prompt, so it never restarts VoiceOver.
    if [ "$vo_restarted" = 0 ] && [ "$rc" != 124 ] && [ $((SECONDS - started)) -lt 3 ]; then
      vo_restarted=1
      log "VoiceOver scripting is not active; restarting VoiceOver once"
      with_timeout 10 osascript -e 'tell application "VoiceOver" to quit' >/dev/null 2>&1
      killall VoiceOver >/dev/null 2>&1
      i=0
      while [ "$i" -lt 5 ] && pgrep -x VoiceOver >/dev/null 2>&1; do
        sleep 1
        i=$((i + 1))
      done
      open -a VoiceOver
      VO_STARTED_BY_US=1
      sleep 5
    fi
    sleep 3
  done
  if [ "$ready" != 1 ]; then
    log "VoiceOver is not ready. Run Enable Auto-Enrollment Capabilities on Base VM on the base VM first."
    notice "Enrollment failed" "VoiceOver is not ready. Run Enable Auto-Enrollment Capabilities on Base VM on the base VM first." 15
    return 3
  fi

  log "Phase 2 (VoiceOver): backing up the authorization right"
  right_recover_stale
  if ! right_backup; then
    log "could not back up the authorization right: the guest password saved for this VM is needed for sudo. Enter it in Edit VM, SSH password."
    return 7
  fi

  log "Phase 2 (VoiceOver): opening the profile in System Settings"
  open "x-apple.systempreferences:$PANE_ID"
  sleep 4
  open -a "System Settings"
  open "$HOME/Desktop/mdm_enroll.mobileconfig"
  sleep 3

  # The alert does not always show. When it does, VoiceOver takes its cursor
  # within about 4 s, so 12 s is enough to wait for it.
  # The cursor can sit on the alert's heading or message instead of its OK button,
  # and a press there does nothing. So walk to "OK default button" first, and press
  # only when it is reached.
  if vo_wait_text "Profile Downloaded" 12; then
    if vo_goto_text "OK default button" 6; then
      vo_press
      sleep 2
    else
      log "the OK default button was not reached in 6 steps; not pressing"
    fi
  else
    log "no \"Profile Downloaded\" alert; continuing"
  fi

  if ! vo_goto_text "Profile not installed" 40; then
    # A late alert can hold the cursor. If it does, reach its OK button, press it
    # and walk again once.
    s=$(vo_state)
    case $s in
      *"Profile Downloaded"* | *"OK default button"*)
        log "the Profile Downloaded alert came late and holds the cursor; pressing its OK button, then walking again"
        if vo_goto_text "OK default button" 6; then
          vo_press
          sleep 2
        else
          log "the OK default button was not reached in 6 steps; not pressing"
        fi
        if ! vo_goto_text "Profile not installed" 40; then
          log "the MDM profile row was not found after the late alert was handled"
          return 4
        fi
        ;;
      *)
        log "the MDM profile row was not found"
        return 4
        ;;
    esac
  fi

  if ! right_relax; then
    log "the authorization right could not be relaxed; the install would stop at the admin password"
    return 7
  fi

  # Select the row, then double-click it. If the sheet does not show after the
  # first double-click, double-click once more before giving up.
  vo_press
  sleep 1
  vo_dblclick
  if ! vo_wait_text "Are you sure you want to install this profile" "$sheet_secs"; then
    log "the install sheet did not show after the first double-click; double-clicking once more"
    vo_dblclick
    if ! vo_wait_text "Are you sure you want to install this profile" "$sheet_secs"; then
      log "the install sheet was not reached"
      return 5
    fi
  fi
  vo_press

  # The unsigned-profile warning, or the install already running, shows within
  # warn_secs (40 s by default).
  for ((i = 0; i < warn_secs; i++)); do
    s=$(vo_state)
    if grep -qF "author of this profile is unknown" <<< "$s"; then
      state_seen=warning
      break
    fi
    if grep -qF "Installing profile" <<< "$s" || profiles status -type enrollment 2>&1 | grep -q "MDM enrollment: Yes"; then
      state_seen=installing
      break
    fi
    sleep 1
  done
  case $state_seen in
    warning)
      log "unsigned-profile warning: moving the cursor to the Install button"
      for ((m = 0; m <= 4; m++)); do
        t=$(vo_text)
        case $t in
          "Install button"*)
            found=1
            break
            ;;
        esac
        [ "$m" -lt 4 ] || break
        vo_move left
      done
      if [ "$found" != 1 ]; then
        log "the Install button was not reached"
        return 6
      fi
      vo_press
      ;;
    installing)
      log "no unsigned-profile warning: the install is already running"
      ;;
    *)
      log "neither the unsigned-profile warning nor the install showed within ${warn_secs} s; the enrollment check decides"
      ;;
  esac

  s=$(vo_state)
  if grep -qF "Password secure text field" <<< "$s"; then
    log "the admin password prompt appeared although the authorization right was relaxed; the install cannot continue"
  fi
  return 0
}
# ---- VO-PHASE2-END ----

# wait_for_real_sheet waits for the profile sheet that carries the final
# Install button, after the bootstrap step has fetched the real profile from
# the server. The Jamf Pro sheet names its "Rights"; the Jamf School sheet has
# no element with that name, so the old wait for "Rights" always ran out (2 min
# 45 s in a 2026-11-07 run) although the sheet was long ready. So it also
# accepts the sheet's shape: 1 or 2 unnamed buttons in window 1, seen twice in a
# row. In that run the bootstrap sheet had 4 unnamed buttons, the real sheet 2,
# and the main window has about 30. Unconfirmed beyond that run: that no
# transient state in between also shows 1 or 2. Gives up after SHEET_WAIT_SECS
# (about the old worst case) and returns 1; the caller then clicks Install
# anyway, as before.
wait_for_real_sheet() {
  local deadline=$((SECONDS + ${SHEET_WAIT_SECS:-150})) stable=0 state rights anon
  while [ "$SECONDS" -lt "$deadline" ]; do
    state=$(osascript /tmp/ae/sheetstate.scpt "System Settings" 2>&1)
    rights=$(printf '%s' "$state" | sed -n 's/.*rights=\([0-9]*\).*/\1/p')
    anon=$(printf '%s' "$state" | sed -n 's/.*anon=\([0-9]*\).*/\1/p')
    if [ "$rights" = "1" ]; then
      log "Real MDM profile sheet detected (Rights)"
      return 0
    fi
    if [ -n "$anon" ] && [ "$anon" -ge 1 ] && [ "$anon" -le 2 ]; then
      stable=$((stable + 1))
    else
      stable=0
    fi
    if [ "$stable" -ge 2 ]; then
      log "Real MDM profile sheet detected ($anon unnamed buttons)"
      return 0
    fi
    log "Still waiting for the real MDM profile sheet (${state:-no answer})"
    sleep 1
  done
  log "Real MDM profile sheet not detected after ${SHEET_WAIT_SECS:-150} s; trying Install anyway"
  return 1
}

# Tries a fixed list of common "move forward" / "decline this optional step"
# button labels in order, for a pane this script doesn't have specific
# handling for (new informational panes appear across macOS versions —
# "Software Update Complete" and the like — and most just need one of these
# clicked). Falls back to clickonlybutton.scpt if none of the labels match.
try_generic_continue() {
  for LABEL in "Continue" "Agree" "Not Now" "Later" "Skip" "Done" "Get Started" "OK" "Allow"; do
    RES=$(osascript /tmp/ae/clickexact.scpt "$LABEL" "Setup Assistant" 2>&1)
    case "$RES" in
      clicked*)
        log "generic fallback clicked \"$LABEL\""
        return 0
        ;;
    esac
  done
  RES=$(osascript /tmp/ae/clickonlybutton.scpt "Setup Assistant" 2>&1)
  case "$RES" in
    clicked*)
      log "generic fallback: $RES"
      return 0
      ;;
  esac
  log "generic fallback found nothing to click ($RES)"
  return 1
}

# VO_MODE is decided before Phase 1, because the front-app check depends on it.
# macOS 27.3 and later run Phase 2 through VoiceOver (phase2_voiceover). In that
# mode no step may send an Apple event to System Events, which would make macOS
# ask for consent that the base VM prep never grants. Older versions keep the
# System Events steps in the else branch of Phase 2.
VO_MODE=0
if [ "$(printf '%s\n27.3\n' "$(sw_vers -productVersion)" | sort -V | head -1)" = "27.3" ]; then VO_MODE=1; fi

# ---------- Phase 1: OOBE / Setup Assistant, if the guest is mid-first-boot ----------
# macOS only re-runs this at all when --random-serial gives the guest a
# hardware identity it has never seen (and doesn't on macOS 27+, per Apple's
# own change there) — Phase 1 exits on its very first check when Setup
# Assistant isn't running, so it costs nothing on a guest that's already
# past OOBE.
notice "Enrollment in progress" "Tart Oven is setting up this Mac. Please leave the keyboard and mouse alone."
log "Phase 1: checking for Setup Assistant OOBE"
OOBE_DONE=0
for i in $(seq 1 75); do
  if [ "$VO_MODE" = "1" ]; then FRONT=$(frontproc_vo); else FRONT=$(frontproc); fi
  if [ "$FRONT" != "Setup Assistant" ]; then
    log "Setup Assistant not frontmost (front=$FRONT) - OOBE done or not present"
    OOBE_DONE=1
    break
  fi
  # The VoiceOver path cannot click through Setup Assistant, so stop here.
  [ "$VO_MODE" = "1" ] && { log "Setup Assistant is showing; finish it before enrolling."; echo "RESULT=OOBE_TIMEOUT"; exit 2; }

  WINCOUNT=$(osascript -e 'tell application "System Events" to count windows of process "Setup Assistant"' 2>&1)
  if [ "$WINCOUNT" = "2" ]; then
    log "Two windows detected - clicking Get Started inside window 2"
    osascript -e 'tell application "System Events"
      tell process "Setup Assistant"
        set w2 to item 2 of windows
        set allEls to entire contents of w2
        repeat with el in allEls
          set n to ""
          try
            set n to (name of el) as string
          end try
          if n contains "Get Started" then
            click el
            exit repeat
          end if
        end repeat
      end tell
    end tell' >>"$LOG" 2>&1
    sleep 2
    continue
  fi

  PANE=$(dumpproc "Setup Assistant")
  if echo "$PANE" | grep -q "How Do You Connect"; then
    osascript /tmp/ae/clickexact.scpt "Continue" "Setup Assistant" >>"$LOG" 2>&1
  elif echo "$PANE" | grep -q "Are you sure you want to skip signing in"; then
    osascript /tmp/ae/clickexact.scpt "Skip" "Setup Assistant" >>"$LOG" 2>&1
  elif echo "$PANE" | grep -qE "Sign In to Your Apple Account|Sign In with Your Apple ID"; then
    osascript /tmp/ae/clickcontains.scpt "Sign-In Options" "Setup Assistant" >>"$LOG" 2>&1
    sleep 1
    osascript /tmp/ae/clickcontains.scpt "Sign in Later in Settings" "Setup Assistant" >>"$LOG" 2>&1
  elif echo "$PANE" | grep -q "Are you sure you want to continue without FileVault"; then
    osascript /tmp/ae/clickexact.scpt "Continue" "Setup Assistant" >>"$LOG" 2>&1
  elif echo "$PANE" | grep -q "Your Mac is Ready for FileVault"; then
    osascript /tmp/ae/clickexact.scpt "Not Now" "Setup Assistant" >>"$LOG" 2>&1
  elif echo "$PANE" | grep -q "Enable Ask Siri"; then
    # "Enable Ask Siri" is checked by default. Unchecking it keeps the Siri
    # setup off; Continue is enabled either way.
    osascript /tmp/ae/setcheckbox.scpt "Enable Ask Siri" 0 "Setup Assistant" >>"$LOG" 2>&1
    sleep 1
    osascript /tmp/ae/clickexact.scpt "Continue" "Setup Assistant" >>"$LOG" 2>&1
  elif echo "$PANE" | grep -q "Improve Siri & Dictation"; then
    # Continue stays disabled until one of the two radio buttons is picked.
    # Radio buttons are not AXButton, so pick "Not Now" by name, any role.
    osascript /tmp/ae/clickanyrole.scpt "Not Now" "Setup Assistant" >>"$LOG" 2>&1
    sleep 1
    osascript /tmp/ae/clickexact.scpt "Continue" "Setup Assistant" >>"$LOG" 2>&1
  elif echo "$PANE" | grep -q "Select a Siri Voice"; then
    # Continue stays disabled until a voice is chosen. "Choose For Me" picks one;
    # if that label is missing, select the first voice and continue.
    RES=$(osascript /tmp/ae/clickexact.scpt "Choose For Me" "Setup Assistant" 2>&1)
    case "$RES" in
      clicked*) ;;
      *) osascript /tmp/ae/clickanyrole.scpt "Voice 1" "Setup Assistant" >>"$LOG" 2>&1 ;;
    esac
    # Choosing a voice does not move on by itself, so press Continue after it.
    sleep 1
    osascript /tmp/ae/clickexact.scpt "Continue" "Setup Assistant" >>"$LOG" 2>&1
  else
    log "Unrecognized pane: $(echo "$PANE" | head -1 | cut -c1-80) - trying generic fallback"
    try_generic_continue
  fi
  sleep 2
done

if [ "$OOBE_DONE" != "1" ]; then
  log "FATAL: OOBE did not complete within timeout, aborting"
  notice "Enrollment failed" "Setup Assistant did not finish. See /tmp/auto_enroll.log on the guest." 15
  echo "RESULT=OOBE_TIMEOUT"
  exit 2
fi

# ---------- Phase 2: Device Management - install the profile via the "+" flow ----------
# macOS 27.3 and later run Phase 2 through VoiceOver (phase2_voiceover); older
# versions keep the System Events steps in the else branch below. VO_MODE is set
# above Phase 1.
if [ "$VO_MODE" = "1" ]; then
  notice "Enrollment in progress" "Installing the MDM profile."
  PANE_ID=com.apple.Profiles-Settings.extension
  log "Phase 2 (VoiceOver): Device Management pane $PANE_ID"
  phase2_voiceover
  P2=$?
  if [ "$P2" = 3 ]; then
    right_restore
    echo "RESULT=VO_NOT_READY"
    exit 3
  fi
  if [ "$P2" = 8 ]; then
    right_restore
    echo "RESULT=SCREEN_LOCKED"
    exit 4
  fi
  if [ "$P2" != 0 ]; then
    case "$P2" in
      4) notice "Enrollment failed" "The profile row was not found. See /tmp/auto_enroll.log on the guest." 15 ;;
      5) notice "Enrollment failed" "The install sheet did not open. See /tmp/auto_enroll.log on the guest." 15 ;;
      6) notice "Enrollment failed" "The Install button was not found. See /tmp/auto_enroll.log on the guest." 15 ;;
      7) notice "Enrollment failed" "The authorization right could not be saved. See /tmp/auto_enroll.log on the guest." 15 ;;
    esac
    right_restore
    echo "RESULT=NOT_ENROLLED"
    exit 1
  fi
else
notice "Enrollment in progress" "Installing the MDM profile."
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
fi

sleep 3

# ---------- Phase 3: poll for enrollment ----------
log "Phase 3: polling profiles status -type enrollment (up to 60s)"
for i in $(seq 1 20); do
  STATUS=$(profiles status -type enrollment 2>&1)
  if echo "$STATUS" | grep -q "MDM enrollment: Yes"; then
    log "ENROLLED: $STATUS"
    right_restore
    notice "Enrollment complete" "This Mac is enrolled in MDM." 10
    echo "RESULT=ENROLLED"
    exit 0
  fi
  sleep 3
done

log "Timed out. Final status: $(profiles status -type enrollment 2>&1)"
right_restore
# dumpproc reads the System Settings window through System Events, so VO mode skips it.
[ "$VO_MODE" = "1" ] || dumpproc "System Settings" | grep -i "fail\|expired" | tee -a "$LOG"
notice "Enrollment failed" "This Mac is not enrolled in MDM. See /tmp/auto_enroll.log on the guest." 15
echo "RESULT=NOT_ENROLLED"
exit 1
`

// runAutoEnrollTask does the full auto-enroll flow for name as its own task
// (kind "enroll"), visible and cancellable from Activity like create/clone:
// make sure the VM is running and reachable, push a fresh (unexpired)
// enrollment profile to its Desktop, run autoEnrollScript over SSH, and
// refresh the MDM column regardless of outcome. Safe to call whether the VM
// is currently stopped or already running.
func (m *Manager) runAutoEnrollTask(name, trigger, profileID string) {
	t := m.newTask("enroll", name)
	m.broadcast()
	err := m.autoEnroll(t, name, profileID)
	m.finishTask(t, err)
	m.broadcast()
	if err != nil {
		m.logln("auto-enroll %s (%s): %v", name, trigger, err)
	} else {
		m.logln("auto-enroll %s (%s): enrolled", name, trigger)
	}
}

// autoEnroll enrolls name. With profileID, that Jamf server profile is always
// pushed to the guest (so a template with no profile, cloned several times, can
// enroll each clone into a different MDM). Without one it reuses whatever
// profile is already on the guest's Desktop.
func (m *Manager) autoEnroll(t *Task, name, profileID string) error {
	m.mu.Lock()
	vm := m.vms[name]
	state := ""
	if vm != nil {
		state = vm.State
	}
	m.mu.Unlock()
	if vm == nil {
		return fmt.Errorf("VM %q not found", name)
	}
	// One dismissal for the whole run, however many boot settle waits showed the
	// countdown popup. Dismissing once per wait would run up to three pkill calls.
	settleShown := false
	defer func() {
		if settleShown {
			m.dismissSettleNotice(name)
		}
	}()

	if state != "running" {
		m.appendTaskOutput(t, "VM is stopped — starting it first\n")
		m.doRun(name, "auto-enroll", runOptions{})
		if !m.waitForState(t.ctx, name, "running", 3*time.Minute) {
			return fmt.Errorf("VM did not reach running state")
		}
	}

	m.appendTaskOutput(t, "Waiting for the guest to accept commands\n")
	if !m.waitForGuestReady(t.ctx, name, 2*time.Minute) {
		return fmt.Errorf("the guest never accepted commands over the guest agent or SSH")
	}
	// Before the profile push too, so the push is also after the boot settle.
	if m.waitBootSettle(t, name) {
		settleShown = true
	}
	if err := t.ctx.Err(); err != nil {
		return err
	}

	// An explicitly chosen Jamf server profile is always pushed, replacing any
	// profile already on the Desktop. Without one, reuse whatever is there
	// rather than overwriting it: copyMDMProfileToVM with no profileID falls back
	// to whichever Jamf Server Profile is first in Config.JamfProfiles, which
	// silently discards a profile the user deployed by hand for a specific
	// server (e.g. from the golden VM this was cloned from) in favor of
	// whatever happens to be first in the list.
	if profileID != "" {
		m.mu.Lock()
		p, _ := jamfProfileByID(m.cfg, profileID)
		m.mu.Unlock()
		label := p.Name
		if label == "" {
			label = p.BaseURL
		}
		m.appendTaskOutput(t, fmt.Sprintf("Pushing the enrollment profile for %q\n", label))
		if _, _, err := m.copyMDMProfileToVM(t.ctx, name, profileID, "", ""); err != nil {
			return fmt.Errorf("could not push enrollment profile: %v", err)
		}
	} else {
		m.mu.Lock()
		recorded := vm.EnrollIdentitySHA256
		m.mu.Unlock()
		probe := m.execInGuest(t.ctx, name, desktopProfileProbe, "")
		reuse, foreign := false, false
		if probe.Error == "" && probe.ExitCode == 0 {
			reuse, foreign = desktopProfileDecision(probe.Stdout, recorded)
		}
		switch {
		case reuse:
			m.appendTaskOutput(t, "Reusing the enrollment profile already on the guest Desktop\n")
		case foreign:
			// Not replaced silently: it may be a profile the user placed on purpose,
			// and pushing the first configured server's profile instead could enrol
			// the VM into a different MDM than the one intended.
			return errors.New("the profile on the guest Desktop is signed or carries a device identity, and Tart Oven did not put it on this VM. " +
				"Reusing it could give several VMs one identity (a Jamf School profile copied to a base VM and cloned). " +
				"Choose a Jamf server profile for auto-enroll (Edit VM) so each VM gets its own profile")
		default:
			m.appendTaskOutput(t, "No enrollment profile found on the guest Desktop, pushing a fresh one\n")
			if _, _, err := m.copyMDMProfileToVM(t.ctx, name, "", "", ""); err != nil {
				return fmt.Errorf("could not push enrollment profile: %v", err)
			}
		}
	}

	m.mu.Lock()
	cfg := m.cfg
	vmCopy := *vm
	m.mu.Unlock()
	_, password := effectiveSSHCredentials(cfg, &vmCopy)

	m.appendTaskOutput(t, "Running the enrollment script (OOBE skip if needed, then Install/Enroll)\n")
	res := m.execInGuest(t.ctx, name, autoEnrollScript, password)
	m.appendTaskOutput(t, res.Stdout)
	if res.Stderr != "" {
		m.appendTaskOutput(t, res.Stderr)
	}

	// A fresh clone can answer "not ready" before its guest session is up, and
	// under load VoiceOver can stall so a sheet is missed. A failed run leaves the
	// guest in a bad UI state (dialogs, System Settings, VoiceOver cycles), and
	// retries in the same boot kept failing. So each retry restarts the VM for a
	// clean session. The profile is already on the Desktop and survives the
	// restart, so it is not pushed again. The last run's result decides the
	// outcome from here on.
	runs := 1
	restartFailure := ""
	for enrollRetryable(res.Stdout) && t.ctx.Err() == nil && runs < enrollMaxRuns {
		m.appendTaskOutput(t, fmt.Sprintf("The enrollment did not complete (see above); restarting the VM for a clean session (run %d of %d next)\n",
			runs+1, enrollMaxRuns))
		if reason := m.restartForEnrollRetry(t, name); reason != "" {
			restartFailure = reason
			break
		}
		if m.waitBootSettle(t, name) {
			settleShown = true
		}
		if t.ctx.Err() != nil {
			break
		}
		res = m.execInGuest(t.ctx, name, autoEnrollScript, password)
		runs++
		m.appendTaskOutput(t, res.Stdout)
		if res.Stderr != "" {
			m.appendTaskOutput(t, res.Stderr)
		}
	}

	m.refreshMDMStatus(name)
	m.broadcast()

	if strings.Contains(res.Stdout, "RESULT=ENROLLED") {
		// Set MDMEnrolled before the restore check below: the enrollment is real
		// even when the authorization right could not be put back.
		// Belt-and-suspenders alongside refreshMDMStatus's own guest probe
		// above: set this directly from the script's own success signal so
		// doRun's "skip if vm.MDMEnrolled" guard (the thing that stops this
		// from re-running on every later boot) doesn't depend on a second,
		// separate probe succeeding right after the first one already did.
		m.mu.Lock()
		if vm := m.vms[name]; vm != nil {
			vm.MDMEnrolled = true
		}
		m.save()
		m.mu.Unlock()
		m.broadcast()
	}
	if restartFailure != "" {
		// The last run's result would hide that the retry never started.
		return enrollRestartError(restartFailure)
	}
	return enrollResultError(res.Stdout, res.Error)
}

// enrollMaxRuns caps the enrollment script runs for one auto enroll, the first
// run included.
const enrollMaxRuns = 3

// enrollBootSettle is how long a VM is left alone after it starts, before
// enrollment touches it. macOS dialogs stall VoiceOver in the first minute of a
// fresh session. Measured: 12 of 12 clones enrolled on the first run when
// enrollment started 90 s after boot, against 9 of 12 without the wait.
const enrollBootSettle = 90 * time.Second

// settleRemaining returns how much of settle is still left, counting from
// startedAt. It is 0 when startedAt is zero (unknown), when startedAt is in the
// future (treated as unknown), or when settle has already passed. Otherwise it
// is between 0 and settle.
func settleRemaining(startedAt, now time.Time, settle time.Duration) time.Duration {
	if settle <= 0 || startedAt.IsZero() {
		return 0
	}
	elapsed := now.Sub(startedAt)
	if elapsed < 0 || elapsed >= settle {
		return 0
	}
	return settle - elapsed
}

// waitBootSettle waits until the VM named name has been up for enrollBootSettle,
// measured from its StartedAt. It does nothing when the VM started long ago, so a
// VM that was already running is not delayed. While it waits, the guest shows a
// countdown popup (settle_notice.go). It returns true when it showed one, so the
// caller knows to dismiss it. The caller checks t.ctx.Err() afterwards.
func (m *Manager) waitBootSettle(t *Task, name string) bool {
	m.mu.Lock()
	var startedAt time.Time
	if vm := m.vms[name]; vm != nil {
		startedAt = vm.StartedAt
	}
	m.mu.Unlock()
	left := settleRemaining(startedAt, time.Now(), enrollBootSettle)
	if left <= 0 {
		return false
	}
	secs := int((left + time.Second - 1) / time.Second) // round up, so it never reads 0 s
	m.appendTaskOutput(t, fmt.Sprintf("Letting the VM settle for %d s after boot (macOS dialogs slow the first minute of a fresh session)\n", secs))
	m.showSettleNotice(t.ctx, name, secs)
	select {
	case <-t.ctx.Done():
	case <-time.After(left):
	}
	return true
}

// enrollRetryable reports whether a failed enrollment run is worth another
// run. The "not ready yet" codes qualify, and so does NOT_ENROLLED, where the
// install sheet or the unsigned warning was missed (VoiceOver stalled under
// load). A run that enrolled, or that may have left the authorization right
// relaxed, is never retried.
func enrollRetryable(stdout string) bool {
	if strings.Contains(stdout, "RESULT=ENROLLED") ||
		strings.Contains(stdout, "WARNING=RIGHT_NOT_RESTORED") {
		return false
	}
	return strings.Contains(stdout, "RESULT=VO_NOT_READY") ||
		strings.Contains(stdout, "RESULT=SCREEN_LOCKED") ||
		strings.Contains(stdout, "RESULT=NOT_ENROLLED")
}

// restartForEnrollRetry restarts the VM for another enrollment run. It keeps the
// current run's settings (headless, "Run with arguments") as /api/restart does.
// It returns "" once the VM has started again and the guest answers, or the
// reason it did not. The reason is also written to the task log, with "it was
// left stopped" when the VM is not running at that point.
func (m *Manager) restartForEnrollRetry(t *Task, name string) string {
	m.mu.Lock()
	var prevStart time.Time
	opts := runOptions{}
	if vm := m.vms[name]; vm != nil {
		prevStart = vm.StartedAt
		opts = runOptions{Headless: vm.Headless, Override: vm.RunOverride}
	}
	busy := m.busy[name]
	m.mu.Unlock()

	notRestarted := func(reason string) string {
		m.mu.Lock()
		running := false
		if vm := m.vms[name]; vm != nil {
			running = vm.State == "running" || vm.State == "starting"
		}
		m.mu.Unlock()
		line := "The VM could not be restarted for a retry: " + reason
		if !running {
			line += "; it was left stopped"
		}
		m.appendTaskOutput(t, line+"\n")
		return reason
	}

	// doStop and doRun return without doing anything while the VM is busy, so
	// that case is checked here rather than trusted to the wait below.
	if busy {
		return notRestarted("the VM was busy")
	}
	m.doStop(name)
	if t.ctx.Err() != nil {
		return notRestarted("the task was cancelled")
	}
	m.mu.Lock()
	busy = m.busy[name]
	m.mu.Unlock()
	if busy {
		return notRestarted("the VM was busy")
	}
	m.doRun(name, "auto-enroll", opts)
	if t.ctx.Err() != nil {
		return notRestarted("the task was cancelled")
	}
	if !m.waitForState(t.ctx, name, "running", 3*time.Minute) {
		if t.ctx.Err() != nil {
			return notRestarted("the task was cancelled")
		}
		return notRestarted("the VM did not start again")
	}
	// A running VM from before the stop also passes waitForState, so the start
	// time must have moved on.
	m.mu.Lock()
	var curStart time.Time
	if vm := m.vms[name]; vm != nil {
		curStart = vm.StartedAt
	}
	m.mu.Unlock()
	if !restartedSince(prevStart, curStart) {
		return notRestarted("the VM did not start again")
	}
	if !m.waitForGuestReady(t.ctx, name, 2*time.Minute) {
		if t.ctx.Err() != nil {
			return notRestarted("the task was cancelled")
		}
		return notRestarted("the guest did not answer after the restart")
	}
	return ""
}

// restartedSince reports whether a VM whose StartedAt was prev has started
// again, so cur must be a real start time and newer than prev. A zero prev means
// no earlier start was known, so any real start counts.
func restartedSince(prev, cur time.Time) bool {
	if cur.IsZero() {
		return false
	}
	if prev.IsZero() {
		return true
	}
	return cur.After(prev)
}

// enrollRestartError is returned when enrollment did not complete and the retry
// could not restart the VM. It replaces the previous run's result error, so the
// reason is the part that matters. reason is a short plain phrase.
func enrollRestartError(reason string) error {
	return errors.New("enrollment did not complete, and the VM could not be restarted for another try: " + reason)
}

// enrollResultError turns the enrollment script's output into the error
// autoEnroll returns. It returns nil only for RESULT=ENROLLED. The RESULT codes
// come before execError: the script exits non-zero with a RESULT line, and the
// specific message is the useful one.
func enrollResultError(stdout string, execError string) error {
	if strings.Contains(stdout, "WARNING=RIGHT_NOT_RESTORED") {
		// The script left the authorization right relaxed. Say so even when
		// enrollment succeeded, with the command that puts it back by hand.
		const fix = "restore it on the guest as root: security authorizationdb write com.apple.configurationprofiles.deviceenrollment.install < /var/db/tart-oven/right-orig.plist"
		if strings.Contains(stdout, "RESULT=ENROLLED") {
			return errors.New("enrolled, but the authorization right com.apple.configurationprofiles.deviceenrollment.install could not be restored; " + fix)
		}
		return errors.New("the enrollment did not complete, and the authorization right com.apple.configurationprofiles.deviceenrollment.install could not be restored; " + fix)
	}
	switch {
	case strings.Contains(stdout, "RESULT=ENROLLED"):
		return nil
	case strings.Contains(stdout, "RESULT=VO_NOT_READY"):
		return errors.New("this base VM is not set up for auto enroll with VoiceOver: open VM Management, Prepare VM for Jamf, and run Enable Auto-Enrollment Capabilities on Base VM on the base VM first")
	case strings.Contains(stdout, "RESULT=SCREEN_LOCKED"):
		return errors.New("the VM's screen is locked, so enrollment cannot drive it. Unlock the VM (for example from Screen Sharing or its window) and run Auto Enroll again. A VM that starts with nobody at the screen can lock right after autologin")
	case strings.Contains(stdout, "RESULT=OOBE_TIMEOUT"):
		return errors.New("Setup Assistant did not finish in time")
	case execError != "":
		return fmt.Errorf("enrollment script failed: %s", execError)
	}
	return errors.New("enrollment did not complete — see the task log")
}

// waitForState polls until the VM reaches want or the deadline/ctx expires.
func (m *Manager) waitForState(ctx context.Context, name, want string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return false
		}
		m.mu.Lock()
		vm := m.vms[name]
		state := ""
		if vm != nil {
			state = vm.State
		}
		m.mu.Unlock()
		if state == want {
			return true
		}
		if state == "stopped" && want == "running" {
			// boot failed and doRun already reset it to stopped
			return false
		}
		time.Sleep(2 * time.Second)
	}
	return false
}

// waitForGuestReady polls a trivial guest command (guest agent or SSH, see
// execInGuest) until it succeeds, so the enrollment script never races a VM that
// has an IP but hasn't finished booting.
func (m *Manager) waitForGuestReady(ctx context.Context, name string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return false
		}
		res := m.execInGuest(ctx, name, "echo ok", "")
		if res.Error == "" && res.ExitCode == 0 {
			return true
		}
		time.Sleep(3 * time.Second)
	}
	return false
}

// jamfProfileByID finds a configured Jamf server profile.
func jamfProfileByID(cfg Config, id string) (JamfProfile, bool) {
	for _, p := range cfg.JamfProfiles {
		if p.ID == id {
			return p, true
		}
	}
	return JamfProfile{}, false
}

// applyAutoEnrollChoice applies an Edit VM auto-enroll selection. profile, when
// present, is the Jamf server profile to enroll into at the next boot, and ""
// turns auto-enroll off; enabled is the older on/off flag (kept for API
// callers). Must be called under m.mu.
func applyAutoEnrollChoice(vm *VM, cfg Config, enabled *bool, profile *string) error {
	if enabled != nil {
		vm.AutoEnroll = *enabled
		if !*enabled {
			vm.AutoEnrollProfile = ""
		}
	}
	if profile == nil {
		return nil
	}
	id := strings.TrimSpace(*profile)
	if id == "" {
		vm.AutoEnroll = false
		vm.AutoEnrollProfile = ""
		return nil
	}
	if _, ok := jamfProfileByID(cfg, id); !ok {
		return fmt.Errorf("unknown Jamf server profile")
	}
	vm.AutoEnroll = true
	vm.AutoEnrollProfile = id
	return nil
}
