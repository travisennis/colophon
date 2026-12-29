package httpserver_test

import (
	"bytes"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
	"github.com/travisennis/colophon/internal/opds"
)

type regressionClock struct {
	t time.Time
}

func (c *regressionClock) now() time.Time { return c.t }

func startCachedHTTP(t *testing.T, dir, cacheBase string, clock *regressionClock) (*httptest.Server, *library.Library) {
	t.Helper()
	lib, err := library.Open(dir, library.WithCacheDir(cacheBase), library.WithClock(clock.now))
	if err != nil {
		t.Fatalf("open library: %v", err)
	}
	return httptest.NewServer(httpserver.New(lib)), lib
}

func stopCachedHTTP(t *testing.T, ts *httptest.Server, lib *library.Library) {
	t.Helper()
	ts.Close()
	if err := lib.Close(); err != nil {
		t.Fatal(err)
	}
}

func fetchNavigation(t *testing.T, ts *httptest.Server) atomFeed {
	t.Helper()
	resp, body := request(t, ts.Client(), http.MethodGet, ts.URL+"/opds", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/opds status = %d", resp.StatusCode)
	}
	var feed atomFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		t.Fatalf("parse navigation feed: %v\n%s", err, body)
	}
	return feed
}

func fetchAcquisition(t *testing.T, ts *httptest.Server) atomFeed {
	t.Helper()
	resp, body := request(t, ts.Client(), http.MethodGet, ts.URL+"/opds/books", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/opds/books status = %d", resp.StatusCode)
	}
	var feed atomFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		t.Fatalf("parse acquisition feed: %v\n%s", err, body)
	}
	return feed
}

func acquisitionHref(t *testing.T, entry atomEntry) string {
	t.Helper()
	link := findContentLink(t, entry.Links, opds.AcquisitionRelation)
	return link.Href
}

func entryWithID(feed atomFeed, id string) (atomEntry, bool) {
	for _, entry := range feed.Entries {
		if entry.ID == id {
			return entry, true
		}
	}
	return atomEntry{}, false
}

func downloadOK(t *testing.T, ts *httptest.Server, href string, want []byte) {
	t.Helper()
	url := resolveURL(t, ts.URL+"/opds/books", href)
	resp, body := request(t, ts.Client(), http.MethodGet, url, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download %s status = %d", href, resp.StatusCode)
	}
	if !bytes.Equal(body, want) {
		t.Fatalf("download %s bytes differ from fixture", href)
	}
}

func TestDuplicateCopyIdentityAcrossHTTPRestarts(t *testing.T) {
	data, err := epubtest.Build(epubtest.Book{
		Title:      "Duplicate Tale",
		Creators:   []string{"Same Author"},
		Identifier: "urn:isbn:9780000000001",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("copy appears and disappears", func(t *testing.T) {
		dir := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		clock := &regressionClock{t: time.Date(2024, 1, 10, 0, 0, 0, 0, time.UTC)}
		if err := os.WriteFile(filepath.Join(dir, "z-original.epub"), data, 0600); err != nil {
			t.Fatal(err)
		}

		ts, lib := startCachedHTTP(t, dir, cacheBase, clock)
		feed := fetchAcquisition(t, ts)
		if len(feed.Entries) != 1 {
			t.Fatalf("initial entries = %d", len(feed.Entries))
		}
		original := feed.Entries[0]
		originalID := original.ID
		originalHref := acquisitionHref(t, original)
		if originalID == "" || originalHref == "" {
			t.Fatalf("missing original ID/href: %+v", original)
		}
		downloadOK(t, ts, originalHref, data)
		stopCachedHTTP(t, ts, lib)

		clock.t = clock.t.Add(100 * time.Millisecond)
		if err := os.WriteFile(filepath.Join(dir, "a-copy.epub"), data, 0600); err != nil {
			t.Fatal(err)
		}
		ts, lib = startCachedHTTP(t, dir, cacheBase, clock)
		if opens := lib.SourceOpens(); opens != 1 {
			t.Fatalf("copy add opens = %d, want 1", opens)
		}
		feed = fetchAcquisition(t, ts)
		if len(feed.Entries) != 2 {
			t.Fatalf("entries with copy = %d, want 2", len(feed.Entries))
		}
		ids := map[string]bool{}
		for _, entry := range feed.Entries {
			ids[entry.ID] = true
		}
		if len(ids) != 2 {
			t.Fatalf("entry IDs not distinct: %+v", feed.Entries)
		}
		retained, ok := entryWithID(feed, originalID)
		if !ok {
			t.Fatalf("original Atom ID %q disappeared when copy appeared", originalID)
		}
		if got := acquisitionHref(t, retained); got != originalHref {
			t.Fatalf("original acquisition URL changed: %q -> %q", originalHref, got)
		}
		for _, entry := range feed.Entries {
			if entry.ID != originalID {
				downloadOK(t, ts, acquisitionHref(t, entry), data)
			}
		}
		downloadOK(t, ts, originalHref, data)
		stopCachedHTTP(t, ts, lib)

		clock.t = clock.t.Add(100 * time.Millisecond)
		if err := os.Remove(filepath.Join(dir, "a-copy.epub")); err != nil {
			t.Fatal(err)
		}
		ts, lib = startCachedHTTP(t, dir, cacheBase, clock)
		feed = fetchAcquisition(t, ts)
		if len(feed.Entries) != 1 || feed.Entries[0].ID != originalID {
			t.Fatalf("entries after copy removal = %+v", feed.Entries)
		}
		if got := acquisitionHref(t, feed.Entries[0]); got != originalHref {
			t.Fatalf("original URL after copy removal = %q, want %q", got, originalHref)
		}
		downloadOK(t, ts, originalHref, data)
		stopCachedHTTP(t, ts, lib)
	})

	t.Run("original is removed instead", func(t *testing.T) {
		dir := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		clock := &regressionClock{t: time.Date(2024, 1, 11, 0, 0, 0, 0, time.UTC)}
		if err := os.WriteFile(filepath.Join(dir, "z-original.epub"), data, 0600); err != nil {
			t.Fatal(err)
		}
		ts, lib := startCachedHTTP(t, dir, cacheBase, clock)
		feed := fetchAcquisition(t, ts)
		if len(feed.Entries) != 1 {
			t.Fatalf("initial entries = %d", len(feed.Entries))
		}
		originalID := feed.Entries[0].ID
		stopCachedHTTP(t, ts, lib)

		clock.t = clock.t.Add(100 * time.Millisecond)
		if err := os.WriteFile(filepath.Join(dir, "a-copy.epub"), data, 0600); err != nil {
			t.Fatal(err)
		}
		ts, lib = startCachedHTTP(t, dir, cacheBase, clock)
		feed = fetchAcquisition(t, ts)
		if len(feed.Entries) != 2 {
			t.Fatalf("entries = %d, want 2", len(feed.Entries))
		}
		var copyEntry atomEntry
		for _, entry := range feed.Entries {
			if entry.ID != originalID {
				copyEntry = entry
			}
		}
		if copyEntry.ID == "" || copyEntry.ID == originalID {
			t.Fatalf("copy entry = %+v, original = %q", copyEntry, originalID)
		}
		copyID := copyEntry.ID
		copyHref := acquisitionHref(t, copyEntry)
		stopCachedHTTP(t, ts, lib)

		clock.t = clock.t.Add(100 * time.Millisecond)
		if err := os.Remove(filepath.Join(dir, "z-original.epub")); err != nil {
			t.Fatal(err)
		}
		ts, lib = startCachedHTTP(t, dir, cacheBase, clock)
		feed = fetchAcquisition(t, ts)
		if len(feed.Entries) != 1 || feed.Entries[0].ID != copyID {
			t.Fatalf("surviving copy entries = %+v, want ID %q", feed.Entries, copyID)
		}
		if got := acquisitionHref(t, feed.Entries[0]); got != copyHref {
			t.Fatalf("surviving copy URL = %q, want %q", got, copyHref)
		}
		downloadOK(t, ts, copyHref, data)
		oldURL := resolveURL(t, ts.URL+"/opds/books", "/books/"+originalID+"/download")
		resp, _ := request(t, ts.Client(), http.MethodGet, oldURL, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("removed original URL status = %d, want 404", resp.StatusCode)
		}
		stopCachedHTTP(t, ts, lib)
	})
}

type feedFreshness struct {
	root  string
	all   string
	books string
}

func fetchFreshness(t *testing.T, ts *httptest.Server) feedFreshness {
	t.Helper()
	nav := fetchNavigation(t, ts)
	if len(nav.Entries) != 5 {
		t.Fatalf("navigation entries = %d, want 5", len(nav.Entries))
	}
	booksFeed := fetchAcquisition(t, ts)
	return feedFreshness{root: nav.Updated, all: nav.Entries[0].Updated, books: booksFeed.Updated}
}

func assertFreshness(t *testing.T, got feedFreshness, want time.Time, previous *feedFreshness) {
	t.Helper()
	wantString := want.UTC().Format(time.RFC3339Nano)
	if got.root != wantString || got.all != wantString || got.books != wantString {
		t.Fatalf("updated values = root %q, All Books %q, books %q; want all %q",
			got.root, got.all, got.books, wantString)
	}
	for name, value := range map[string]string{"root": got.root, "All Books": got.all, "books": got.books} {
		parsed, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			t.Fatalf("%s updated %q is not RFC3339: %v", name, value, err)
		}
		if !parsed.Equal(want) {
			t.Fatalf("%s updated = %v, want %v", name, parsed, want)
		}
	}
	if previous != nil {
		if got.root == previous.root || got.all == previous.all || got.books == previous.books {
			t.Fatalf("serialized updated did not advance: before %+v after %+v", *previous, got)
		}
	}
}

func assertFreshnessUnchanged(t *testing.T, got, want feedFreshness) {
	t.Helper()
	if got != want {
		t.Fatalf("updated values changed on unchanged restart: got %+v, want %+v", got, want)
	}
}

func writeTimedBook(t *testing.T, dir, name string, mtime time.Time, book epubtest.Book) {
	t.Helper()
	writeBook(t, dir, name, book)
	path := filepath.Join(dir, name)
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestFeedFreshnessAdvancesAcrossRestarts(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "library")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cacheBase := filepath.Join(t.TempDir(), "cache")
	base := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	clock := &regressionClock{t: base}

	// Empty library creation time is a real committed timestamp.
	ts, lib := startCachedHTTP(t, dir, cacheBase, clock)
	initial := fetchFreshness(t, ts)
	if initial.root == "1970-01-01T00:00:00Z" || initial.all == "1970-01-01T00:00:00Z" || initial.books == "1970-01-01T00:00:00Z" {
		t.Fatalf("empty library used epoch: %+v", initial)
	}
	if feed := fetchAcquisition(t, ts); len(feed.Entries) != 0 {
		t.Fatalf("empty library entries = %d", len(feed.Entries))
	}
	assertFreshness(t, initial, base, nil)
	stopCachedHTTP(t, ts, lib)

	// Add the newest book first, then an older book; each commit advances within
	// the same second because the serialized clock keeps subsecond precision.
	clock.t = base.Add(100 * time.Millisecond)
	writeTimedBook(t, dir, "newest.epub", time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC), epubtest.Book{Title: "Newest Book"})
	ts, lib = startCachedHTTP(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 1 {
		t.Fatalf("first add opens = %d, want 1", opens)
	}
	s1 := fetchFreshness(t, ts)
	assertFreshness(t, s1, clock.t, &initial)
	stopCachedHTTP(t, ts, lib)

	clock.t = base.Add(200 * time.Millisecond)
	writeTimedBook(t, dir, "older.epub", time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC), epubtest.Book{Title: "Older Book"})
	ts, lib = startCachedHTTP(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 1 {
		t.Fatalf("older add opens = %d, want 1", opens)
	}
	s2 := fetchFreshness(t, ts)
	assertFreshness(t, s2, clock.t, &s1)
	feedAfterOlder := fetchAcquisition(t, ts)
	entryUpdated := map[string]string{}
	for _, entry := range feedAfterOlder.Entries {
		entryUpdated[entry.Title] = entry.Updated
	}
	if got := entryUpdated["Newest Book"]; got != (base.Add(100 * time.Millisecond)).Format(time.RFC3339Nano) {
		t.Fatalf("unchanged Newest entry updated = %q", got)
	}
	if got := entryUpdated["Older Book"]; got != clock.t.Format(time.RFC3339Nano) {
		t.Fatalf("new Older entry updated = %q, want %q", got, clock.t.Format(time.RFC3339Nano))
	}
	stopCachedHTTP(t, ts, lib)

	clock.t = base.Add(300 * time.Millisecond)
	writeTimedBook(t, dir, "middle.epub", time.Date(2010, 1, 5, 0, 0, 0, 0, time.UTC), epubtest.Book{Title: "Middle Book"})
	ts, lib = startCachedHTTP(t, dir, cacheBase, clock)
	s3 := fetchFreshness(t, ts)
	assertFreshness(t, s3, clock.t, &s2)
	stopCachedHTTP(t, ts, lib)

	// Unchanged restart advances the controlled clock but not the catalog time.
	clock.t = base.Add(400 * time.Millisecond)
	ts, lib = startCachedHTTP(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 0 {
		t.Fatalf("unchanged restart opens = %d, want 0", opens)
	}
	unchanged := fetchFreshness(t, ts)
	assertFreshnessUnchanged(t, unchanged, s3)
	stopCachedHTTP(t, ts, lib)

	// A failed scan must leave the committed timestamp untouched.
	clock.t = base.Add(500 * time.Millisecond)
	moved := filepath.Join(parent, "moved")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if failed, err := library.Open(dir, library.WithCacheDir(cacheBase), library.WithClock(clock.now)); err == nil {
		_ = failed.Close()
		t.Fatal("Open accepted a changed empty root")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, dir); err != nil {
		t.Fatal(err)
	}
	clock.t = base.Add(600 * time.Millisecond)
	ts, lib = startCachedHTTP(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 0 {
		t.Fatalf("post-failure restart opens = %d, want 0", opens)
	}
	afterFailure := fetchFreshness(t, ts)
	assertFreshnessUnchanged(t, afterFailure, s3)
	stopCachedHTTP(t, ts, lib)

	// Removing an older book advances the feed while newer entries remain.
	clock.t = base.Add(700 * time.Millisecond)
	if err := os.Remove(filepath.Join(dir, "older.epub")); err != nil {
		t.Fatal(err)
	}
	ts, lib = startCachedHTTP(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 0 {
		t.Fatalf("older removal opens = %d, want 0", opens)
	}
	s7 := fetchFreshness(t, ts)
	assertFreshness(t, s7, clock.t, &s3)
	if feed := fetchAcquisition(t, ts); len(feed.Entries) != 2 {
		t.Fatalf("entries after older removal = %d, want 2", len(feed.Entries))
	}
	stopCachedHTTP(t, ts, lib)

	// Deleting the newest book advances the feed even though the remaining book
	// has an older filesystem modification time.
	clock.t = base.Add(800 * time.Millisecond)
	if err := os.Remove(filepath.Join(dir, "newest.epub")); err != nil {
		t.Fatal(err)
	}
	ts, lib = startCachedHTTP(t, dir, cacheBase, clock)
	s8 := fetchFreshness(t, ts)
	assertFreshness(t, s8, clock.t, &s7)
	if feed := fetchAcquisition(t, ts); len(feed.Entries) != 1 || feed.Entries[0].Title != "Middle Book" {
		t.Fatalf("entries after newest removal = %+v", feed.Entries)
	}
	stopCachedHTTP(t, ts, lib)

	// Deleting the last book commits a valid empty catalog with a new timestamp.
	clock.t = base.Add(900 * time.Millisecond)
	if err := os.Remove(filepath.Join(dir, "middle.epub")); err != nil {
		t.Fatal(err)
	}
	ts, lib = startCachedHTTP(t, dir, cacheBase, clock)
	s9 := fetchFreshness(t, ts)
	assertFreshness(t, s9, clock.t, &s8)
	if feed := fetchAcquisition(t, ts); len(feed.Entries) != 0 {
		t.Fatalf("entries after last removal = %d", len(feed.Entries))
	}
	stopCachedHTTP(t, ts, lib)
}
