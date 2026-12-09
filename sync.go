package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const defaultSyncRemote = "dropbox:ebooks"

type syncDiff struct {
	LocalOnly  []string `json:"localOnly"`
	RemoteOnly []string `json:"remoteOnly"`
}

type syncDirListing struct {
	Path   string   `json:"path"`
	Parent string   `json:"parent"`
	Dirs   []string `json:"dirs"`
}

func rcloneBinary() (string, error) {
	if path, err := exec.LookPath("rclone"); err == nil {
		return path, nil
	}
	for _, path := range []string{"/opt/homebrew/bin/rclone", "/usr/local/bin/rclone"} {
		if found, err := exec.LookPath(path); err == nil {
			return found, nil
		}
	}
	return "", exec.ErrNotFound
}

func syncJoinPath(base, name string) string {
	name = strings.TrimSuffix(name, "/")
	if strings.HasSuffix(base, ":") {
		return base + name
	}
	return strings.TrimSuffix(base, "/") + "/" + name
}

func syncParentPath(path string) string {
	if path == "" || strings.HasSuffix(path, ":") {
		return ""
	}
	path = strings.TrimSuffix(path, "/")
	if idx := strings.LastIndex(path, "/"); idx >= 0 {
		return path[:idx]
	}
	if idx := strings.Index(path, ":"); idx >= 0 {
		return path[:idx+1]
	}
	return ""
}

func (a *App) serveSyncDirs(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	rclonePath, err := rcloneBinary()
	if err != nil {
		http.Error(w, "Cannot find rclone.", http.StatusServiceUnavailable)
		return
	}

	listing := syncDirListing{Path: path, Parent: syncParentPath(path), Dirs: []string{}}
	if path == "" {
		output, err := exec.CommandContext(r.Context(), rclonePath, "listremotes").Output()
		if err != nil {
			http.Error(w, "Cannot list rclone remotes. Check your rclone configuration.", http.StatusBadGateway)
			return
		}
		for _, name := range strings.Split(strings.TrimSuffix(string(output), "\n"), "\n") {
			if name = strings.TrimSpace(name); name != "" {
				listing.Dirs = append(listing.Dirs, name)
			}
		}
	} else {
		output, err := exec.CommandContext(r.Context(), rclonePath, "lsf", path, "--dirs-only").Output()
		if err != nil {
			http.Error(w, "Cannot list remote folders. Check your rclone configuration and connection.", http.StatusBadGateway)
			return
		}
		for _, name := range strings.Split(strings.TrimSuffix(string(output), "\n"), "\n") {
			if name = strings.TrimSpace(name); name != "" {
				listing.Dirs = append(listing.Dirs, syncJoinPath(path, name))
			}
		}
	}
	sort.Strings(listing.Dirs)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(listing)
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

	rclonePath, err := rcloneBinary()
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
