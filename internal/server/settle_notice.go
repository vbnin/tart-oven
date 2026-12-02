package server

import (
	"context"
	"fmt"
	"strconv"
	"time"
)

// The boot settle wait (waitBootSettle) is silent on the guest screen. While it
// runs, a small floating window counts down to the start of the enrollment
// script. The script replaces it with its own "Enrollment in progress" notice
// as soon as it starts.

// settleNoticePath is where the popup's JavaScript is written inside the guest.
const settleNoticePath = "/tmp/ae/settle-notice.js"

// settleNoticePattern is the pkill -f pattern that matches the popup's own
// command line and nothing else. It is anchored on purpose. The guest runs the
// enrollment script as an argument (/bin/sh -c "<script>"), so the bare path
// would also match that shell and pkill would kill the enrollment run. Anchored,
// it matches only a process whose command line starts with osascript.
const settleNoticePattern = "^/usr/bin/osascript -l JavaScript " + settleNoticePath

// settleNoticeDismissCommand removes the popup. It is best effort: when nothing
// matches, pkill exits 1 and the trailing true keeps the result clean.
const settleNoticeDismissCommand = "/usr/bin/pkill -f '" + settleNoticePattern + "'; true"

// settleNoticeTerminator ends the heredoc that writes settleNoticeJS. It must
// not appear as a line of the JavaScript (see settle_notice_test.go).
const settleNoticeTerminator = "SETTLE_NOTICE_JS_EOF"

// settleNoticeJS is a JavaScript for Automation script, run with
// osascript -l JavaScript. It takes one argument, SECS: the countdown length.
// The window code matches notice.js in autoEnrollScript: a non-activating panel
// at the top centre of the screen that ignores mouse events. It sends no
// AppleEvents, so it cannot raise an Automation prompt.
//
// The wording is computed here too, and must match settleNoticeText.
const settleNoticeJS = `ObjC.import('Cocoa');
function noticeText(n) {
  if (n <= 0) return 'Enrollment process starting now...';
  return 'Enrollment process starting in ' + n + (n === 1 ? ' second' : ' seconds') + ', please wait...';
}
function run(argv) {
  var secs = parseFloat(argv[0] || '0');
  if (!(secs > 0)) secs = 0;
  var end = Date.now() + secs * 1000;
  // Cap: the window goes away 30 s after the countdown ends, even if nothing
  // kills it. The enrollment script's pkill can miss a popup that starts late,
  // so this bounds how long it can stay over System Settings.
  var stop = end + 30000;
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
  t.editable = false;
  t.selectable = false;
  t.bezeled = false;
  t.drawsBackground = false;
  t.font = $.NSFont.systemFontOfSize(14);
  win.contentView.addSubview(t);
  var shown = null;
  for (;;) {
    var now = Date.now();
    var n = Math.max(0, Math.ceil((end - now) / 1000));
    var text = noticeText(n);
    if (text !== shown) {
      t.stringValue = 'Enrollment starting soon\n' + text;
      shown = text;
      win.orderFrontRegardless;
    }
    if (now >= stop) break;
    $.NSRunLoop.currentRunLoop.runUntilDate($.NSDate.dateWithTimeIntervalSinceNow(1));
  }
  win.orderOut(null);
  return 'ok';
}
`

// settleNoticeText is the popup's detail line for secs seconds left. It is the
// Go side of the wording in settleNoticeJS.
func settleNoticeText(secs int) string {
	if secs <= 0 {
		return "Enrollment process starting now..."
	}
	unit := "seconds"
	if secs == 1 {
		unit = "second"
	}
	return fmt.Sprintf("Enrollment process starting in %d %s, please wait...", secs, unit)
}

// settleNoticeCommand is the guest shell command that writes the popup's
// JavaScript and runs it for secs seconds. exec makes osascript the process
// that dismissal kills.
func settleNoticeCommand(secs int) string {
	return "mkdir -p /tmp/ae\n" +
		"cat > " + settleNoticePath + " << '" + settleNoticeTerminator + "'\n" +
		settleNoticeJS +
		settleNoticeTerminator + "\n" +
		"exec /usr/bin/osascript -l JavaScript " + settleNoticePath + " " + strconv.Itoa(secs) + "\n"
}

// showSettleNotice starts the countdown popup on the guest without waiting for
// it. The popup runs until the enrollment script or dismissSettleNotice kills it.
// The goroutine's result is ignored: the popup is cosmetic.
func (m *Manager) showSettleNotice(ctx context.Context, name string, secs int) {
	cctx, cancel := context.WithTimeout(ctx, time.Duration(secs+200)*time.Second)
	go func() {
		defer cancel()
		m.execInGuest(cctx, name, settleNoticeCommand(secs), "")
	}()
}

// dismissSettleNotice removes the popup if it is still up. Best effort, with
// its own timeout, so a stuck guest cannot hold up the caller.
func (m *Manager) dismissSettleNotice(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	m.execInGuest(ctx, name, settleNoticeDismissCommand, "")
}
