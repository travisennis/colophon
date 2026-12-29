package httpserver_test

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
	"github.com/travisennis/colophon/internal/opds"
)

const atomNamespace = "http://www.w3.org/2005/Atom"

type atomFeed struct {
	XMLName xml.Name `xml:"http://www.w3.org/2005/Atom feed"`
	ID      string   `xml:"id"`
	Title   string   `xml:"title"`
	Updated string   `xml:"updated"`
	Author  struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Links   []atomLink  `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

type atomLink struct {
	Rel    string `xml:"rel,attr"`
	Href   string `xml:"href,attr"`
	Type   string `xml:"type,attr"`
	Length int64  `xml:"length,attr"`
}

type atomEntry struct {
	Title   string `xml:"title"`
	ID      string `xml:"id"`
	Updated string `xml:"updated"`
	Authors []struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Content string     `xml:"content"`
	Summary string     `xml:"summary"`
	Links   []atomLink `xml:"link"`
}

func TestFollowNavigationToBookDownload(t *testing.T) {
	dir := t.TempDir()
	original := writeBook(t, dir, "unrelated-shelf-173.epub", epubtest.Book{
		Title:      "Cats & Dogs",
		Creators:   []string{"Ada Lovelace", "Grace Hopper"},
		Identifier: "urn:isbn:9780000000000",
	})
	ts, lib := startServer(t, dir)
	client := ts.Client()
	book := lib.List()[0]

	// Follow the navigation feed to the acquisition feed.
	resp, navBody := request(t, client, http.MethodGet, ts.URL+"/opds", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/opds status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != opds.NavigationMediaType {
		t.Fatalf("/opds content type = %q", got)
	}
	var nav atomFeed
	if err := xml.Unmarshal(navBody, &nav); err != nil {
		t.Fatalf("parse navigation feed: %v\n%s", err, navBody)
	}
	if nav.XMLName.Space != atomNamespace {
		t.Fatalf("feed namespace = %q", nav.XMLName.Space)
	}
	if nav.Author.Name == "" {
		t.Fatal("missing feed author")
	}
	navLink := findLink(t, nav.Links, "self", opds.NavigationMediaType)
	if navLink.Href != "/opds" {
		t.Fatalf("self href = %q", navLink.Href)
	}
	findLink(t, nav.Links, "start", opds.NavigationMediaType)
	if len(nav.Entries) != 5 {
		t.Fatalf("navigation entries = %d", len(nav.Entries))
	}
	subsection := findContentLink(t, nav.Entries[0].Links, "subsection")
	if subsection.Type != opds.AcquisitionMediaType {
		t.Fatalf("subsection type = %q", subsection.Type)
	}

	booksURL := resolveURL(t, ts.URL+"/opds", subsection.Href)
	resp, booksBody := request(t, client, http.MethodGet, booksURL, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/opds/books status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != opds.AcquisitionMediaType {
		t.Fatalf("/opds/books content type = %q", got)
	}
	var books atomFeed
	if err := xml.Unmarshal(booksBody, &books); err != nil {
		t.Fatalf("parse acquisition feed: %v\n%s", err, booksBody)
	}
	if len(books.Entries) != 1 {
		t.Fatalf("acquisition entries = %d", len(books.Entries))
	}
	entry := books.Entries[0]
	if entry.Title != "Cats & Dogs" || entry.ID != book.ID {
		t.Fatalf("entry = %+v", entry)
	}
	if _, err := time.Parse(time.RFC3339, entry.Updated); err != nil {
		t.Fatalf("entry updated = %q: %v", entry.Updated, err)
	}
	if len(entry.Authors) != 2 || entry.Authors[0].Name != "Ada Lovelace" || entry.Authors[1].Name != "Grace Hopper" {
		t.Fatalf("entry authors = %+v", entry.Authors)
	}
	findLink(t, books.Links, "self", opds.AcquisitionMediaType)
	findLink(t, books.Links, "start", opds.NavigationMediaType)
	acquisition := findContentLink(t, entry.Links, opds.AcquisitionRelation)
	if acquisition.Type != library.EPUBMediaType {
		t.Fatalf("acquisition type = %q", acquisition.Type)
	}
	if acquisition.Length != int64(len(original)) {
		t.Fatalf("acquisition length = %d, want %d", acquisition.Length, len(original))
	}

	// Download the original bytes through the acquisition link.
	downloadURL := resolveURL(t, booksURL, acquisition.Href)
	resp, downloaded := request(t, client, http.MethodGet, downloadURL, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != library.EPUBMediaType {
		t.Fatalf("download content type = %q", got)
	}
	disposition := resp.Header.Get("Content-Disposition")
	if !strings.HasPrefix(disposition, "attachment; ") || !strings.Contains(disposition, "unrelated-shelf-173.epub") {
		t.Fatalf("content disposition = %q", disposition)
	}
	if !bytes.Equal(downloaded, original) {
		t.Fatal("downloaded bytes differ from fixture")
	}

	// HEAD returns metadata without a body.
	resp, headBody := request(t, client, http.MethodHead, downloadURL, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD status = %d", resp.StatusCode)
	}
	if len(headBody) != 0 {
		t.Fatalf("HEAD body length = %d", len(headBody))
	}
	if resp.ContentLength != int64(len(original)) {
		t.Fatalf("HEAD content length = %d, want %d", resp.ContentLength, len(original))
	}
	if got := resp.Header.Get("Content-Type"); got != library.EPUBMediaType {
		t.Fatalf("HEAD content type = %q", got)
	}

	// Byte ranges return 206 with the requested slice.
	resp, partial := request(t, client, http.MethodGet, downloadURL, map[string]string{"Range": "bytes=0-9"})
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("range status = %d", resp.StatusCode)
	}
	wantRange := fmt.Sprintf("bytes 0-9/%d", len(original))
	if got := resp.Header.Get("Content-Range"); got != wantRange {
		t.Fatalf("content range = %q, want %q", got, wantRange)
	}
	if !bytes.Equal(partial, original[:10]) {
		t.Fatalf("partial bytes = %q, want %q", partial, original[:10])
	}

	// Conditional GET using the validator returns 304.
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	resp, notModified := request(t, client, http.MethodGet, downloadURL, map[string]string{"If-None-Match": etag})
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional status = %d", resp.StatusCode)
	}
	if len(notModified) != 0 {
		t.Fatalf("conditional body = %q", notModified)
	}
}

func TestCreatorlessAcquisitionEntrySatisfiesAtomRequirement(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "anonymous.epub", epubtest.Book{Title: "Anonymous Book"})
	ts, _ := startServer(t, dir)

	resp, raw := request(t, ts.Client(), http.MethodGet, ts.URL+"/opds/books", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/opds/books status = %d", resp.StatusCode)
	}
	var feed atomFeed
	if err := xml.Unmarshal(raw, &feed); err != nil {
		t.Fatalf("parse acquisition feed: %v\n%s", err, raw)
	}
	if len(feed.Entries) != 1 {
		t.Fatalf("entries = %d", len(feed.Entries))
	}
	entry := feed.Entries[0]
	if len(entry.Authors) != 0 {
		t.Fatalf("authors = %+v, want none", entry.Authors)
	}
	if strings.TrimSpace(entry.Content) == "" && !hasAlternateLink(entry.Links) {
		t.Fatalf("entry has neither content nor alternate link: %+v", entry)
	}
	if strings.TrimSpace(entry.Content) == "" {
		t.Fatalf("content = %q, want text content", entry.Content)
	}
}

func hasAlternateLink(links []atomLink) bool {
	for _, link := range links {
		if link.Rel == "alternate" {
			return true
		}
	}
	return false
}

func TestEmptyDirectoryFeedsAndUnknownIDs(t *testing.T) {
	ts, _ := startServer(t, t.TempDir())
	client := ts.Client()

	resp, navBody := request(t, client, http.MethodGet, ts.URL+"/opds", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/opds status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != opds.NavigationMediaType {
		t.Fatalf("/opds content type = %q", got)
	}
	var nav atomFeed
	if err := xml.Unmarshal(navBody, &nav); err != nil {
		t.Fatalf("parse navigation feed: %v", err)
	}
	if len(nav.Entries) != 5 || !strings.Contains(nav.Entries[0].Content, "0 books") {
		t.Fatalf("navigation entries = %+v", nav.Entries)
	}

	resp, booksBody := request(t, client, http.MethodGet, ts.URL+"/opds/books", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/opds/books status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != opds.AcquisitionMediaType {
		t.Fatalf("/opds/books content type = %q", got)
	}
	var books atomFeed
	if err := xml.Unmarshal(booksBody, &books); err != nil {
		t.Fatalf("parse acquisition feed: %v", err)
	}
	if len(books.Entries) != 0 {
		t.Fatalf("acquisition entries = %d", len(books.Entries))
	}
	if _, err := time.Parse(time.RFC3339, books.Updated); err != nil {
		t.Fatalf("feed updated = %q: %v", books.Updated, err)
	}

	resp, headBody := request(t, client, http.MethodHead, ts.URL+"/opds/books", nil)
	if resp.StatusCode != http.StatusOK || len(headBody) != 0 {
		t.Fatalf("HEAD feed status = %d, body = %d bytes", resp.StatusCode, len(headBody))
	}
	if resp.Header.Get("Content-Length") != strconv.Itoa(len(booksBody)) {
		t.Fatalf("HEAD feed content length = %q, want %d", resp.Header.Get("Content-Length"), len(booksBody))
	}

	for _, path := range []string{
		"/books/urn:colophon:edition:unknown/download",
		"/books/does-not-exist/download",
		"/missing",
		"/book.epub",
		"/opds/unknown",
	} {
		resp, _ := request(t, client, http.MethodGet, ts.URL+path, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", path, resp.StatusCode)
		}
	}
	for _, path := range []string{"/opds", "/books/anything/download"} {
		resp, _ := request(t, client, http.MethodPost, ts.URL+path, nil)
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("POST %s status = %d, want 405", path, resp.StatusCode)
		}
	}
}

func TestEscapedXMLAndBrokenSiblingLeavesValidBookUsable(t *testing.T) {
	dir := t.TempDir()
	original := writeBook(t, dir, "unrelated-42.epub", epubtest.Book{
		Title:    `Tom & <script>alert("x")</script>`,
		Creators: []string{`Ada & <b> Lovelace`},
	})
	if err := os.WriteFile(filepath.Join(dir, "broken.epub"), []byte("not an epub"), 0600); err != nil {
		t.Fatal(err)
	}
	ts, lib := startServer(t, dir)
	client := ts.Client()

	warnings := lib.Warnings()
	if len(warnings) != 1 || warnings[0].Name != "broken.epub" {
		t.Fatalf("warnings = %+v", warnings)
	}

	resp, raw := request(t, client, http.MethodGet, ts.URL+"/opds/books", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/opds/books status = %d", resp.StatusCode)
	}
	if bytes.Contains(raw, []byte("<script>")) || bytes.Contains(raw, []byte("<b>")) {
		t.Fatalf("unescaped markup in feed:\n%s", raw)
	}
	if !bytes.Contains(raw, []byte("&lt;script&gt;")) || !bytes.Contains(raw, []byte("&amp;")) {
		t.Fatalf("expected escaped text:\n%s", raw)
	}
	var feed atomFeed
	if err := xml.Unmarshal(raw, &feed); err != nil {
		t.Fatalf("parse acquisition feed: %v\n%s", err, raw)
	}
	if len(feed.Entries) != 1 {
		t.Fatalf("entries = %d", len(feed.Entries))
	}
	entry := feed.Entries[0]
	if entry.Title != `Tom & <script>alert("x")</script>` {
		t.Fatalf("title = %q", entry.Title)
	}
	if len(entry.Authors) != 1 || entry.Authors[0].Name != `Ada & <b> Lovelace` {
		t.Fatalf("authors = %+v", entry.Authors)
	}
	acquisition := findContentLink(t, entry.Links, opds.AcquisitionRelation)
	resp, body := request(t, client, http.MethodGet, resolveURL(t, ts.URL+"/opds/books", acquisition.Href), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download status = %d", resp.StatusCode)
	}
	if !bytes.Equal(body, original) {
		t.Fatal("downloaded bytes differ from fixture")
	}
}

func TestSymlinkReplacementNeverServesTarget(t *testing.T) {
	dir := t.TempDir()
	original := writeBook(t, dir, "good.epub", epubtest.Book{Title: "Good Book"})
	targetBytes := writeBook(t, dir, "target.epub", epubtest.Book{Title: "Target Book"})
	ts, lib := startServer(t, dir)
	client := ts.Client()

	var goodID, targetID string
	for _, book := range lib.List() {
		switch book.Filename {
		case "good.epub":
			goodID = book.ID
		case "target.epub":
			targetID = book.ID
		}
	}
	if goodID == "" || targetID == "" {
		t.Fatal("missing fixture IDs")
	}
	goodURL := ts.URL + "/books/" + url.PathEscape(goodID) + "/download"

	outsideDir := t.TempDir()
	secret := []byte("SECRET_TARGET_BYTES")
	outside := filepath.Join(outsideDir, "secret.epub")
	if err := os.WriteFile(outside, secret, 0600); err != nil {
		t.Fatal(err)
	}

	goodPath := filepath.Join(dir, "good.epub")
	for _, target := range []string{"target.epub", outside} {
		if err := os.Remove(goodPath); err != nil {
			t.Fatal(err)
		}
		linkTarget := filepath.Join(dir, target)
		if filepath.IsAbs(target) {
			linkTarget = target
		}
		if err := os.Symlink(linkTarget, goodPath); err != nil {
			t.Fatal(err)
		}
		resp, body := request(t, client, http.MethodGet, goodURL, nil)
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("symlink to %q status = %d, want 503", target, resp.StatusCode)
		}
		if bytes.Contains(body, targetBytes) || bytes.Contains(body, secret) {
			t.Fatalf("served symlink target bytes for %q", target)
		}
		if bytes.Equal(body, original) {
			t.Fatalf("served original bytes through symlink for %q", target)
		}
	}

	// The untouched sibling is still downloadable.
	resp, body := request(t, client, http.MethodGet, ts.URL+"/books/"+url.PathEscape(targetID)+"/download", nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, targetBytes) {
		t.Fatalf("sibling download status = %d, equal = %v", resp.StatusCode, bytes.Equal(body, targetBytes))
	}
}

func TestStaleDownloadReturns503ForAllRequests(t *testing.T) {
	dir := t.TempDir()
	original := writeBook(t, dir, "book.epub", epubtest.Book{Title: "Original Book"})
	ts, lib := startServer(t, dir)
	client := ts.Client()
	book := lib.List()[0]
	downloadURL := ts.URL + "/books/" + url.PathEscape(book.ID) + "/download"

	resp, body := request(t, client, http.MethodGet, downloadURL, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, original) {
		t.Fatalf("initial download status = %d, equal = %v", resp.StatusCode, bytes.Equal(body, original))
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}

	path := filepath.Join(dir, "book.epub")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := append([]byte(nil), original...)
	changed[len(changed)/2] ^= 0xff
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(changed, 0); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		t.Fatal("test setup did not preserve size and modification time")
	}
	if bytes.Equal(changed, original) {
		t.Fatal("test setup did not change content")
	}

	requests := []struct {
		name    string
		method  string
		headers map[string]string
	}{
		{name: "GET", method: http.MethodGet},
		{name: "conditional", method: http.MethodGet, headers: map[string]string{"If-None-Match": etag}},
		{name: "HEAD", method: http.MethodHead},
		{name: "range", method: http.MethodGet, headers: map[string]string{"Range": "bytes=0-9"}},
		{name: "range conditional", method: http.MethodGet, headers: map[string]string{"Range": "bytes=0-9", "If-Range": etag}},
	}
	for _, tc := range requests {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := request(t, client, tc.method, downloadURL, tc.headers)
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
			}
			if got := resp.Header.Get("Retry-After"); got != "5" {
				t.Fatalf("Retry-After = %q, want 5", got)
			}
			if bytes.Equal(body, changed) || bytes.Equal(body, original) {
				t.Fatal("served source bytes for stale file")
			}
		})
	}
}

func TestDownloadDispositionAndRangeDetails(t *testing.T) {
	dir := t.TempDir()
	name := `böök & "tale".epub`
	original := writeBook(t, dir, name, epubtest.Book{Title: "Unicode Name"})
	ts, lib := startServer(t, dir)
	client := ts.Client()
	book := lib.List()[0]
	downloadURL := ts.URL + "/books/" + url.PathEscape(book.ID) + "/download"

	resp, _ := request(t, client, http.MethodGet, downloadURL, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("download status = %d", resp.StatusCode)
	}
	wantDisposition := `attachment; filename="b__k & _tale_.epub"; filename*=UTF-8''b%C3%B6%C3%B6k%20&%20%22tale%22.epub`
	if got := resp.Header.Get("Content-Disposition"); got != wantDisposition {
		t.Fatalf("content disposition = %q, want %q", got, wantDisposition)
	}
	if strings.ContainsAny(resp.Header.Get("Content-Disposition"), "\r\n") {
		t.Fatal("content disposition contains control characters")
	}
	etag := resp.Header.Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, `"`) {
		t.Fatalf("etag = %q", etag)
	}

	// Weak validator comparison is accepted for If-None-Match.
	resp, body := request(t, client, http.MethodGet, downloadURL, map[string]string{"If-None-Match": "W/" + etag})
	if resp.StatusCode != http.StatusNotModified || len(body) != 0 {
		t.Fatalf("weak conditional status = %d, body = %d", resp.StatusCode, len(body))
	}

	resp, body = request(t, client, http.MethodGet, downloadURL, map[string]string{"Range": "bytes=5-14"})
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("range status = %d", resp.StatusCode)
	}
	wantRange := fmt.Sprintf("bytes 5-14/%d", len(original))
	if got := resp.Header.Get("Content-Range"); got != wantRange {
		t.Fatalf("content range = %q, want %q", got, wantRange)
	}
	if !bytes.Equal(body, original[5:15]) {
		t.Fatalf("range body = %q, want %q", body, original[5:15])
	}
	if got := resp.Header.Get("Accept-Ranges"); got != "bytes" {
		t.Fatalf("accept ranges = %q", got)
	}

	resp, _ = request(t, client, http.MethodGet, downloadURL, map[string]string{"Range": fmt.Sprintf("bytes=%d-", len(original))})
	if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("unsatisfiable range status = %d", resp.StatusCode)
	}
}

func TestFeedOrderingByTitleThenID(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "z.epub", epubtest.Book{Title: "alpha"})
	writeBook(t, dir, "a.epub", epubtest.Book{Title: "Beta"})
	writeBook(t, dir, "m.epub", epubtest.Book{Title: "beta"})
	ts, _ := startServer(t, dir)
	resp, raw := request(t, ts.Client(), http.MethodGet, ts.URL+"/opds/books", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var feed atomFeed
	if err := xml.Unmarshal(raw, &feed); err != nil {
		t.Fatal(err)
	}
	if len(feed.Entries) != 3 {
		t.Fatalf("entries = %d", len(feed.Entries))
	}
	// The ZIP bytes determine which spelling has the smaller edition ID.
	a, b := feed.Entries[1].Title, feed.Entries[2].Title
	validPair := (a == "Beta" && b == "beta") || (a == "beta" && b == "Beta")
	if feed.Entries[0].Title != "alpha" || !validPair {
		t.Fatalf("titles = %q, %q, %q", feed.Entries[0].Title, feed.Entries[1].Title, feed.Entries[2].Title)
	}
	if feed.Entries[1].ID >= feed.Entries[2].ID {
		t.Fatalf("tie-breaker not ascending by ID: %q, %q", feed.Entries[1].ID, feed.Entries[2].ID)
	}
}

func startServer(t *testing.T, dir string) (*httptest.Server, *library.Library) {
	t.Helper()
	lib, err := library.Open(dir, library.WithCacheDir(filepath.Join(t.TempDir(), "cache")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lib.Close() })
	ts := httptest.NewServer(httpserver.New(lib))
	t.Cleanup(ts.Close)
	return ts, lib
}

func writeBook(t *testing.T, dir, name string, book epubtest.Book) []byte {
	t.Helper()
	data, err := epubtest.Build(book)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	return data
}

func request(t *testing.T, client *http.Client, method, target string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func resolveURL(t *testing.T, base, href string) string {
	t.Helper()
	baseURL, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := url.Parse(href)
	if err != nil {
		t.Fatal(err)
	}
	return baseURL.ResolveReference(ref).String()
}

func findLink(t *testing.T, links []atomLink, rel, mediaType string) atomLink {
	t.Helper()
	for _, link := range links {
		if link.Rel == rel && link.Type == mediaType {
			return link
		}
	}
	t.Fatalf("missing link rel=%q type=%q in %+v", rel, mediaType, links)
	return atomLink{}
}

func findContentLink(t *testing.T, links []atomLink, rel string) atomLink {
	t.Helper()
	for _, link := range links {
		if link.Rel == rel {
			if link.Href == "" {
				t.Fatalf("link rel=%q has empty href", rel)
			}
			return link
		}
	}
	t.Fatalf("missing link rel=%q in %+v", rel, links)
	return atomLink{}
}
