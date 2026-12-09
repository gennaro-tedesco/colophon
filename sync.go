package main

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

const defaultSyncRemote = "dropbox:ebooks"

type syncDiff struct {
	LocalOnly  []string `json:"localOnly"`
	RemoteOnly []string `json:"remoteOnly"`
}

func (a *App) serveSyncDiff(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	root := a.cfg.LibraryDir
	remotePath := a.cfg.SyncRemote
	a.mu.RUnlock()
	if root == "" {
		http.Error(w, "Choose a library folder first.", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(remotePath) == "" {
		remotePath = defaultSyncRemote
	}

	local := make(map[string]bool)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path != root && strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() && strings.EqualFold(filepath.Ext(entry.Name()), ".epub") {
			local[entry.Name()] = true
		}
		return nil
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	rclonePath, err := exec.LookPath("rclone")
	if err != nil {
		for _, path := range []string{"/opt/homebrew/bin/rclone", "/usr/local/bin/rclone"} {
			if rclonePath, err = exec.LookPath(path); err == nil {
				break
			}
		}
	}
	if err != nil {
		http.Error(w, "Cannot find rclone.", http.StatusServiceUnavailable)
		return
	}

	output, err := exec.CommandContext(r.Context(), rclonePath, "lsf", remotePath, "--files-only", "--include", "*.epub", "--ignore-case").Output()
	if err != nil {
		http.Error(w, "Cannot list Dropbox EPUBs. Check your rclone configuration and connection.", http.StatusBadGateway)
		return
	}

	remote := make(map[string]bool)
	for _, name := range strings.Split(strings.TrimSuffix(string(output), "\n"), "\n") {
		if name != "" {
			remote[name] = true
		}
	}
	diff := syncDiff{LocalOnly: []string{}, RemoteOnly: []string{}}
	for name := range local {
		if !remote[name] {
			diff.LocalOnly = append(diff.LocalOnly, name)
		}
	}
	for name := range remote {
		if !local[name] {
			diff.RemoteOnly = append(diff.RemoteOnly, name)
		}
	}
	sort.Strings(diff.LocalOnly)
	sort.Strings(diff.RemoteOnly)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(diff)
}
