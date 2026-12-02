package server

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// voiceOverLoginLabel is the LaunchAgent that closes VoiceOver shortly after
// each login on a base VM. macOS 27.3 starts VoiceOver at every login, and no
// scriptable switch keeps it off, so the agent closes it instead. The
// enrollment script starts VoiceOver itself when it needs it.
const voiceOverLoginLabel = "com.tartoven.voiceover-off"

// voiceOverLoginRootSetup is the root handling of the login script. It
// sets NEEDSUDO, reads the guest password only when root is needed, and defines
// as_root. The root calls are written with the word quoted ("sudo" followed by
// a quote, not a space), the same way as autoEnrollScript, because the app
// rewrites every bare sudo word to add -S -p (sudoPattern).
const voiceOverLoginRootSetup = `NEEDSUDO=0
if [ "${TO_FORCE_SUDO:-0}" = 1 ] || [ ! -w "$AGENT_DIR" ]; then
  NEEDSUDO=1
fi
VMPASS=""
if [ "$NEEDSUDO" = 1 ]; then
  IFS= read -r VMPASS
fi

# sudo_prime succeeds when root needs no password, or primes the ticket with
# VMPASS. VMPASS is never echoed or logged.
sudo_prime() {
  if "sudo" -n true 2>/dev/null; then
    return 0
  fi
  printf '%s\n' "$VMPASS" | "sudo" -S -p '' -v 2>/dev/null
}

# as_root CMD...: runs CMD as root when NEEDSUDO=1, otherwise as the current user.
as_root() {
  if [ "$NEEDSUDO" = 1 ]; then
    sudo_prime && "sudo" -n "$@"
  else
    "$@"
  fi
}
`

// voiceOverLoginOffScript installs the LaunchAgent. The script neither starts
// nor stops VoiceOver and never calls launchctl. It uses no AppleEvents and no
// osascript, so the agent cannot trigger a permission prompt.
//
// Inputs from the environment: TO_AGENT_DIR (default /Library/LaunchAgents) and
// TO_FORCE_SUDO (1 makes the script use root even when the directory is
// writable; a test hook). Root is needed when the directory is not writable. Then
// the Go caller puts the guest password on the first line of stdin, and the script
// reads that line and nothing else (see voiceOverLoginRootSetup).
const voiceOverLoginOffScript = `set -u
AGENT_DIR="${TO_AGENT_DIR:-/Library/LaunchAgents}"
PLIST="$AGENT_DIR/@LABEL@.plist"
` + voiceOverLoginRootSetup + `
fail() {
  echo "$1"
  echo "RESULT=VO_LOGIN_FAILED"
  exit 1
}

TMP="$(mktemp "${TMPDIR:-/tmp}/tartoven-vo-login.XXXXXX")" || fail "could not create a temp file"
trap 'rm -f "$TMP"' EXIT

cat > "$TMP" <<'PL' || fail "could not write the plist to a temp file"
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>@LABEL@</string>
	<key>ProgramArguments</key>
	<array>
		<string>/bin/sh</string>
		<string>-c</string>
		<string>i=0; while [ $i -lt 45 ]; do if /usr/bin/pgrep -x VoiceOver >/dev/null; then /usr/bin/killall VoiceOver; /bin/sleep 3; /usr/bin/pgrep -x VoiceOver >/dev/null || break; fi; /bin/sleep 1; i=$((i+1)); done</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>LimitLoadToSessionType</key>
	<string>Aqua</string>
</dict>
</plist>
PL

as_root cp "$TMP" "$PLIST" || fail "could not install $PLIST"
if [ "$NEEDSUDO" = 1 ]; then
  as_root chown root:wheel "$PLIST" || fail "could not set the owner of $PLIST"
fi
as_root chmod 644 "$PLIST" || fail "could not set the mode of $PLIST"
if command -v plutil >/dev/null 2>&1; then
  if ! plutil -lint "$PLIST" >/dev/null 2>&1; then
    as_root rm -f "$PLIST"
    fail "plutil -lint rejected $PLIST"
  fi
fi
echo "installed $PLIST"
echo "RESULT=VO_LOGIN_OFF"
`

// voiceOverLoginScript returns the bash script that installs the LaunchAgent
// that keeps VoiceOver closed at login. It prints RESULT=VO_LOGIN_OFF on
// success, and RESULT=VO_LOGIN_FAILED with exit 1 otherwise.
func voiceOverLoginScript() string {
	return strings.ReplaceAll(voiceOverLoginOffScript, "@LABEL@", voiceOverLoginLabel)
}

// voiceOverLoginResultError returns nil when the script output reports success
// (RESULT=VO_LOGIN_OFF). Otherwise it returns an error that quotes the output's
// last non-empty line.
func voiceOverLoginResultError(stdout string) error {
	if strings.Contains(stdout, "RESULT=VO_LOGIN_OFF") {
		return nil
	}
	last := ""
	for _, line := range strings.Split(stdout, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			last = t
		}
	}
	if last == "" {
		return fmt.Errorf("the VoiceOver login script printed no output")
	}
	return fmt.Errorf("the VoiceOver login script did not complete: %s", last)
}

// voiceOverLoginOffMessage tells the operator what turning VoiceOver off at login
// means. The prep task appends a longer version of it.
const voiceOverLoginOffMessage = "VoiceOver will be closed at login on this VM and on VMs cloned from it"

// setVoiceOverAtLogin runs voiceOverLoginScript on a running VM and returns its
// output. It installs the LaunchAgent that closes VoiceOver after each login.
// The guest password goes in on stdin, the same way autoEnroll passes it. The
// script reads it only when it needs root.
func (m *Manager) setVoiceOverAtLogin(ctx context.Context, name string) (string, error) {
	m.mu.Lock()
	cfg := m.cfg
	var vmCopy VM
	if vm := m.vms[name]; vm != nil {
		vmCopy = *vm
	}
	m.mu.Unlock()
	_, password := effectiveSSHCredentials(cfg, &vmCopy)

	res := m.execInGuest(ctx, name, voiceOverLoginScript(), password)
	if res.Error != "" {
		return res.Stdout, errors.New(res.Error)
	}
	return res.Stdout, voiceOverLoginResultError(res.Stdout)
}

// ensureNewline ends s with a newline when it has content and lacks one, so a
// line appended after it starts on its own line.
func ensureNewline(s string) string {
	if s != "" && !strings.HasSuffix(s, "\n") {
		return s + "\n"
	}
	return s
}
