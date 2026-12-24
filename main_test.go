package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.EPUB", "b.epub", ".hidden.epub", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "folder.epub"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b.epub", filepath.Join(dir, "link.epub")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"-check", dir}, &out); err != nil {
		t.Fatal(err)
	}
	if out.String() != "2 EPUB candidates\n" {
		t.Fatal(out.String())
	}
	for _, args := range [][]string{nil, {dir, dir}, {filepath.Join(dir, "absent")}, {filepath.Join(dir, "a.EPUB")}} {
		if run(context.Background(), args, &out) == nil {
			t.Fatal(args)
		}
	}
}

func TestRoutes(t *testing.T) {
	for path, want := range map[string]int{"/healthz": 200, "/": 404, "/book.epub": 404} {
		w := httptest.NewRecorder()
		routes().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != want {
			t.Errorf("%s: got %d", path, w.Code)
		}
	}
}
