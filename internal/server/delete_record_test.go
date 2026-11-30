package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// delRecordFakeTart stands in for tart for the delete tests. `delete` removes
// the VM's directory after `DELAY` seconds (0 or empty means at once). `list`
// prints an empty list, or exits 1 when LISTFAIL is set.
const delRecordFakeTart = `#!/bin/sh
V="$TART_HOME/vms"
case "$1" in
  list)
    if [ -n "$LISTFAIL" ]; then echo "list broke" >&2; exit 1; fi
    printf '[]\n';;
  delete)
    if [ -n "$DELAY" ]; then sleep "$DELAY"; fi
    rm -rf "$V/$2";;
  *) echo "fake tart: unsupported: $*" >&2; exit 1;;
esac
`

// newDeleteRecordManager returns a manager whose tart is delRecordFakeTart, with
// its storage folder under a temp directory.
func newDeleteRecordManager(t *testing.T) *Manager {
	t.Helper()
	m := newTestManager(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "tart")
	if err := os.WriteFile(bin, []byte(delRecordFakeTart), 0o755); err != nil {
		t.Fatal(err)
	}
	m.cfg.TartAppPath = bin
	m.cfg.VMStoragePath = filepath.Join(dir, "home")
	m.cfg.SharedDir = filepath.Join(dir, "shared")
	m.tartJSON = true
	return m
}

// TestDeleteRemovesRecordWhenListFails: a successful delete must drop the VM's
// record even when the `tart list` that follows it fails. The record must not
// depend on a list that may be broken.
func TestDeleteRemovesRecordWhenListFails(t *testing.T) {
	m := newDeleteRecordManager(t)
	addVM(t, m, "web", "aa:aa:aa:aa:aa:aa", "d")
	t.Setenv("LISTFAIL", "1")

	if _, err := m.deleteVM("web", "", ""); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	_, ok := m.vms["web"]
	m.mu.Unlock()
	if ok {
		t.Fatal("record for a deleted VM is still there because tart list failed")
	}
}

// TestDeleteMarksBusyWhileRunning: while tart delete runs, the VM is busy and
// being deleted. Afterwards neither flag may stay set.
func TestDeleteMarksBusyWhileRunning(t *testing.T) {
	m := newDeleteRecordManager(t)
	addVM(t, m, "web", "aa:aa:aa:aa:aa:aa", "d")
	t.Setenv("DELAY", "1")

	done := make(chan error, 1)
	go func() {
		_, err := m.deleteVM("web", "", "")
		done <- err
	}()

	deadline := time.Now().Add(10 * time.Second)
	for {
		m.mu.Lock()
		busy, deleting := m.busy["web"], m.deleting["web"]
		m.mu.Unlock()
		if busy && deleting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("delete never marked the VM busy and deleting (busy=%v deleting=%v)", busy, deleting)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	busy, deleting := m.busy["web"], m.deleting["web"]
	m.mu.Unlock()
	if busy || deleting {
		t.Fatalf("after delete: busy=%v deleting=%v, want both false", busy, deleting)
	}
}
