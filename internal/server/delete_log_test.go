package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// deleteFakeTart stands in for tart. `delete bad` fails with output on stderr,
// `delete slow` takes a moment, and any other delete succeeds at once.
const deleteFakeTart = `#!/bin/sh
case "$1" in
  delete)
    case "$2" in
      slow) sleep 0.3;;
      bad) echo "  disk busy  " >&2; exit 3;;
    esac
    exit 0;;
  *) exit 1;;
esac
`

// deleteTestManager returns a manager whose tart is the given script, in a temp
// directory, with its storage folder also under that temp directory.
func deleteTestManager(t *testing.T, script string) *Manager {
	t.Helper()
	m := newTestManager(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "tart")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	m.cfg.TartAppPath = bin
	m.cfg.VMStoragePath = filepath.Join(dir, "home")
	return m
}

// logLines returns a copy of the rolling log, read under the lock.
func logLines(m *Manager) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.logs...)
}

func countContaining(lines []string, sub string) int {
	n := 0
	for _, l := range lines {
		if strings.Contains(l, sub) {
			n++
		}
	}
	return n
}

func TestTartDeleteLogsDuration(t *testing.T) {
	m := deleteTestManager(t, deleteFakeTart)
	home := m.cfg.VMStoragePath

	if _, err := m.tartDelete(home, "gone"); err != nil {
		t.Fatalf("delete of a good VM failed: %v", err)
	}
	if n := countContaining(logLines(m), "delete gone: done in "); n != 1 {
		t.Fatalf("success lines = %d, want 1; log = %q", n, logLines(m))
	}

	out, err := m.tartDelete(home, "bad")
	if err == nil {
		t.Fatal("delete of a bad VM should fail")
	}
	if !strings.Contains(string(out), "disk busy") {
		t.Fatalf("returned output = %q, want the tart message", out)
	}
	lines := logLines(m)
	if n := countContaining(lines, "delete bad: failed after "); n != 1 {
		t.Fatalf("failure lines = %d, want 1; log = %q", n, lines)
	}
	if n := countContaining(lines, "exit status 3: disk busy"); n != 1 {
		t.Fatalf("failure line lacks the trimmed tart output; log = %q", lines)
	}
	if countContaining(lines, "delete bad: done in") != 0 {
		t.Fatal("a failed delete was logged as done")
	}

	m.mu.Lock()
	stillListed := m.deleting["gone"] || m.deleting["bad"]
	m.mu.Unlock()
	if stillListed {
		t.Fatal("deleting still lists a VM after tartDelete returned")
	}
}

func TestTartDeleteLogsProgress(t *testing.T) {
	saved := tartDeleteProgressEvery
	tartDeleteProgressEvery = 20 * time.Millisecond
	t.Cleanup(func() { tartDeleteProgressEvery = saved })

	m := deleteTestManager(t, deleteFakeTart)
	home := m.cfg.VMStoragePath
	if _, err := m.tartDelete(home, "slow"); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	lines := logLines(m)
	doneAt, lastProgress := -1, -1
	for i, l := range lines {
		if strings.Contains(l, "delete slow: still running after ") {
			lastProgress = i
		}
		if strings.Contains(l, "delete slow: done in ") {
			doneAt = i
		}
	}
	if lastProgress < 0 {
		t.Fatalf("no progress line for a delete that took 0.3 s; log = %q", lines)
	}
	if doneAt < 0 || lastProgress > doneAt {
		t.Fatalf("progress line after the result line (progress %d, done %d); log = %q", lastProgress, doneAt, lines)
	}
}

func TestHealStuckSkipsDeleting(t *testing.T) {
	m := newTestManager(t)
	long := time.Now().Add(-time.Hour)
	m.mu.Lock()
	m.busy["vm-del"], m.opStart["vm-del"] = true, long
	m.busy["vm-op"], m.opStart["vm-op"] = true, long
	m.deleting = map[string]bool{"vm-del": true}
	m.mu.Unlock()

	m.healStuck(0)

	m.mu.Lock()
	delBusy, opBusy := m.busy["vm-del"], m.busy["vm-op"]
	m.mu.Unlock()
	if !delBusy {
		t.Fatal("healStuck cleared the busy flag of a VM being deleted")
	}
	if opBusy {
		t.Fatal("control: a stuck start/stop op that is not deleting should be cleared")
	}
}

func TestStorageChangeLogged(t *testing.T) {
	m := newTestManager(t)
	dir := t.TempDir()
	gone := filepath.Join(dir, "gone")

	// Not mounted at start, and still not mounted: no line.
	m.cfg.VMStoragePath = gone
	m.checkStorage()
	if n := countContaining(logLines(m), ": now "); n != 0 {
		t.Fatalf("unchanged storage logged %d lines; log = %q", n, logLines(m))
	}

	// Appears: exactly one line, even when checked again.
	m.cfg.VMStoragePath = dir
	m.checkStorage()
	m.checkStorage()
	lines := logLines(m)
	if n := countContaining(lines, "now mounted"); n != 1 {
		t.Fatalf("mounted lines = %d, want 1; log = %q", n, lines)
	}

	// Disappears: exactly one more line.
	m.cfg.VMStoragePath = gone
	m.checkStorage()
	m.checkStorage()
	lines = logLines(m)
	if n := countContaining(lines, "now not mounted"); n != 1 {
		t.Fatalf("not-mounted lines = %d, want 1; log = %q", n, lines)
	}
	if n := countContaining(lines, ": now "); n != 2 {
		t.Fatalf("storage change lines = %d, want 2; log = %q", n, lines)
	}
}
