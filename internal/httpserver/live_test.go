package httpserver_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
)

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for catalog")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLiveRefreshAndRecovery(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	live := library.NewLive()
	h := httpserver.NewLive(live)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	if get("/healthz").Code != 200 {
		t.Fatal("liveness")
	}
	for _, path := range []string{"/readyz", "/", "/api/books", "/opds", "/opds/books", "/books/missing/download"} {
		w := get(path)
		if w.Code != 503 || w.Header().Get("Retry-After") == "" {
			t.Fatal(path, w.Code)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- live.Run(ctx, dir, 20*time.Millisecond, io.Discard, library.WithCacheDir(cache)) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("shutdown hung")
		}
	}()
	eventually(t, func() bool { return get("/readyz").Code == 200 })
	if len(live.Current().List()) != 0 {
		t.Fatal("expected empty catalog")
	}
	file := filepath.Join(dir, "one.epub")
	partial := func() {
		if err := os.WriteFile(file, []byte("partial"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	partial()
	eventually(t, func() bool { return len(live.Current().Warnings()) > 0 })
	data := writeBook(t, dir, "one.epub", epubtest.Book{Title: "Real Title", Identifier: "urn:sample:1"})
	eventually(t, func() bool { return strings.Contains(get("/opds/books").Body.String(), "Real Title") })
	before := live.Current()
	pub := before.List()[0]
	link := "/books/" + pub.ID + "/download"
	partial()
	eventually(t, func() bool { return strings.Contains(get("/opds/books").Body.String(), "Temporarily unavailable") })
	if w := get(link); w.Code != 503 || w.Header().Get("Retry-After") == "" {
		t.Fatal(w.Code)
	}
	if before.List()[0].Stale {
		t.Fatal("old generation mutated")
	}
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return bytes.Equal(get(link).Body.Bytes(), data) })
	moved := dir + "-offline"
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := os.Stat(moved); err == nil {
			_ = os.Rename(moved, dir)
		}
	}()
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if get(link).Code != 503 || get("/readyz").Code != 200 || !strings.Contains(get("/opds/books").Body.String(), "Real Title") {
		t.Fatal("detached root must have metadata only")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, dir); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return bytes.Equal(get(link).Body.Bytes(), data) })
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return len(live.Current().List()) == 0 })
	if get(link).Code != 404 {
		t.Fatal("deleted ID still available")
	}
}

func TestConcurrentCatalogReads(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	live := library.NewLive()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- live.Run(ctx, dir, 15*time.Millisecond, io.Discard, library.WithCacheDir(cache)) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	eventually(t, func() bool { return live.Current() != nil })
	h := httpserver.NewLive(live)
	var readers sync.WaitGroup
	stop := make(chan struct{})
	defer func() { close(stop); readers.Wait() }()
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("GET", "/opds/books", nil))
				var feed atomFeed
				if err := xml.Unmarshal(w.Body.Bytes(), &feed); err != nil || w.Code != 200 {
					t.Errorf("bad feed %d %v", w.Code, err)
					return
				}
				if len(feed.Entries) > 0 && feed.Entries[len(feed.Entries)-1].Updated != feed.Updated {
					t.Error("mixed generations")
					return
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
	for i := 1; i <= 6; i++ {
		name := fmt.Sprintf("book%d", i)
		writeBook(t, dir, name+".epub", epubtest.Book{Title: name})
		eventually(t, func() bool { return len(live.Current().List()) == i })
	}
}
