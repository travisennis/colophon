package httpserver_test

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
	"github.com/travisennis/colophon/internal/opds"
)

func TestLiveClassifications(t *testing.T) {
	dir, state, cache := t.TempDir(), t.TempDir(), t.TempDir()
	writeBook(t, dir, "A, B.epub", epubtest.Book{Title: "North", Series: []epubtest.SeriesSpec{{Name: "Orbit", Position: "8", Type: "series"}}})
	writeBook(t, dir, "other.epub", epubtest.Book{Title: "South", Series: []epubtest.SeriesSpec{{Name: "Orbit", Position: "4", Type: "series"}}})
	// Start with a warm cache so any additional source reads are observable.
	raw, err := library.Open(dir, library.WithCacheDir(cache))
	if err != nil {
		t.Fatal(err)
	}
	id := raw.List()[0].ID
	_ = raw.Close()
	write := func(name, data string) {
		t.Helper()
		tmp := filepath.Join(state, "temp")
		if err := os.WriteFile(tmp, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(state, name)); err != nil {
			t.Fatal(err)
		}
	}
	const csv = "filename,kind,genre,form,word_count,length_class,pages_est,pages_print,first_publish_year,series,series_index,ol_work_key,source\n" + `"A, B.epub",fiction,space opera; mystery,novel,65000,novel,216,278,1999,Orbit,2.5,OL123W,curated` + "\n"
	write("library.csv", csv)
	write("config.json", `{"libraryCSV":"library.csv"}`)
	ctx, cancel := context.WithCancel(context.Background())
	live := library.NewLive()
	done := make(chan error, 1)
	go func() {
		done <- live.Run(ctx, dir, time.Hour, io.Discard, library.WithCacheDir(cache), library.WithConfigFile(filepath.Join(state, "config.json")))
	}()
	ts := httptest.NewServer(httpserver.NewLive(live))
	defer func() {
		ts.Close()
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	eventually(t, func() bool { return live.Current() != nil && live.Current().Classified() })
	client := ts.Client()
	get := func(path string) string {
		t.Helper()
		resp, b := request(t, client, "GET", ts.URL+path, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("GET %s = %d", path, resp.StatusCode)
		}
		return string(b)
	}
	root := get("/opds")
	list := get("/")
	for _, key := range []string{"genres", "forms", "kinds", "lengths", "years"} {
		if !strings.Contains(root, "/opds/"+key) || !strings.Contains(list, "shelf="+key) {
			t.Fatal("missing shelf " + key)
		}
	}
	feed := browseGetFeed(t, client, ts.URL+"/opds/genres", opds.NavigationMediaType)
	if len(feed.Entries) != 2 {
		t.Fatal("expected two genres")
	}
	group := findLink(t, feed.Entries[0].Links, opds.SubsectionRelation, opds.AcquisitionMediaType)
	books := browseGetFeed(t, client, ts.URL+group.Href, opds.AcquisitionMediaType)
	if len(books.Entries) != 1 || books.Entries[0].ID != id || !strings.Contains(books.Entries[0].Content, "EPUB 8, book-agent 2.5") {
		t.Fatalf("genre books %+v", books)
	}
	series := browseGroupFeed(t, client, ts.URL, "/opds/series", "Orbit", "2 books")
	if series.Entries[0].ID != id {
		t.Fatal("series order ignored CSV")
	}
	for _, path := range []string{"/books/" + id, "/api/books/" + id} {
		b := get(path)
		for _, want := range []string{"space opera", "65000", "216", "278", "OL123W", "1999", "curated", "EPUB 8, book-agent 2.5"} {
			if !strings.Contains(b, want) {
				t.Fatalf("%s missing %q", path, want)
			}
		}
		if strings.Contains(b, "A, B.epub") {
			t.Fatal("exposed join key")
		}
	}
	before := live.Current()
	resp, _ := request(t, client, "GET", ts.URL+"/opds/genres", nil)
	tag := resp.Header.Get("ETag")
	write("library.csv", strings.Replace(csv, "space opera", "adventure", 1))
	eventually(t, func() bool { return strings.Contains(get("/api/books?shelf=genres"), "adventure") })
	after := live.Current()
	if after.Generation() != before.Generation() || after.SourceOpens() != 0 || before.SourceOpens() != 0 || !after.CatalogUpdated().After(before.CatalogUpdated()) {
		t.Fatal("edit required EPUB scan or did not update view")
	}
	if before.List()[0].Classification.Genres[0] != "space opera" {
		t.Fatal("old snapshot mutated")
	}
	resp, body := request(t, client, "GET", ts.URL+"/opds/genres", map[string]string{"If-None-Match": tag})
	if resp.StatusCode != 200 || resp.Header.Get("ETag") == tag || !bytes.Contains(body, []byte("adventure")) {
		t.Fatal("stale validator")
	}
	write("config.json", "{}")
	eventually(t, func() bool { return !live.Current().Classified() })
	for _, path := range []string{"/", "/opds", "/api/books", "/books/" + id, "/opds/books"} {
		b := get(path)
		if strings.Contains(b, "adventure") || strings.Contains(b, "curated") || strings.Contains(b, "genres") {
			t.Fatalf("disabled classification leaked on %s", path)
		}
	}
	for _, path := range []string{"/opds/genres", "/?shelf=genres", "/api/books?shelf=genres"} {
		r, _ := request(t, client, "GET", ts.URL+path, nil)
		if r.StatusCode != 404 {
			t.Fatalf("disabled shelf %s: %d", path, r.StatusCode)
		}
	}
	if live.Current().SourceOpens() != 0 {
		t.Fatal("disable reopened books")
	}
}
