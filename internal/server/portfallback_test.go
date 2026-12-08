package server

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// occupyPort holds one free loopback port for the rest of the test.
func occupyPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln.Addr().String()
}

// busyPortRange holds base..base+portFallbackSpan, so every port the fallback
// would try is taken. It skips the test when no such range is free.
func busyPortRange(t *testing.T) (int, string) {
	t.Helper()
	for attempt := 0; attempt < 20; attempt++ {
		probe, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		base := probe.Addr().(*net.TCPAddr).Port
		probe.Close()
		if base+portFallbackSpan > 65535 {
			continue
		}
		var held []net.Listener
		free := true
		for i := 0; i <= portFallbackSpan; i++ {
			ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(base+i)))
			if err != nil {
				free = false
				break
			}
			held = append(held, ln)
		}
		if free {
			t.Cleanup(func() {
				for _, ln := range held {
					ln.Close()
				}
			})
			return base, net.JoinHostPort("127.0.0.1", strconv.Itoa(base))
		}
		for _, ln := range held {
			ln.Close()
		}
	}
	t.Skip("could not find a free range of consecutive ports")
	return 0, ""
}

// fastProbes shortens the health probe so a test on a raw busy port does not wait 1.5 s.
func fastProbes(t *testing.T) {
	t.Helper()
	prev := portProbeTimeout
	portProbeTimeout = 100 * time.Millisecond
	t.Cleanup(func() { portProbeTimeout = prev })
}

func fallbackManager(t *testing.T, listen string) *Manager {
	t.Helper()
	fastProbes(t)
	m := newTestManager(t) // statePath is in t.TempDir(); the default port 9000 is never bound
	m.cfg.Listen = listen
	return m
}

func portOf(t *testing.T, addr string) int {
	t.Helper()
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(p)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestListenFallbackMovesBusyPort(t *testing.T) {
	busy := occupyPort(t)
	m := fallbackManager(t, busy)
	ln, err := m.listenWithFallback(false)
	if err != nil {
		t.Fatalf("listenWithFallback: %v", err)
	}
	defer ln.Close()
	if m.cfg.Listen == busy {
		t.Fatalf("listen address was not moved off busy port %s", busy)
	}
	if got := ln.Addr().String(); got != m.cfg.Listen {
		t.Errorf("listener on %s, config says %s", got, m.cfg.Listen)
	}
	d := portOf(t, m.cfg.Listen) - portOf(t, busy)
	if d < 1 || d > portFallbackSpan {
		t.Errorf("moved by %d ports, want 1..%d", d, portFallbackSpan)
	}
}

func TestListenFallbackSavesConfig(t *testing.T) {
	busy := occupyPort(t)
	m := fallbackManager(t, busy)
	ln, err := m.listenWithFallback(false)
	if err != nil {
		t.Fatalf("listenWithFallback: %v", err)
	}
	defer ln.Close()

	data, err := os.ReadFile(m.statePath)
	if err != nil {
		t.Fatalf("state file not written: %v", err)
	}
	var p persisted
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	if p.Config.Listen != m.cfg.Listen {
		t.Errorf("saved listen %q, want %q", p.Config.Listen, m.cfg.Listen)
	}
}

func TestListenFallbackExplicitNotMoved(t *testing.T) {
	busy := occupyPort(t)
	m := fallbackManager(t, busy)
	ln, err := m.listenWithFallback(true)
	if ln != nil {
		ln.Close()
		t.Fatal("explicit -listen was moved to another port")
	}
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("error %v, want EADDRINUSE", err)
	}
	if m.cfg.Listen != busy {
		t.Errorf("config changed to %q", m.cfg.Listen)
	}
}

func TestListenFallbackSpanExhausted(t *testing.T) {
	base, busy := busyPortRange(t)
	m := fallbackManager(t, busy)
	ln, err := m.listenWithFallback(false)
	if ln != nil {
		ln.Close()
		t.Fatalf("listened on %s although every port in the span is busy (base %d)", ln.Addr(), base)
	}
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("error %v, want the original EADDRINUSE", err)
	}
	if m.cfg.Listen != busy {
		t.Errorf("config changed to %q", m.cfg.Listen)
	}
}

func TestListenFallbackTartOvenNotMoved(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"version":"x"}`))
	}))
	t.Cleanup(srv.Close)
	busy := srv.Listener.Addr().String()

	m := fallbackManager(t, busy)
	ln, err := m.listenWithFallback(false)
	if ln != nil {
		ln.Close()
		t.Fatal("moved past a running Tart Oven")
	}
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Errorf("error %v, want EADDRINUSE", err)
	}
	if m.cfg.Listen != busy {
		t.Errorf("config changed to %q", m.cfg.Listen)
	}
}

func TestListenFallbackSaveFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions; cannot make the state path unwritable")
	}
	busy := occupyPort(t)
	m := fallbackManager(t, busy)
	// The state folder is read-only, so the write in saveErr fails.
	dir := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	m.statePath = filepath.Join(dir, "state.json")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

	ln, err := m.listenWithFallback(false)
	if ln != nil {
		ln.Close()
		t.Fatalf("listened on %s although the new address could not be saved", ln.Addr())
	}
	if err == nil || !strings.Contains(err.Error(), "save the listen address") {
		t.Fatalf("error %v, want 'save the listen address ...'", err)
	}
	if m.cfg.Listen != busy {
		t.Errorf("config not restored: %q, want %q", m.cfg.Listen, busy)
	}
}
