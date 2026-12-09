package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

func TestSyncDirsListsRemotesAndSubfolders(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
if [ "$1" = "listremotes" ]; then
  printf 'dropbox:\n'
  exit 0
fi
if [ "$1" = "lsf" ]; then
  case "$2" in
    dropbox:) printf 'ebooks/\n' ;;
    dropbox:ebooks) printf 'Books/\nArchive/\n' ;;
    *) exit 1 ;;
  esac
  exit 0
fi
exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "rclone"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	app := NewApp("")
	cases := []struct {
		query string
		want  syncDirListing
	}{
		{"", syncDirListing{Path: "", Parent: "", Dirs: []string{"dropbox:"}}},
		{"?path=dropbox:", syncDirListing{Path: "dropbox:", Parent: "", Dirs: []string{"dropbox:ebooks"}}},
		{"?path=dropbox%3Aebooks", syncDirListing{Path: "dropbox:ebooks", Parent: "dropbox:", Dirs: []string{"dropbox:ebooks/Archive", "dropbox:ebooks/Books"}}},
	}
	for _, tc := range cases {
		recorder := httptest.NewRecorder()
		app.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, contract.Routes["syncDirs"]+tc.query, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", tc.query, recorder.Code, recorder.Body.String())
		}
		var listing syncDirListing
		if err := json.Unmarshal(recorder.Body.Bytes(), &listing); err != nil {
			t.Fatal(err)
		}
		if listing.Path != tc.want.Path ||
			listing.Parent != tc.want.Parent ||
			strings.Join(listing.Dirs, ",") != strings.Join(tc.want.Dirs, ",") {
			t.Fatalf("%s: got %+v want %+v", tc.query, listing, tc.want)
		}
	}
}
