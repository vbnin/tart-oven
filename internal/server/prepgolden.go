package server

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// enrollReadiness is the compatibility snapshot shown next to the Target VM
// dropdown in "Enable Auto-Enrollment Capabilities on Base VM": each field is
// "unknown" | a positive state | a negative state, never inferred from
// silence — a probe that errors or times out reports unknown, not "disabled"/
// "not_granted", since those would misleadingly assert a VM is incompatible
// when the real answer is just "couldn't check right now".
type enrollReadiness struct {
	Autologin string `json:"autologin"` // enabled | disabled | unknown

	// Accessibility is granted | not_granted | unknown. Before macOS 27.3 it asks
	// System Events whether System Settings can be scripted. On 27.3 and later
	// System Events cannot reach the Device Management pane, so the probe would
	// hang there. Instead it reports whether VoiceOver may be controlled by
	// AppleScript (the gate file). The Automation allow for VoiceOver is only
	// verified by the prep script, because checking it would start VoiceOver.
	Accessibility string `json:"accessibility"`
	Profile       string `json:"profile"` // present | absent | unknown

	// Language is the guest's first preferred language: english (any region),
	// other, or unknown. The auto-enroll script finds buttons by their English
	// names, so any other language makes it fail. LanguageCode is what the guest
	// reported (for example en-GB or fr-FR), for the UI.
	Language     string `json:"language"`
	LanguageCode string `json:"languageCode,omitempty"`
}

// firstPreferredLanguage reads the first entry of `defaults read -g
// AppleLanguages`, which prints a plist array such as
//
//	(
//	    "en-GB",
//	    fr
//	)
//
// and returns it without quotes ("" when there is none).
func firstPreferredLanguage(output string) string {
	for _, line := range strings.Split(output, "\n") {
		v := strings.Trim(strings.TrimSpace(line), `",`)
		v = strings.TrimSpace(v)
		if v == "" || v == "(" || v == ")" {
			continue
		}
		return v
	}
	return ""
}

// isEnglishLanguage reports whether a language code is English, in any region
// or script: en, en-US, en-GB, en_AU, en-Latn-GB...
func isEnglishLanguage(code string) bool {
	c := strings.ToLower(code)
	return c == "en" || strings.HasPrefix(c, "en-") || strings.HasPrefix(c, "en_")
}

// isMacOS273OrLater reports whether a `sw_vers -productVersion` answer is macOS
// 27.3 or later. Components are compared as numbers, so 27.10 is later than
// 27.3. Anything that is not a dotted list of numbers (including "") is false.
func isMacOS273OrLater(v string) bool {
	parts := strings.Split(strings.TrimSpace(v), ".")
	want := []int{27, 3}
	for i := 0; i < len(parts) || i < len(want); i++ {
		got := 0
		if i < len(parts) {
			n, err := strconv.Atoi(parts[i])
			if err != nil || n < 0 {
				return false
			}
			got = n
		}
		w := 0
		if i < len(want) {
			w = want[i]
		}
		if got != w {
			return got > w
		}
	}
	return true
}

// checkEnrollReadiness runs four quick, read-only guest probes, each with
// its own bounded timeout.
//
// They go through execInGuest, so they use the guest agent when it answers and
// SSH otherwise, and they report on the same transport prepGoldenImageScript and
// autoEnrollScript run over: the Automation and Accessibility grants belong to
// the process that runs osascript (SSH's "sshd-keygen-wrapper", or the guest
// agent), so a probe over a different transport would answer for the wrong one.
//
// A guest without the agent makes `tart exec` wait out its own ~30s connection
// timeout before execInGuest falls back to SSH, and execViaAgent reports our
// shorter probe deadline as "the agent handled this call", which would leave
// every probe at "unknown". So the agent is probed once up front (without our
// deadline) when it has not been checked since boot; after that execInGuest
// knows which transport to use and answers within the probe timeout.
func (m *Manager) checkEnrollReadiness(parent context.Context, name string) enrollReadiness {
	r := enrollReadiness{Autologin: "unknown", Accessibility: "unknown", Profile: "unknown", Language: "unknown"}

	m.mu.Lock()
	vm := m.vms[name]
	running := vm != nil && vm.State == "running"
	m.mu.Unlock()
	if !running {
		return r
	}

	// Bounds the one scenario that genuinely needs a ceiling: Automation
	// never having been decided for this VM, which blocks the Accessibility
	// probe until a human answers the prompt it triggers — fine for
	// prepGoldenImageScript (someone is watching Screen Sharing when that
	// script runs), wrong for a dropdown-selection-triggered check that could
	// otherwise hang indefinitely if nobody's looking at the VM's screen
	// right now. The other two probes never block on anything, so this same
	// bound is just a generous ceiling for them, not a real constraint.
	const probeTimeout = 15 * time.Second

	m.guestAgentAvailable(name) // settles which transport execInGuest will use

	autologinCtx, cancel := context.WithTimeout(parent, probeTimeout)
	res := m.execInGuest(autologinCtx, name, "defaults read /Library/Preferences/com.apple.loginwindow autoLoginUser 2>/dev/null", "")
	cancel()
	if res.Error == "" {
		if res.ExitCode == 0 && strings.TrimSpace(res.Stdout) != "" {
			r.Autologin = "enabled"
		} else {
			r.Autologin = "disabled"
		}
	}

	versionCtx, cancel := context.WithTimeout(parent, probeTimeout)
	res = m.execInGuest(versionCtx, name, "sw_vers -productVersion", "")
	cancel()
	is273 := res.Error == "" && res.ExitCode == 0 && isMacOS273OrLater(res.Stdout)

	accessibilityCtx, cancel := context.WithTimeout(parent, probeTimeout)
	if is273 {
		// System Events cannot reach System Settings on 27.3, so ask for the
		// VoiceOver gate file instead.
		res = m.execInGuest(accessibilityCtx, name, `test -f /private/var/db/Accessibility/.VoiceOverAppleScriptEnabled && echo yes || echo no`, "")
		cancel()
		if res.Error == "" && res.ExitCode == 0 {
			switch strings.TrimSpace(res.Stdout) {
			case "yes":
				r.Accessibility = "granted"
			case "no":
				r.Accessibility = "not_granted"
			}
		}
	} else {
		res = m.execInGuest(accessibilityCtx, name, `osascript -e 'tell application "System Events" to get name of every window of process "System Settings"'`, "")
		cancel()
		if res.Error == "" {
			if res.ExitCode == 0 {
				r.Accessibility = "granted"
			} else {
				r.Accessibility = "not_granted"
			}
		}
	}

	// The language of the account the script runs as (execInGuest runs commands
	// as the VM's user), which is what System Settings shows its buttons in.
	languageCtx, cancel := context.WithTimeout(parent, probeTimeout)
	res = m.execInGuest(languageCtx, name, "defaults read -g AppleLanguages 2>/dev/null", "")
	cancel()
	if res.Error == "" && res.ExitCode == 0 {
		if code := firstPreferredLanguage(res.Stdout); code != "" {
			r.LanguageCode = code
			if isEnglishLanguage(code) {
				r.Language = "english"
			} else {
				r.Language = "other"
			}
		}
	}

	profileCtx, cancel := context.WithTimeout(parent, probeTimeout)
	res = m.execInGuest(profileCtx, name, `test -f "$HOME/Desktop/mdm_enroll.mobileconfig" && echo yes || echo no`, "")
	cancel()
	if res.Error == "" && res.ExitCode == 0 {
		switch strings.TrimSpace(res.Stdout) {
		case "yes":
			r.Profile = "present"
		case "no":
			r.Profile = "absent"
		}
	}

	return r
}

// prepGoldenImageScript primes a base VM's TCC state so autoEnrollScript can
// later drive it without any human interaction. It cannot fully script this —
// see the two dead ends noted in autoenroll.go's doc comment (TCC.db writes,
// PPPC via `profiles install`) — so it does the one thing that *is*
// scriptable (opening the right System Settings pane and triggering the
// Automation prompt on cue) and then polls, giving the operator, watching
// over Screen Sharing, time to click Allow and flip the Accessibility toggle.
//
// The polling loop doubles as the verification step: the same probe command
// blocks on the pending Automation decision the first time (so it naturally
// waits out however long the operator takes to click Allow), then fails fast
// with -1728 until Accessibility is also enabled, then succeeds — one loop
// handles both grants with no special-casing.
const prepGoldenImageScript = `#!/bin/bash
set -u
LOG=${PREP_GOLDEN_LOG:-/tmp/prep_golden_image.log}
echo "=== prep golden image $(date) ===" > "$LOG"
log() { echo "[$(date +%T)] $*" | tee -a "$LOG"; }

AUTOLOGIN=$(defaults read /Library/Preferences/com.apple.loginwindow autoLoginUser 2>/dev/null || echo "")
if [ -z "$AUTOLOGIN" ]; then
  log "WARNING: autoLoginUser is not set. Enable autologin via System Settings > Users & Groups > Login Options first — without it there's no GUI session for the enrollment script to drive."
else
  log "autologin is set for $AUTOLOGIN"
fi

MACOS_VER=$(sw_vers -productVersion)
if [ "$(printf '%s\n27.3\n' "$MACOS_VER" | sort -V | head -1)" = "27.3" ]; then
  log "macOS $MACOS_VER: using the VoiceOver setup flow"
  GATE_FILE=${PREP_GATE_FILE:-/private/var/db/Accessibility/.VoiceOverAppleScriptEnabled}
  STEP1_TIMEOUT=${PREP_STEP1_TIMEOUT:-600}
  STEP2_TIMEOUT=${PREP_STEP2_TIMEOUT:-600}
  STEP3_TIMEOUT=${PREP_STEP3_TIMEOUT:-600}
  POLL1=${PREP_POLL1:-3}
  POLL2=${PREP_POLL2:-5}
  CHECK_TIMEOUT=${PREP_CHECK_TIMEOUT:-10}
  VERIFY_TIMEOUT=${PREP_VERIFY_TIMEOUT:-15}
  POPUP_PID=""
  # ask_step writes the popup's reply here. finish_prep removes it.
  POPUP_ANSWER="$LOG.answer"
  # VO_STARTED_BY_PREP and VOU_STARTED_BY_PREP are 1 only when the script opened
  # that app while it was not running, so finish_prep quits only what it started.
  VO_STARTED_BY_PREP=0
  VOU_STARTED_BY_PREP=0
  # The VM's sound is muted while VoiceOver runs. "untouched" means it was never
  # changed, so restore_audio leaves it alone. restore_audio runs on every exit
  # of this branch (success, timeouts, signals), through finish_prep.
  AUDIO_WAS_MUTED=untouched
  restore_audio() {
    if [ "$AUDIO_WAS_MUTED" = false ]; then
      osascript -e 'set volume without output muted' >/dev/null 2>&1
      AUDIO_WAS_MUTED=untouched
      log "VM sound restored (it was not muted before the setup)"
    fi
  }

  # show_step "Step N of 3" "message": one popup on the VM. close_step removes it.
  show_step() {
    close_step
    osascript -e "display dialog \"$2\" with title \"Tart Oven - base VM setup ($1)\" buttons {\"OK\"} default button 1 giving up after 1800" >/dev/null 2>&1 &
    POPUP_PID=$!
  }
  close_step() {
    if [ -n "$POPUP_PID" ]; then
      kill -9 "$POPUP_PID" 2>/dev/null
      wait "$POPUP_PID" 2>/dev/null
      POPUP_PID=""
    fi
  }
  # ask_step "Step N of 3" "message": a popup with one button, Done, that the
  # script waits on. It returns 0 only when Done was clicked, and 1 when the popup
  # gave up after STEP2_TIMEOUT. The wait is the shell builtin, so a signal runs
  # its trap at once. A foreground osascript would defer the trap until it exits.
  ask_step() {
    close_step
    : > "$POPUP_ANSWER"
    osascript -e "display dialog \"$2\" with title \"Tart Oven - base VM setup ($1)\" buttons {\"Done\"} default button 1 giving up after $STEP2_TIMEOUT" > "$POPUP_ANSWER" 2>/dev/null &
    POPUP_PID=$!
    wait "$POPUP_PID"
    POPUP_PID=""
    case "$(cat "$POPUP_ANSWER")" in
      *"button returned:Done"*"gave up:false"*) return 0 ;;
    esac
    return 1
  }
  # finish_prep is the EXIT trap: it runs on every exit (success, timeouts,
  # failed checks, signals). It removes the popup, restores the sound and quits
  # the VoiceOver apps this script started, and only if they are still running.
  finish_prep() {
    # show_step forks the popup before POPUP_PID records it. A signal that lands in
    # that gap leaves POPUP_PID empty, so kill every background job here as well.
    # SIGKILL: a popup that is still starting inherits the TERM/HUP traps, and
    # SIGTERM would only run them, so wait could block on it.
    for p in $(jobs -p); do
      kill -9 "$p" 2>/dev/null
      wait "$p" 2>/dev/null
    done
    close_step
    restore_audio
    rm -f "$POPUP_ANSWER"
    if [ "$VOU_STARTED_BY_PREP" = 1 ]; then
      if pgrep -x "VoiceOver Utility" >/dev/null 2>&1; then
        osascript -e 'tell application "VoiceOver Utility" to quit' >/dev/null 2>&1
        log "VoiceOver Utility was started by this script, so it was quit"
      fi
      VOU_STARTED_BY_PREP=0
    fi
    if [ "$VO_STARTED_BY_PREP" = 1 ]; then
      if pgrep -x VoiceOver >/dev/null 2>&1; then
        osascript -e 'tell application "VoiceOver" to quit' >/dev/null 2>&1
        if pgrep -x VoiceOver >/dev/null 2>&1; then
          killall VoiceOver >/dev/null 2>&1
        fi
        log "VoiceOver was started by this script, so it was quit"
      fi
      VO_STARTED_BY_PREP=0
    fi
  }
  trap finish_prep EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  trap 'exit 129' HUP

  # run_with_timeout SECS command...: succeeds only if the command exits 0 within SECS.
  # RWT_TIMED_OUT is 1 when the timer killed the command, 0 otherwise. The timer
  # writes a marker file before it kills, so the marker exists whenever a kill
  # happened. The main shell reads the marker only after the command has ended, so a
  # late kill of the watcher cannot hide the timeout.
  run_with_timeout() {
    local secs=$1 dir pid wd rc
    shift
    dir=$(mktemp -d) || return 1
    "$@" >/dev/null 2>&1 &
    pid=$!
    ( /bin/sleep "$secs"; : > "$dir/timeout"; kill "$pid" 2>/dev/null ) >/dev/null 2>&1 &
    wd=$!
    wait "$pid" 2>/dev/null
    rc=$?
    kill "$wd" 2>/dev/null
    wait "$wd" 2>/dev/null
    RWT_TIMED_OUT=0
    if [ -e "$dir/timeout" ] && [ "$rc" -eq 143 ]; then RWT_TIMED_OUT=1; fi
    rm -rf "$dir"
    return $rc
  }

  # check_vo_scripting: the AppleScript probe that step 3 repeats. CHECK_FAST is 1
  # when the probe failed within 2 s and was not stopped by CHECK_TIMEOUT: VoiceOver
  # answered with an error. A probe that hangs (the Allow prompt is pending) leaves
  # CHECK_FAST at 0.
  check_vo_scripting() {
    local start rc
    start=$(date +%s)
    run_with_timeout "$CHECK_TIMEOUT" osascript -e 'tell application "VoiceOver" to return content of last phrase'
    rc=$?
    CHECK_FAST=0
    if [ "$rc" -ne 0 ] && [ "$RWT_TIMED_OUT" = 0 ] && [ $(( $(date +%s) - start )) -lt 2 ]; then
      CHECK_FAST=1
    fi
    return $rc
  }

  # restart_voiceover: quit VoiceOver, kill it if it is still up 5 s later, then open
  # it again. The script owns the VoiceOver it opens, so finish_prep quits it.
  restart_voiceover() {
    local deadline
    run_with_timeout 10 osascript -e 'tell application "VoiceOver" to quit'
    killall VoiceOver >/dev/null 2>&1
    deadline=$(( $(date +%s) + 5 ))
    while pgrep -x VoiceOver >/dev/null 2>&1; do
      if [ "$(date +%s)" -ge "$deadline" ]; then
        killall -9 VoiceOver >/dev/null 2>&1
        break
      fi
      sleep 1
    done
    VO_STARTED_BY_PREP=1
    open -a VoiceOver
  }

  defaults write com.apple.VoiceOver4/default SCREnableAppleScript -bool true
  log "VoiceOver AppleScript preference written"

  # Step 1: the human ticks "Allow VoiceOver to be controlled with AppleScript".
  if [ -e "$GATE_FILE" ]; then
    log "Step 1 of 3 skipped: $GATE_FILE already exists"
  else
    log "Step 1 of 3: opening VoiceOver Utility"
    if pgrep -x "VoiceOver Utility" >/dev/null 2>&1; then
      VOU_STARTED_BY_PREP=0
    else
      VOU_STARTED_BY_PREP=1
    fi
    open "/System/Applications/Utilities/VoiceOver Utility.app"
    show_step "Step 1 of 3" "In VoiceOver Utility, open General, tick “Allow VoiceOver to be controlled with AppleScript”, then enter the admin password if asked. The script continues by itself once the tick is saved."
    deadline=$(( $(date +%s) + STEP1_TIMEOUT ))
    until [ -e "$GATE_FILE" ]; do
      if [ "$(date +%s)" -ge "$deadline" ]; then
        close_step
        log "Step 1 of 3 timed out after ${STEP1_TIMEOUT}s: $GATE_FILE was never created, so the AppleScript tick is missing"
        echo "RESULT=NOT_READY"
        exit 1
      fi
      sleep "$POLL1"
    done
    close_step
    log "Step 1 of 3 done: AppleScript control is ticked"
  fi

  # Quit VoiceOver Utility so step 2 starts on a clean screen.
  osascript -e 'tell application "VoiceOver Utility" to quit' >/dev/null 2>&1
  deadline=$(( $(date +%s) + 5 ))
  while pgrep -x "VoiceOver Utility" >/dev/null 2>&1; do
    if [ "$(date +%s)" -ge "$deadline" ]; then
      log "VoiceOver Utility is still running 5s after quit"
      break
    fi
    sleep 1
  done

  # Step 2: VoiceOver starts, the Welcome dialog and the Allow prompt get clicked, then it answers AppleScript.
  log "Step 2 of 3: starting VoiceOver"
  AUDIO_WAS_MUTED=$(osascript -e 'output muted of (get volume settings)' 2>/dev/null)
  case "$AUDIO_WAS_MUTED" in
    true|false)
      osascript -e 'set volume output muted true' >/dev/null 2>&1
      log "VM sound muted during the VoiceOver setup (it was muted before: $AUDIO_WAS_MUTED)"
      ;;
    *)
      AUDIO_WAS_MUTED=untouched
      log "could not read the VM's mute state, so the sound is left alone"
      ;;
  esac
  # A VoiceOver that is already running (it starts at login) has its AppleScript
  # interface off, so it is restarted. Opening it alone does nothing for a running app.
  if pgrep -x VoiceOver >/dev/null 2>&1; then
    log "VoiceOver was already running; restarting it so it reads the AppleScript setting"
    restart_voiceover
  else
    VO_STARTED_BY_PREP=1
    open -a VoiceOver
  fi
  # The Welcome window can take up to 30 seconds, so the popup asks the human to
  # wait for it. The script blocks here until Done is clicked, or the popup gives up.
  if ! ask_step "Step 2 of 3" "VoiceOver can take up to 30 seconds to show its Welcome window. Wait for it, then tick “Do not show this message again” and click “Use VoiceOver”. If no Welcome window shows after 30 seconds, it was dismissed before and there is nothing to do. Then click Done here."; then
    log "Step 2 of 3 timed out after ${STEP2_TIMEOUT}s: the popup was not answered with Done"
    echo "RESULT=NOT_READY"
    exit 1
  fi
  log "Step 2 of 3 done: the Welcome window popup was answered"

  # Step 3: the Allow prompt. Its popup appears only now, when VoiceOver can ask for it.
  log "Step 3 of 3: waiting for VoiceOver to answer AppleScript"
  show_step "Step 3 of 3" "Click Allow when the VM asks to let “tart-guest-agent” or “sshd-keygen-wrapper” control VoiceOver. The prompt can take a few seconds to appear."
  deadline=$(( $(date +%s) + STEP3_TIMEOUT ))
  # fast_fails counts the failed checks in a row that came back at once with an error.
  # VoiceOver with scripting off does that, and a restart fixes it. It happens once per run.
  fast_fails=0
  restarted_vo=0
  until check_vo_scripting; do
    if [ "$CHECK_FAST" = 1 ]; then
      fast_fails=$(( fast_fails + 1 ))
      if [ "$fast_fails" -ge 3 ] && [ "$restarted_vo" = 0 ]; then
        restarted_vo=1
        fast_fails=0
        log "VoiceOver scripting is not active yet; restarting VoiceOver"
        restart_voiceover
      fi
    else
      fast_fails=0
    fi
    if [ "$(date +%s)" -ge "$deadline" ]; then
      close_step
      log "Step 3 of 3 timed out after ${STEP3_TIMEOUT}s: VoiceOver did not answer AppleScript (is the Allow prompt still waiting?)"
      if [ "$fast_fails" -gt 0 ]; then
        log "VoiceOver answered with an error, not with a prompt (scripting is not active)"
      fi
      echo "RESULT=NOT_READY"
      exit 1
    fi
    sleep "$POLL2"
  done
  close_step
  log "Step 3 of 3 done: VoiceOver answers AppleScript"

  # Check that VoiceOver can read the cursor, then quit both apps. No popup.
  log "Checking that VoiceOver can read the cursor"
  if ! run_with_timeout "$VERIFY_TIMEOUT" osascript -e 'tell application "VoiceOver" to tell vo cursor to get text under cursor'; then
    log "Step 3 of 3 failed: VoiceOver did not return the text under the cursor within ${VERIFY_TIMEOUT}s"
    echo "RESULT=NOT_READY"
    exit 1
  fi
  log "VoiceOver read the text under the cursor"

  osascript -e 'tell application "VoiceOver Utility" to quit' >/dev/null 2>&1
  osascript -e 'tell application "VoiceOver" to quit' >/dev/null 2>&1
  if pgrep -x VoiceOver >/dev/null 2>&1; then
    killall VoiceOver >/dev/null 2>&1
    log "VoiceOver was still running after quit, so it was killed"
  fi
  (osascript -e 'display dialog "This base VM is ready for macOS auto enroll." with title "Tart Oven - base VM setup" buttons {"OK"} default button 1' >/dev/null 2>&1 &)
  log "base VM is ready for macOS auto enroll"
  # Both apps were quit above, so finish_prep must not quit them again.
  VO_STARTED_BY_PREP=0
  VOU_STARTED_BY_PREP=0
  echo "RESULT=READY"
  exit 0
fi

open "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility" 2>/dev/null

log "Waiting for the Automation prompt (click Allow on the VM's screen) and for the process running this script (sshd-keygen-wrapper over SSH, the Tart guest agent otherwise) to be enabled in Privacy & Security > Accessibility"
for i in $(seq 1 90); do
  if osascript -e 'tell application "System Events" to get name of every window of process "System Settings"' >/dev/null 2>&1; then
    log "Both grants confirmed — this VM is ready to be a golden image"
    (osascript -e 'display dialog "Auto-enrollment grants confirmed — this VM is ready to be a golden image." with title "Tart Oven" buttons {"OK"} default button 1' >/dev/null 2>&1 &)
    echo "RESULT=READY"
    exit 0
  fi
  sleep 5
done

log "Timed out after ~7.5 minutes waiting for both grants to be confirmed"
echo "RESULT=NOT_READY"
exit 1
`

// runPrepGoldenImageTask is the "Run Script" action in the "Enable
// Auto-Enrollment Capabilities on Base VM" panel: it needs the VM already
// running (unlike auto-enroll, it never boots one — priming only makes sense
// on a base VM you're actively watching over Screen Sharing), and it never
// touches the guest's password since nothing in this script types one. It runs
// over the guest agent or SSH, whichever the VM has (see execInGuest).
func (m *Manager) runPrepGoldenImageTask(name string) {
	t := m.newTask("prep-golden", name)
	m.broadcast()

	m.mu.Lock()
	vm := m.vms[name]
	state := ""
	if vm != nil {
		state = vm.State
	}
	m.mu.Unlock()

	var err error
	if vm == nil {
		err = fmt.Errorf("VM %q not found", name)
	} else if state != "running" {
		err = fmt.Errorf("VM %q is not running", name)
	} else {
		res := m.execInGuest(t.ctx, name, prepGoldenImageScript, "")
		m.appendTaskOutput(t, res.Stdout)
		if res.Stderr != "" {
			m.appendTaskOutput(t, res.Stderr)
		}
		switch {
		case strings.Contains(res.Stdout, "RESULT=READY"):
			err = nil
			m.mu.Lock()
			if v := m.vms[name]; v != nil {
				v.MDMReady = true
			}
			m.save()
			m.mu.Unlock()
			// A failure here does not fail the prep: the grants are primed
			// either way, and the VM can be prepared again later.
			out, verr := m.setVoiceOverAtLogin(t.ctx, name)
			m.appendTaskOutput(t, ensureNewline(out))
			if verr != nil {
				m.appendTaskOutput(t, "Could not turn off VoiceOver at login: "+verr.Error()+"\n")
			} else {
				m.appendTaskOutput(t, voiceOverLoginOffMessage+"; Auto Enroll starts it when needed\n")
			}
		case res.Error != "":
			err = fmt.Errorf("prep script failed: %s", res.Error)
		default:
			err = fmt.Errorf("timed out waiting for the Automation and Accessibility grants — see the task log")
		}
	}

	m.finishTask(t, err)
	m.broadcast()
	if err != nil {
		m.logln("prep golden image %s: %v", name, err)
	} else {
		m.logln("prep golden image %s: ready", name)
	}
}
