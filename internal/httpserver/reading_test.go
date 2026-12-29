package httpserver_test

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
)

func TestPrivateReading(t *testing.T) {
	dir, state, cache := t.TempDir(), t.TempDir(), t.TempDir()
	for _, title := range []string{"North", "South", "East", "West", "Dawn"} {
		writeBook(t, dir, title+".epub", epubtest.Book{Title: title, Creators: []string{"Author"}, Series: []epubtest.SeriesSpec{{Name: "Orbit", Position: "8", Type: "series"}}})
	}
	put := func(name, data string) {
		t.Helper()
		tmp := filepath.Join(state, "next")
		if err := os.WriteFile(tmp, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(state, name)); err != nil {
			t.Fatal(err)
		}
	}
	const history = "title,author,publication_year,isbn,date_read,,\nNorth,Author,,,1/2/2001,,\nNorth,Author,,,02/03/2025,,\nSouth,Other,,,2/3/2000,,\nEast,Author,,,,,\nDawn,Author,,,1/2/2010,,\n"
	put("log", history)
	put("short", "filename,note\nNorth.epub,PRIVATE_NOTE\nnorth.epub,OTHER_NOTE\n")
	put("stop", "title,author,isbn,date_stopped,reason\nWest,Author,,1/2/2024,PRIVATE_REASON\nSouth,Other,,,SECRET\n")
	put("stars", "title,author,rating,rated_on\nWest,Author,4,2/3/2024\n")
	const paths = `{"historyCSV":"log","shortlistCSV":"short","setAsideCSV":"stop","ratingsCSV":"stars"`
	put("cfg", paths+"}")
	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	live := library.NewLive()
	done := make(chan error, 1)
	go func() {
		done <- live.Run(ctx, dir, 40*time.Millisecond, &logs, library.WithCacheDir(cache), library.WithConfigFile(filepath.Join(state, "cfg")))
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		for _, secret := range []string{"PRIVATE", "SECRET", "2025-02-03", "North.epub", "shortlist", state} {
			if strings.Contains(logs.String(), secret) {
				t.Error("leak in log", secret)
			}
		}
	}()
	eventually(t, func() bool { return live.Current() != nil })
	handler := httpserver.NewLive(live)
	fetch := func(path string, status int) (string, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		resp := rec.Result()
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != status {
			t.Fatalf("%s: got %d want %d", path, resp.StatusCode, status)
		}
		if live.Current().HasReading() && !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
			t.Fatalf("cacheable personal response %s at %s: %q", resp.Status, path, resp.Header.Get("Cache-Control"))
		}
		body := rec.Body.String()
		for _, hidden := range []string{"PRIVATE", "OTHER_NOTE", "SECRET", "title_only", "title_author", "Other", "2000-02-03"} {
			if strings.Contains(body, hidden) {
				t.Fatalf("exposed %s at %s", hidden, path)
			}
		}
		return body, resp.Header.Get("ETag")
	}
	get := func(path string) string { t.Helper(); body, _ := fetch(path, 200); return body }
	id := live.Current().List()[2].ID
	hidden := func() {
		detailAPI := get("/api/books/" + id)
		for _, path := range []string{"/", "/opds", "/api/books", "/api/books/" + id, "/books/" + id, "/books/" + id + "?shelf=read", "/api/books/" + id + "?shelf=shortlist", "/api/books/" + id + "?shelf=read&sort=last-read&page=999", "/opds/search?q=North", "/api/books?q=North"} {
			body := get(path)
			for _, secret := range []string{"shortlist", "2025-02-03", "4/5 stars", "last-read", "readingShelves", `"reading"`, "3 read", "/opds/history"} {
				if strings.Contains(body, secret) {
					t.Fatalf("leaked %s on %s", secret, path)
				}
			}
			if strings.HasPrefix(path, "/api/books/"+id) && body != detailAPI {
				t.Fatalf("API detail changed with list context %s", path)
			}
		}
		if body := get("/books/" + id + "?shelf=read"); !strings.Contains(body, `<a class="back" href="/">`) || strings.Contains(body, "shelf=read") {
			t.Fatal("hidden reading detail exposed list context")
		}
		for _, path := range []string{"/opds/history", "/?shelf=read", "/api/books?shelf=shortlist", "/api/books?shelf=read", "/opds/books?sort=last-read"} {
			fetch(path, 404)
		}
	}
	hidden()
	_, off := fetch("/opds", 200)
	enable := func(names string) { put("cfg", paths+`,"exposeReading":"`+names+`"}`) }
	enable("read")
	eventually(t, func() bool { return len(live.Current().ReadingShelves()) == 1 })
	_, readTag := fetch("/opds/books", 200)
	fetch("/opds/unread", 404)
	fetch("/opds/books?sort=last-read", 404)
	if b := get("/api/books"); strings.Contains(b, "2025-02-03") || strings.Contains(b, "rating") || strings.Contains(b, "shortlist") || !strings.Contains(b, "5 owned · 3 read") {
		t.Fatal("incorrect read-only projection")
	}
	put("log", strings.Replace(history, "2025", "2026", 1))
	time.Sleep(180 * time.Millisecond)
	if _, tag := fetch("/opds/books", 200); tag != readTag {
		t.Fatal("hidden date changed validator")
	}
	enable("read,unread,uncertain,set-aside,history,shortlist,ratings")
	eventually(t, func() bool { return len(live.Current().ReadingShelves()) == 6 })
	root, tag := fetch("/opds", 200)
	if tag == off {
		t.Fatal("no validator change")
	}
	for shelf, want := range map[string]string{"history": "North,Dawn,East", "read": "Dawn,East,North", "unread": "West", "uncertain": "South", "shortlist": "North", "set-aside": "West"} {
		if !strings.Contains(root, "/opds/"+shelf) || !strings.Contains(get("/"), "shelf="+shelf) {
			t.Fatal(shelf)
		}
		b := get("/opds/" + shelf)
		if strings.Count(b, "<entry>") != len(strings.Split(want, ",")) {
			t.Fatal("wrong count", shelf)
		}
		last := -1
		for _, title := range strings.Split(want, ",") {
			idx := strings.Index(b, "<title>"+title+"</title>")
			if idx <= last {
				t.Fatalf("%s order %s: %s", shelf, want, b)
			}
			last = idx
		}
	}
	for _, path := range []string{"/api/books/" + id, "/books/" + id, "/opds/history", "/?shelf=history", "/api/books?sort=last-read"} {
		b := get(path)
		if !strings.Contains(b, "2001-01-02") || !strings.Contains(b, "2026-02-03") {
			t.Fatal("lost reread", path)
		}
	}
	if body := get("/books/" + id + "?shelf=read"); !strings.Contains(body, `class="back" href="/?shelf=read"`) {
		t.Fatal("enabled reading detail lost list context")
	}
	if !strings.Contains(get("/opds/unread"), "4/5 stars") || !strings.Contains(get("/api/books?q=private"), `"total":0`) {
		t.Fatal("ratings or search")
	}
	_, before := fetch("/opds/history", 200)
	put("log", "title,author\ntruncated,SECRET")
	time.Sleep(180 * time.Millisecond)
	if _, tag := fetch("/opds/history", 200); tag != before {
		t.Fatal("lost last good data")
	}
	put("log", history)
	eventually(t, func() bool { _, tag := fetch("/opds/history", 200); return tag != before })
	put("cfg", "{}")
	eventually(t, func() bool { return len(live.Current().ReadingShelves()) == 0 })
	hidden()
}
