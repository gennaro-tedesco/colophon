package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"colophon/internal/contract"
)

func TestSyncDiffListsLocalAndRemoteOnlyEPUBs(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "author"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, ".caltrash"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"author/shared.epub", "author/local.EPUB", ".caltrash/Alice's Adventures in Wonderland - Lewis Carroll.epub", "author/.hidden.epub"} {
		if err := os.WriteFile(filepath.Join(root, name), nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "author/shared.epub"), filepath.Join(root, "author/link.epub")); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "rclone"), []byte("#!/bin/sh\n[ \"$2\" = 'dropbox:test' ] || exit 1\nprintf 'shared.epub\\nremote.epub\\n'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	app := NewApp(root)
	app.cfg.LibraryDir = root
	app.cfg.SyncRemote = "dropbox:test"
	recorder := httptest.NewRecorder()
	app.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, contract.Routes["syncDiff"], nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var diff syncDiff
	if err := json.Unmarshal(recorder.Body.Bytes(), &diff); err != nil {
		t.Fatal(err)
	}
	if len(diff.LocalOnly) != 1 || diff.LocalOnly[0] != "local.EPUB" ||
		len(diff.RemoteOnly) != 1 || diff.RemoteOnly[0] != "remote.epub" {
		t.Fatalf("unexpected diff: %+v", diff)
	}
}
