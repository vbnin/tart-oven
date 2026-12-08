package main

import (
	"os"
	"path/filepath"
	"testing"
)

// tempDir returns a temp folder with every symlink in its path resolved. On
// macOS t.TempDir() lives under /var, which is itself a symlink, so without
// this every test would look like it runs through a symlink.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestStoragePathProblem(t *testing.T) {
	const home = "/Users/tester"
	cases := []struct {
		name string
		path string
		home string
		want bool // true when the path must be refused
	}{
		{"empty", "", home, true},
		{"relative", "Tart", home, true},
		{"relative with dots", "../Tart", home, true},
		{"root", "/", home, true},
		{"Users", "/Users", home, true},
		{"Users with trailing slash", "/Users/", home, true},
		{"Users/Shared", "/Users/Shared", home, true},
		{"Users/Shared with trailing slash", "/Users/Shared/", home, true},
		{"Volumes", "/Volumes", home, true},
		{"Applications", "/Applications", home, true},
		{"Library", "/Library", home, true},
		{"System", "/System", home, true},
		{"private", "/private", home, true},
		{"usr", "/usr", home, true},
		{"opt", "/opt", home, true},
		{"collapses to Users/Shared", "/Users/Shared/Tart/../..", home, true},
		{"collapses to Users", "/Users/Shared/../", home, true},
		{"home folder", "/Users/tester", home, true},
		{"home folder with trailing slash", "/Users/tester/", home, true},
		{"folder holding home", "/Users/tester/Docs", "/Users/tester/Docs/sub", true},
		{"default storage", "/Users/Shared/Tart", home, false},
		{"folder in home", "/Users/tester/VMs", home, false},
		{"external disk", "/Volumes/SSD/Tart", home, false},
		{"no home known, so a home folder is not allowed", "/Users/tester/VMs", "", true},

		// Whitelist: only /Users/Shared/<x>, <home>/<x> and /Volumes/<volume>/<x>.
		{"Users/Shared lower case", "/users/shared", home, true},
		{"USERS upper case", "/USERS", home, true},
		{"Data volume Users", "/System/Volumes/Data/Users", home, true},
		{"Data volume Users/Shared", "/System/Volumes/Data/Users/Shared", home, true},
		{"Data volume root", "/System/Volumes/Data", home, true},
		{"volume alone", "/Volumes/EXTERNAL_SSD", home, true},
		{"another user's home", "/Users/alice", home, true},
		{"another user's Tart folder", "/Users/alice/Tart", home, true},
		{"Documents in home", "/Users/tester/Documents", home, true},
		{"Library in home", "/Users/tester/Library/x", home, true},
		{"usr local", "/usr/local", home, true},
		{"Users/Shared lower case Tart", "/users/shared/Tart", home, false},
		{"Data volume Users/Shared/Tart", "/System/Volumes/Data/Users/Shared/Tart", home, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := storagePathProblem(c.path, c.home)
			if (got != "") != c.want {
				t.Fatalf("storagePathProblem(%q, %q) = %q; refused = %v, want %v",
					c.path, c.home, got, got != "", c.want)
			}
		})
	}
}

func TestViaSymlink(t *testing.T) {
	base := tempDir(t)
	realDir := filepath.Join(base, "real")
	if err := os.MkdirAll(filepath.Join(realDir, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, filepath.Join(realDir, "inner")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "target.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(base, "filelink")); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		path string
		want bool
	}{
		{"real folder", realDir, false},
		{"real nested folder", filepath.Join(realDir, "dir"), false},
		{"missing folder under real", filepath.Join(realDir, "missing", "x"), false},
		{"root", "/", false},
		{"symlink itself", filepath.Join(base, "link"), true},
		{"folder under symlink", filepath.Join(base, "link", "dir"), true},
		{"missing folder under symlink", filepath.Join(base, "link", "nope"), true},
		{"symlink to a file", filepath.Join(base, "filelink"), true},
		{"symlink deeper in the path", filepath.Join(realDir, "inner", "dir"), true},
		{"symlink with dot segments", filepath.Join(realDir, "dir", "..", "inner"), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := viaSymlink(c.path); got != c.want {
				t.Fatalf("viaSymlink(%q) = %v, want %v", c.path, got, c.want)
			}
		})
	}
}

func TestUninstallWithin(t *testing.T) {
	cases := []struct {
		base, child string
		want        bool
	}{
		{"/a/b", "/a/b", true},
		{"/a/b", "/a/b/c", true},
		{"/a/b", "/a/bc", false},
		{"/a/b", "/a", false},
		{"/a/b", "/a/b/../c", false},
		{"/a/b", "/x/y", false},
	}
	for _, c := range cases {
		if got := within(c.base, c.child); got != c.want {
			t.Errorf("within(%q, %q) = %v, want %v", c.base, c.child, got, c.want)
		}
	}
}

func TestUninstallPathExists(t *testing.T) {
	dir := tempDir(t)
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "gone"), dangling); err != nil {
		t.Fatal(err)
	}
	if !pathExists(file) {
		t.Error("a file that exists was reported missing")
	}
	if pathExists(filepath.Join(dir, "missing")) {
		t.Error("a missing path was reported as existing")
	}
	if !pathExists(dangling) {
		t.Error("a dangling symlink must count as existing, so it can be removed")
	}
}

func TestSavedPaths(t *testing.T) {
	const defStorage = "/Users/Shared/Tart"
	const defShared = "/Users/Shared/Tart/Resources"
	cases := []struct {
		name        string
		content     *string // nil: no state.json
		wantStorage string
		wantShared  string
	}{
		{"missing state file", nil, defStorage, defShared},
		{"garbled state file", strPtr("{not json"), defStorage, defShared},
		{"empty object", strPtr(`{}`), defStorage, defShared},
		{"no config", strPtr(`{"vms":{}}`), defStorage, defShared},
		{
			"storage only, shared follows it",
			strPtr(`{"config":{"vmStoragePath":"/Volumes/SSD/Tart"}}`),
			"/Volumes/SSD/Tart", "/Volumes/SSD/Tart/Resources",
		},
		{
			"both saved",
			strPtr(`{"config":{"vmStoragePath":"/Volumes/SSD/VMs","sharedDir":"/Volumes/SSD/Shared"}}`),
			"/Volumes/SSD/VMs", "/Volumes/SSD/Shared",
		},
		{
			"shared only, storage default",
			strPtr(`{"config":{"sharedDir":"/Volumes/SSD/Shared"}}`),
			defStorage, "/Volumes/SSD/Shared",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			statePath := filepath.Join(tempDir(t), "state.json")
			if c.content != nil {
				if err := os.WriteFile(statePath, []byte(*c.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			storage, shared := savedPaths(statePath)
			if storage != c.wantStorage || shared != c.wantShared {
				t.Fatalf("savedPaths() = (%q, %q), want (%q, %q)",
					storage, shared, c.wantStorage, c.wantShared)
			}
		})
	}
}

func strPtr(s string) *string { return &s }
