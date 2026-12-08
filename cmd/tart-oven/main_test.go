package main

import (
	"fmt"
	"os"
	"testing"
)

// TestMain points HOME at a temp folder for the whole package, so no test can
// reach the real ~/.tart-oven or ~/Library through a default path. The uninstall
// tests also fake the server and the outside commands, so none of them dials
// defaultAddr (127.0.0.1:9000).
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "tart-oven-test-home")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
