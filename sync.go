package main

import (
	"encoding/json"
	"fmt"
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

type syncChange struct {
	Action string `json:"action"`
	Name   string `json:"name"`
}

type syncResult struct {
	Mode    string       `json:"mode"`
	Changes []syncChange `json:"changes"`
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

func syncRemoteRoot(remote string) string {
	if idx := strings.Index(remote, ":"); idx >= 0 {
		return remote[:idx+1]
	}
	return remote
}

func syncRemoteConfigured(output []byte, root string) bool {
	for _, line := range strings.Split(strings.TrimSuffix(string(output), "\n"), "\n") {
		if strings.TrimSpace(line) == root {
			return true
		}
	}
	return false
}

func (a *App) serveSyncPreview(w http.ResponseWriter, r *http.Request) {
	a.runSync(w, r, true)
}

func (a *App) serveSyncRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
		return
	}
	a.runSync(w, r, false)
}

func (a *App) runSync(w http.ResponseWriter, r *http.Request, dryRun bool) {
	mode := strings.TrimSpace(r.URL.Query().Get("mode"))
	if mode != "add" && mode != "replace" && mode != "pull" {
		http.Error(w, "Unknown sync mode.", http.StatusBadRequest)
		return
	}

	a.syncMu.Lock()
	defer a.syncMu.Unlock()

	a.mu.RLock()
	root := a.cfg.LibraryDir
	remote := a.cfg.SyncRemote
	a.mu.RUnlock()
	if strings.TrimSpace(remote) == "" {
		remote = defaultSyncRemote
	}
	if root == "" {
		http.Error(w, "Choose a library folder first.", http.StatusBadRequest)
		return
	}

	rclonePath, err := rcloneBinary()
	if err != nil {
		http.Error(w, "Cannot find rclone.", http.StatusServiceUnavailable)
		return
	}

	remoteRoot := syncRemoteRoot(remote)
	output, err := exec.CommandContext(r.Context(), rclonePath, "listremotes").Output()
	if err != nil || !syncRemoteConfigured(output, remoteRoot) {
		http.Error(w, "Remote is not configured. Run: rclone config", http.StatusBadGateway)
		return
	}
	if _, err := exec.CommandContext(r.Context(), rclonePath, "lsf", remoteRoot, "--max-depth", "1").Output(); err != nil {
		http.Error(w, "Cannot access the remote. Check your connection or reconfigure it with: rclone config", http.StatusBadGateway)
		return
	}

	workDir, err := os.MkdirTemp("", "colophon-sync-")
	if err != nil {
		http.Error(w, "Could not create a temporary directory.", http.StatusInternalServerError)
		return
	}
	defer os.RemoveAll(workDir)
	changesPath := filepath.Join(workDir, "changes.txt")

	options := []string{
		"--transfers", "2",
		"--checkers", "4",
		"--tpslimit", "2",
		"--tpslimit-burst", "2",
		"--retries", "1",
		"--low-level-retries", "1",
	}

	var operation, source, target string
	source = remote
	target = root

	if mode != "pull" {
		flat, err := flattenEPUBs(root, workDir)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		source = flat
		options = append(options, "--copy-links")
	}

	switch mode {
	case "add":
		operation = "copy"
		target = remote
	case "replace":
		operation = "sync"
		target = remote
		options = append(options, "--include", "*.epub", "--ignore-case", "--delete-excluded")
	case "pull":
		operation = "copy"
		options = append(options, "--include", "*.epub", "--ignore-case")
	}

	if dryRun {
		options = append(options, "--dry-run")
	}
	options = append(options, "--combined", changesPath)
	options = append(options, "--progress", "--stats-file-name-length", "0")

	args := append([]string{operation, source, target}, options...)
	if out, err := exec.CommandContext(r.Context(), rclonePath, args...).CombinedOutput(); err != nil {
		message := strings.TrimSpace(string(out))
		if message == "" {
			message = "rclone failed."
		}
		http.Error(w, message, http.StatusBadGateway)
		return
	}

	changes, err := readSyncChanges(changesPath, mode)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(syncResult{Mode: mode, Changes: changes})
}

func flattenEPUBs(root, workDir string) (string, error) {
	paths := []string{}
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
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("Could not search the library.")
	}
	if len(paths) == 0 {
		return "", fmt.Errorf("No EPUBs found in: %s", root)
	}

	flat := filepath.Join(workDir, "epubs")
	if err := os.Mkdir(flat, defaultDirectoryMode); err != nil {
		return "", err
	}
	for _, path := range paths {
		name := filepath.Base(path)
		link := filepath.Join(flat, name)
		if _, err := os.Lstat(link); err == nil {
			return "", fmt.Errorf("Duplicate EPUB filename: %s", name)
		}
		if err := os.Symlink(path, link); err != nil {
			return "", err
		}
	}
	return flat, nil
}

func readSyncChanges(path, mode string) ([]syncChange, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []syncChange{}, nil
		}
		return nil, err
	}
	changes := []syncChange{}
	for _, line := range strings.Split(string(data), "\n") {
		if len(line) < 3 {
			continue
		}
		name := line[2:]
		switch line[0] {
		case '+':
			changes = append(changes, syncChange{Action: "added", Name: name})
		case '*':
			changes = append(changes, syncChange{Action: "updated", Name: name})
		case '-':
			if mode == "replace" {
				changes = append(changes, syncChange{Action: "removed", Name: name})
			}
		}
	}
	return changes, nil
}
