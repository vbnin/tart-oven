package server

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"syscall"
	"time"
)

// portFallbackSpan is how many ports above a busy port the server tries.
const portFallbackSpan = 50

// portProbeTimeout bounds each /api/health probe in tartOvenAnswers. Tests lower it.
var portProbeTimeout = 1500 * time.Millisecond

// listenWithFallback binds m.cfg.Listen. When that port is busy and the address
// was not given on the command line, it tries the next ports on the same host,
// takes the first free one and saves the new address to the state file. A Tart
// Oven already answering on the busy port is never moved past. When nothing is
// free, it returns the original listen error and leaves the config alone.
func (m *Manager) listenWithFallback(explicit bool) (net.Listener, error) {
	addr := m.cfg.Listen
	ln, err := net.Listen("tcp", addr)
	if err == nil || explicit || !errors.Is(err, syscall.EADDRINUSE) {
		return ln, err
	}
	if tartOvenAnswers(addr) {
		return nil, err
	}
	host, portText, splitErr := net.SplitHostPort(addr)
	if splitErr != nil {
		return nil, err
	}
	base, convErr := strconv.Atoi(portText)
	if convErr != nil {
		return nil, err
	}
	for port := base + 1; port <= base+portFallbackSpan && port <= 65535; port++ {
		candidate := net.JoinHostPort(host, strconv.Itoa(port))
		next, candErr := net.Listen("tcp", candidate)
		if candErr != nil {
			continue
		}
		m.mu.Lock()
		previous := m.cfg.Listen
		m.cfg.Listen = candidate
		if err := m.saveErr(); err != nil {
			m.cfg.Listen = previous
			m.mu.Unlock()
			next.Close()
			return nil, fmt.Errorf("save the listen address %s: %w", candidate, err)
		}
		m.mu.Unlock()
		log.Printf("port %d is used by another program; using port %d", base, port)
		return next, nil
	}
	return nil, err
}

// tartOvenAnswers reports whether a Tart Oven server already answers
// /api/health at addr, over plain HTTP or HTTPS. The probe sends no
// credentials and only reads the version field.
func tartOvenAnswers(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	hostPort := net.JoinHostPort(host, port)
	client := &http.Client{
		Timeout: portProbeTimeout,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			// Probe only: the self-signed certificate of a local Tart Oven is accepted.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // probe of a local port, no data is trusted
		},
	}
	for _, scheme := range []string{"http", "https"} {
		resp, err := client.Get(scheme + "://" + hostPort + "/api/health")
		if err != nil {
			continue
		}
		var body struct {
			Version string `json:"version"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
		resp.Body.Close()
		if err == nil && body.Version != "" {
			return true
		}
	}
	return false
}
