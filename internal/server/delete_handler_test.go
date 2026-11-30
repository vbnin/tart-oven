package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// delHandlerFakeTart is the tart stand-in for the /api/vm/delete tests. `list`
// prints an empty list. `delete` appends its VM name to $CALLS_FILE, sleeps
// `DELAY` seconds when set, then removes the VM's directory.
const delHandlerFakeTart = `#!/bin/sh
V="$TART_HOME/vms"
case "$1" in
  list)
    printf '[]\n';;
  delete)
    echo "delete $2" >> "$CALLS_FILE"
    if [ -n "$DELAY" ]; then sleep "$DELAY"; fi
    rm -rf "$V/$2";;
  *) echo "fake tart: unsupported: $*" >&2; exit 1;;
esac
`

// newDelHandlerManager returns a manager with delHandlerFakeTart, its storage
// under a temp directory, and a calls file for counting `delete` runs.
func newDelHandlerManager(t *testing.T) (*Manager, string) {
	t.Helper()
	m := newTestManager(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "tart")
	if err := os.WriteFile(bin, []byte(delHandlerFakeTart), 0o755); err != nil {
		t.Fatal(err)
	}
	m.cfg.TartAppPath = bin
	m.cfg.VMStoragePath = filepath.Join(dir, "home")
	m.cfg.SharedDir = filepath.Join(dir, "shared")
	m.tartJSON = true
	calls := filepath.Join(dir, "calls.txt")
	t.Setenv("CALLS_FILE", calls)
	return m, calls
}

// postDelete sends /api/vm/delete for name and decodes the JSON reply.
func postDelete(t *testing.T, h http.Handler, name string) map[string]any {
	t.Helper()
	rec := do(h, "POST", "/api/vm/delete", `{"name":"`+name+`"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("reply is not JSON: %v: %s", err, rec.Body.String())
	}
	return got
}

// TestDeleteHandlerReturnsPendingWhenSlow: a delete that outlasts the wait must
// not hold the request open. The reply says pending, and the delete finishes in
// the background.
func TestDeleteHandlerReturnsPendingWhenSlow(t *testing.T) {
	m, _ := newDelHandlerManager(t)
	addVM(t, m, "web", "aa:aa:aa:aa:aa:aa", "d")
	m.deleteWait = 100 * time.Millisecond
	t.Setenv("DELAY", "2")
	h := m.handler()

	start := time.Now()
	got := postDelete(t, h, "web")
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("reply took %s, want about 100 ms", elapsed)
	}
	if got["pending"] != true {
		t.Fatalf("reply = %v, want pending true", got)
	}
	wantMsg := "web is still being deleted. Large VMs on a slow disk can take many minutes. The row updates when it finishes."
	if got["message"] != wantMsg {
		t.Fatalf("message = %q, want %q", got["message"], wantMsg)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		m.mu.Lock()
		_, has := m.vms["web"]
		busy := m.busy["web"]
		m.mu.Unlock()
		if !has && !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("background delete did not finish within 10 s")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestDeleteHandlerFastDeleteUnchanged: a delete that finishes inside the wait
// answers as before, with output and no pending key.
func TestDeleteHandlerFastDeleteUnchanged(t *testing.T) {
	m, _ := newDelHandlerManager(t)
	addVM(t, m, "web", "aa:aa:aa:aa:aa:aa", "d")
	h := m.handler()

	got := postDelete(t, h, "web")
	if _, ok := got["output"]; !ok {
		t.Fatalf("reply has no output key: %v", got)
	}
	if _, ok := got["pending"]; ok {
		t.Fatalf("fast delete reply has a pending key: %v", got)
	}
	if _, ok := got["error"]; ok {
		t.Fatalf("fast delete reply has an error: %v", got)
	}
	m.mu.Lock()
	_, has := m.vms["web"]
	m.mu.Unlock()
	if has {
		t.Fatal("record for the deleted VM is still there")
	}
}

// TestDeleteHandlerNoDoubleDelete: two deletes of the same VM at once must
// reach tart once. The second one gets an error and does not touch the disk.
func TestDeleteHandlerNoDoubleDelete(t *testing.T) {
	m, calls := newDelHandlerManager(t)
	addVM(t, m, "web", "aa:aa:aa:aa:aa:aa", "d")
	m.deleteWait = 10 * time.Second
	t.Setenv("DELAY", "1")
	h := m.handler()

	replies := make(chan map[string]any, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := do(h, "POST", "/api/vm/delete", `{"name":"web"}`, nil)
			var got map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &got)
			replies <- got
		}()
	}
	wg.Wait()
	close(replies)

	var failed []string
	for got := range replies {
		if e, ok := got["error"].(string); ok {
			failed = append(failed, e)
		}
	}
	if len(failed) != 1 {
		t.Fatalf("want exactly one error reply, got %d: %v", len(failed), failed)
	}
	// The second request normally meets the isActive check, because the VM is
	// busy while the first delete runs. If it arrives after that, it meets
	// "already gone" or the busy check inside deleteVM.
	ok := false
	for _, want := range []string{"stop the VM before deleting it", "is already gone", "is busy"} {
		ok = ok || strings.Contains(failed[0], want)
	}
	if !ok {
		t.Fatalf("second reply = %q, want a refusal to delete again", failed[0])
	}

	data, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "delete web"); n != 1 {
		t.Fatalf("tart delete ran %d times, want 1:\n%s", n, data)
	}
}
