package main

import (
	"encoding/json"
	"fmt"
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

func TestSyncPullPreviewComparesEPUBFileNames(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "author"), defaultDirectoryMode); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, ".caltrash"), defaultDirectoryMode); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"author/shared.epub", ".caltrash/trashed.epub"} {
		if err := os.WriteFile(filepath.Join(root, name), nil, defaultFileMode); err != nil {
			t.Fatal(err)
		}
	}
	writeFakeRclone(t, `#!/bin/sh
if [ "$1" = "listremotes" ]; then
  printf 'dropbox:\n'
  exit 0
fi
if [ "$1" = "lsf" ]; then
  case "$2" in
    dropbox:) exit 0 ;;
    dropbox:test) printf 'shared.epub\nremote.epub\n' ;;
    *) exit 1 ;;
  esac
  exit 0
fi
exit 1
`)

	app := NewApp(root)
	app.cfg.LibraryDir = root
	app.cfg.SyncRemote = "dropbox:test"
	recorder := httptest.NewRecorder()
	app.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, contract.Routes["syncPreview"]+"?mode=pull", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var result syncResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Changes) != 1 || result.Changes[0] != (syncChange{Action: "added", Name: "remote.epub"}) {
		t.Fatalf("unexpected changes: %+v", result.Changes)
	}
}

func TestSyncPullDownloadsOnlyMissingEPUBFileNames(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "author"), defaultDirectoryMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "author/shared.epub"), nil, defaultFileMode); err != nil {
		t.Fatal(err)
	}
	list := filepath.Join(t.TempDir(), "files-from.txt")
	writeFakeRclone(t, fmt.Sprintf(`#!/bin/sh
if [ "$1" = "listremotes" ]; then
  printf 'dropbox:\n'
  exit 0
fi
if [ "$1" = "lsf" ]; then
  case "$2" in
    dropbox:) exit 0 ;;
    dropbox:test) printf 'shared.epub\nremote.epub\n' ;;
    *) exit 1 ;;
  esac
  exit 0
fi
if [ "$1" = "copy" ]; then
  previous=""
  for arg in "$@"; do
    if [ "$previous" = "--files-from-raw" ]; then
      cp "$arg" %q
    fi
    previous="$arg"
  done
  exit 0
fi
exit 1
`, list))

	app := NewApp(root)
	app.cfg.LibraryDir = root
	app.cfg.SyncRemote = "dropbox:test"
	recorder := httptest.NewRecorder()
	app.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, contract.Routes["syncRun"]+"?mode=pull", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	data, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "remote.epub\n" {
		t.Fatalf("unexpected files-from list: %q", string(data))
	}
}

func writeFakeRclone(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "rclone"), []byte(script), defaultDirectoryMode); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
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
