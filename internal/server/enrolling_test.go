package server

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The snapshot shows a VM as Enrolling while an enroll task for it is running,
// and stops once that task has finished. Other VMs are not affected.
func TestSnapshotEnrollingFlag(t *testing.T) {
	m := newTestManager(t)
	m.vms["busy-one"] = &VM{Name: "busy-one", State: "running"}
	m.vms["other"] = &VM{Name: "other", State: "running"}
	task := &Task{ID: "t1", Kind: "enroll", Target: "busy-one", Status: "running"}
	m.tasks = append(m.tasks, task)

	flags := func() map[string]bool {
		got := map[string]bool{}
		for _, v := range m.snapshot().VMs {
			got[v.Name] = v.Enrolling
		}
		return got
	}

	if got := flags(); !got["busy-one"] || got["other"] {
		t.Fatalf("while enrolling: busy-one=%v other=%v, want true and false", got["busy-one"], got["other"])
	}

	m.mu.Lock()
	task.Status = "success"
	m.mu.Unlock()
	if got := flags(); got["busy-one"] || got["other"] {
		t.Fatalf("after the task finished: busy-one=%v other=%v, want false and false", got["busy-one"], got["other"])
	}

	// The snapshot is a copy: the stored VM never carries the computed flag.
	m.mu.Lock()
	stored := m.vms["busy-one"].Enrolling
	m.mu.Unlock()
	if stored {
		t.Fatal("the stored VM was given the computed Enrolling flag")
	}
}

// Enrolling is computed from tasks, so it must not reach state.json. A VM that
// is enrolling when the state is saved leaves the key out.
func TestEnrollingNotPersisted(t *testing.T) {
	m := newTestManager(t)
	m.vms["busy-one"] = &VM{Name: "busy-one", State: "running"}
	m.vms["plain"] = &VM{Name: "plain", State: "running"}
	m.tasks = append(m.tasks, &Task{ID: "t1", Kind: "enroll", Target: "busy-one", Status: "running"})
	_ = m.snapshot() // the snapshot must not leak the flag into the stored VM
	m.mu.Lock()
	m.save()
	m.mu.Unlock()

	data, err := os.ReadFile(m.statePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"enrolling"`) {
		t.Fatalf("state.json contains the computed enrolling flag: %s", data)
	}
	var p persisted
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	if p.VMs["busy-one"] == nil || p.VMs["busy-one"].Enrolling {
		t.Fatalf("persisted busy-one VM = %+v, want present with Enrolling false", p.VMs["busy-one"])
	}
}
