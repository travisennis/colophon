package httpserver_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
	"github.com/travisennis/colophon/internal/opds"
	"github.com/travisennis/colophon/internal/readershelf"
)

func TestReaderWorkflow(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	if err := readershelf.Write(dir, false); err != nil {
		t.Fatal(err)
	}
	live := library.NewLive()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- live.Run(ctx, dir, 20*time.Millisecond, io.Discard, library.WithCacheDir(cache)) }()
	ts := httptest.NewServer(httpserver.NewLive(live))
	t.Cleanup(func() {
		ts.Close()
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	client := ts.Client()
	eventually(t, func() bool {
		resp, _ := request(t, client, http.MethodGet, ts.URL+"/readyz", nil)
		return resp.StatusCode == http.StatusOK
	})

	rootURL := ts.URL + "/opds"
	root := browseGetFeed(t, client, rootURL, opds.NavigationMediaType)
	checkAtomFeed(t, root)
	if len(root.Entries) == 0 || root.Entries[0].Title != "All Books" {
		t.Fatalf("navigation entries = %+v", root.Entries)
	}
	allBooks := root.Entries[0]
	booksURL := resolveURL(t, rootURL, findLink(t, allBooks.Links, opds.SubsectionRelation, opds.AcquisitionMediaType).Href)
	first := browseGetFeed(t, client, booksURL, opds.AcquisitionMediaType)
	checkAtomFeed(t, first)
	next := findLink(t, first.Links, "next", opds.AcquisitionMediaType)
	secondURL := resolveURL(t, booksURL, next.Href)
	if u, err := url.Parse(secondURL); err != nil || u.Query().Get("page") != "2" {
		t.Fatalf("next link %q resolved to %q", next.Href, secondURL)
	}
	second := browseGetFeed(t, client, secondURL, opds.AcquisitionMediaType)
	checkAtomFeed(t, second)
	previous := findLink(t, second.Links, "previous", opds.AcquisitionMediaType)
	if got := resolveURL(t, secondURL, previous.Href); got != booksURL {
		t.Fatalf("previous link %q resolved to %q, want %q", previous.Href, got, booksURL)
	}

	titles, ids := map[string]bool{}, map[string]bool{}
	var beacon31 atomEntry
	for _, feed := range []atomFeed{first, second} {
		for _, e := range feed.Entries {
			if titles[e.Title] || ids[e.ID] {
				t.Fatalf("duplicate entry %q (%s)", e.Title, e.ID)
			}
			titles[e.Title], ids[e.ID] = true, true
			if e.Title == "Beacon 31" {
				beacon31 = e
			}
		}
	}
	if len(first.Entries) != library.DefaultLimit || len(second.Entries) != 32-library.DefaultLimit {
		t.Fatalf("page sizes = %d and %d", len(first.Entries), len(second.Entries))
	}
	for i := 1; i <= 32; i++ {
		if title := fmt.Sprintf("Beacon %02d", i); !titles[title] {
			t.Fatalf("missing %q", title)
		}
	}

	thumb := findLink(t, beacon31.Links, thumbnailRelation, "image/jpeg")
	_, bounds := fetchImage(t, client, resolveURL(t, secondURL, thumb.Href))
	if bounds.Empty() || bounds.Dx() > 160 || bounds.Dy() > 160 {
		t.Fatalf("thumbnail bounds = %v", bounds)
	}
	acquisition := findLink(t, beacon31.Links, opds.AcquisitionRelation, library.EPUBMediaType)
	resp, downloaded := request(t, client, http.MethodGet, resolveURL(t, secondURL, acquisition.Href), nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != library.EPUBMediaType {
		t.Fatalf("download = %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	onDisk, err := os.ReadFile(filepath.Join(dir, "beacon-31.epub"))
	if err != nil || !bytes.Equal(downloaded, onDisk) {
		t.Fatalf("downloaded bytes differ from beacon-31.epub: %v", err)
	}
	checkChapter(t, downloaded, "The lighthouse flashes twice.")

	searchURL := resolveURL(t, rootURL, findLink(t, root.Links, "search", opds.SearchMediaType).Href)
	resp, raw := request(t, client, http.MethodGet, searchURL, nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != opds.SearchMediaType {
		t.Fatalf("search description = %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var desc struct {
		XMLName xml.Name `xml:"http://a9.com/-/spec/opensearch/1.1/ OpenSearchDescription"`
		URL     struct {
			Template string `xml:"template,attr"`
			Type     string `xml:"type,attr"`
		} `xml:"Url"`
	}
	if err := xml.Unmarshal(raw, &desc); err != nil || desc.URL.Type != opds.AcquisitionMediaType || !strings.Contains(desc.URL.Template, "{searchTerms}") {
		t.Fatalf("search description = %s (%v)", raw, err)
	}
	query := strings.Replace(desc.URL.Template, "{searchTerms}", url.QueryEscape("Beacon 31"), 1)
	results := browseGetFeed(t, client, resolveURL(t, searchURL, query), opds.AcquisitionMediaType)
	checkAtomFeed(t, results)
	if len(results.Entries) != 1 || results.Entries[0].ID != beacon31.ID {
		t.Fatalf("search entries = %+v, want Beacon 31 ID %q", results.Entries, beacon31.ID)
	}

	if err := readershelf.Write(dir, true); err != nil {
		t.Fatal(err)
	}
	var recentURL string
	for _, entry := range root.Entries {
		if entry.Title == "Recently Added" {
			recentURL = resolveURL(t, rootURL, findLink(t, entry.Links, opds.SubsectionRelation, opds.AcquisitionMediaType).Href)
		}
	}
	if recentURL == "" {
		t.Fatal("missing Recently Added link")
	}
	var recent atomFeed
	eventually(t, func() bool {
		recent = browseGetFeed(t, client, recentURL, opds.AcquisitionMediaType)
		return len(recent.Entries) > 0 && recent.Entries[0].Title == "Beacon 33"
	})
	checkAtomFeed(t, recent)
	oldTime, _ := time.Parse(time.RFC3339Nano, first.Updated)
	newTime, _ := time.Parse(time.RFC3339Nano, recent.Updated)
	if !newTime.After(oldTime) {
		t.Fatal("catalog update time did not advance")
	}
	refreshed := browseGetFeed(t, client, secondURL, opds.AcquisitionMediaType)
	if len(refreshed.Entries) != 3 || refreshed.Entries[0].ID != beacon31.ID || refreshed.Entries[0].Updated != beacon31.Updated {
		t.Fatal("refresh changed a previously indexed book")
	}
}

func checkAtomFeed(t *testing.T, feed atomFeed) {
	t.Helper()
	if feed.XMLName.Space != atomNamespace || feed.Author.Name == "" {
		t.Fatalf("feed namespace %q, author %q", feed.XMLName.Space, feed.Author.Name)
	}
	checkIDTime(t, feed.ID, feed.Updated)
	for _, e := range feed.Entries {
		checkIDTime(t, e.ID, e.Updated)
	}
}

func checkIDTime(t *testing.T, id, updated string) {
	t.Helper()
	if _, err := time.Parse(time.RFC3339Nano, updated); err != nil || !strings.HasSuffix(updated, "Z") {
		t.Fatalf("timestamp %q is not UTC RFC3339: %v", updated, err)
	}
	u, err := url.Parse(id)
	if err != nil || !u.IsAbs() || !strings.HasPrefix(id, "urn:colophon:") {
		t.Fatalf("ID %q is not an absolute Colophon URN", id)
	}
}

func checkChapter(t *testing.T, data []byte, want string) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	rc, err := zr.Open("OEBPS/chapter.xhtml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rc.Close() }()
	body, err := io.ReadAll(rc)
	if err != nil || !bytes.Contains(body, []byte(want)) {
		t.Fatalf("chapter.xhtml does not contain %q: %v", want, err)
	}
}
