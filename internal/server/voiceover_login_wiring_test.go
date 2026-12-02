package server

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// MDMReady is written to state.json when true and read back on load. A VM that
// is not ready leaves the key out (omitempty).
func TestMDMReadyPersistsInStateJSON(t *testing.T) {
	m := newTestManager(t)
	m.vms["base"] = &VM{Name: "base", State: "stopped", MDMReady: true}
	m.vms["plain"] = &VM{Name: "plain", State: "stopped"}
	m.save()

	data, err := os.ReadFile(m.statePath)
	if err != nil {
		t.Fatal(err)
	}
	var p persisted
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	if !p.VMs["base"].MDMReady || p.VMs["plain"].MDMReady {
		t.Fatalf("persisted MDMReady: base=%v plain=%v, want true and false", p.VMs["base"].MDMReady, p.VMs["plain"].MDMReady)
	}
	if n := strings.Count(string(data), `"mdmReady"`); n != 1 {
		t.Fatalf("mdmReady appears %d times in state.json, want 1 (omitted when false): %s", n, data)
	}

	reloaded := newTestManager(t)
	reloaded.statePath = m.statePath
	reloaded.load()
	if v := reloaded.vms["base"]; v == nil || !v.MDMReady {
		t.Fatalf("after reload, base = %+v, want MDMReady true", v)
	}
}

// A clone made from a ready base VM starts not ready: the enrollment script
// has not run on the clone itself. This goes through the agent API clone path,
// which builds the clone's record in lease.go.
func TestMDMReadyIsNotCopiedToAClone(t *testing.T) {
	m, h := newAgentTestManager(t)
	m.mu.Lock()
	m.vms["base-TEMPLATE"].MDMReady = true
	m.mu.Unlock()

	rec := do(h, "POST", "/api/agent/vms", `{"template":"base-TEMPLATE"}`, map[string]string{})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var v agentVMView
	decode(t, rec, &v)

	m.mu.Lock()
	clone := m.vms[v.Name]
	cloneReady := clone != nil && clone.MDMReady
	templateReady := m.vms["base-TEMPLATE"].MDMReady
	m.mu.Unlock()
	if clone == nil {
		t.Fatalf("no record for clone %q", v.Name)
	}
	if !templateReady {
		t.Fatal("the template lost MDMReady")
	}
	if cloneReady {
		t.Fatal("the clone inherited MDMReady from its template")
	}

	// Wait for the clone operation to end, so the temp dir is not removed while
	// it still writes into it.
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		busy := m.busy[v.Name]
		m.mu.Unlock()
		if !busy {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
}
