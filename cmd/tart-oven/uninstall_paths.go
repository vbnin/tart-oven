package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Folders that a VM storage path must never be, and never sit above. Deleting
// any of them would take the rest of the Mac or of the user's files with it.
var storagePathRefused = []string{
	"/", "/Users", "/Users/Shared", "/Volumes", "/Applications", "/Library",
	"/System", "/private", "/usr", "/opt",
}

// systemDataVolume is where macOS keeps the data that /Users and /Volumes
// point at. A path may be given with this prefix, so it is removed first.
const systemDataVolume = "/System/Volumes/Data"

// wellKnownHomeFolders are folders that macOS or the user keeps in the home
// folder. A VM storage folder is never one of them, nor inside one.
var wellKnownHomeFolders = []string{
	"Applications", "Desktop", "Documents", "Downloads", "Library", "Movies",
	"Music", "Pictures", "Public", "Sites", ".tart-oven",
}

// storagePathProblem says why a VM storage folder must not be deleted. It
// returns "" when the folder may be deleted. Only three places are allowed: a
// folder under /Users/Shared, a folder in the home folder that is not a
// well-known home folder, and a folder under a disk in /Volumes. Everything
// else is refused. home is the user's home folder.
func storagePathProblem(p, home string) string {
	if p == "" {
		return "the path is empty"
	}
	if !filepath.IsAbs(p) {
		return "the path is not absolute"
	}
	// APFS ignores case, so every comparison is made in lower case.
	clean := strings.ToLower(filepath.Clean(p))
	dataPrefix := strings.ToLower(systemDataVolume)
	if clean == dataPrefix || strings.HasPrefix(clean, dataPrefix+"/") {
		clean = strings.TrimPrefix(clean, dataPrefix)
		if clean == "" {
			clean = "/"
		}
	}
	for _, r := range storagePathRefused {
		if clean == strings.ToLower(r) {
			return "it is a system folder"
		}
	}
	if home != "" {
		h := strings.ToLower(filepath.Clean(home))
		if clean == h {
			return "it is the home folder"
		}
		if within(clean, h) {
			return "it holds the home folder"
		}
		if strings.HasPrefix(clean, h+"/") {
			first := strings.SplitN(strings.TrimPrefix(clean, h+"/"), "/", 2)[0]
			if isWellKnownHomeFolder(first) {
				return "it is a standard folder in the home folder"
			}
			return ""
		}
	}
	if strings.HasPrefix(clean, "/users/shared/") {
		return ""
	}
	if rest, ok := strings.CutPrefix(clean, "/volumes/"); ok && strings.Contains(rest, "/") {
		return ""
	}
	return "it is not under /Users/Shared, the home folder or a disk in /Volumes"
}

// isWellKnownHomeFolder reports whether name, a lower-case folder name, is one
// of wellKnownHomeFolders.
func isWellKnownHomeFolder(name string) bool {
	for _, w := range wellKnownHomeFolders {
		if strings.EqualFold(name, w) {
			return true
		}
	}
	return false
}

// viaSymlink reports whether p, or any folder above it, is a symlink. Such a
// path may point at something uninstall must not delete, so it is left alone.
// Each component is checked with Lstat, so a symlink is seen as itself. A
// component that does not exist is not a symlink.
func viaSymlink(p string) bool {
	clean := filepath.Clean(p)
	cur := ""
	if filepath.IsAbs(clean) {
		cur = string(filepath.Separator)
	}
	for _, part := range strings.Split(clean, string(filepath.Separator)) {
		if part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			// Cannot tell what it is, so treat it as unsafe.
			return true
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// within reports whether child is base or a path under it.
func within(base, child string) bool {
	rel, err := filepath.Rel(base, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../") && !filepath.IsAbs(rel)
}

// pathExists reports whether p exists. A symlink counts as existing, even when
// its target is gone, because removing it would still delete the link.
func pathExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// Defaults used when state.json is missing, unreadable or has no value.
const (
	defaultStoragePath = "/Users/Shared/Tart"
	defaultSharedName  = "Resources"
)

// savedPaths reads the VM storage folder and the shared folder from the
// server's state.json. A missing or garbled file gives the defaults. The shared
// folder defaults to a Resources folder inside the storage folder.
func savedPaths(statePath string) (storage, shared string) {
	storage, shared = defaultStoragePath, ""
	raw, err := os.ReadFile(statePath)
	if err == nil {
		var st struct {
			Config struct {
				VMStoragePath string `json:"vmStoragePath"`
				SharedDir     string `json:"sharedDir"`
			} `json:"config"`
		}
		if json.Unmarshal(raw, &st) == nil {
			if st.Config.VMStoragePath != "" {
				storage = st.Config.VMStoragePath
			}
			shared = st.Config.SharedDir
		}
	}
	if shared == "" {
		shared = filepath.Join(storage, defaultSharedName)
	}
	return storage, shared
}
