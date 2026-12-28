package httpserver_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func startCachedDownloadServer(t *testing.T, dir, cacheBase string) (*httptest.Server, *library.Library, func()) {
	t.Helper()
	lib, err := library.Open(dir, library.WithCacheDir(cacheBase))
	if err != nil {
		t.Fatalf("open library: %v", err)
	}
	ts := httptest.NewServer(httpserver.New(lib))
	var once sync.Once
	closeAll := func() {
		once.Do(func() {
			ts.Close()
			if err := lib.Close(); err != nil {
				t.Errorf("close library: %v", err)
			}
		})
	}
	t.Cleanup(closeAll)
	return ts, lib, closeAll
}

func assertDownloadHeaders(t *testing.T, resp *http.Response) {
	t.Helper()
	if got := resp.Header.Get("Last-Modified"); got != "" {
		t.Fatalf("Last-Modified = %q, want omitted date validator", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "private, no-cache" {
		t.Fatalf("Cache-Control = %q, want %q", got, "private, no-cache")
	}
}

func assertStrongETag(t *testing.T, etag string) {
	t.Helper()
	if etag == "" || strings.HasPrefix(etag, "W/") || !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("ETag = %q, want a strong ETag", etag)
	}
}

func TestDownloadIgnoresDateValidatorsAndUsesStrongETag(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	original := writeBook(t, dir, "book.epub", epubtest.Book{
		Title:      "Date Validator Book",
		Creators:   []string{"Writer"},
		Identifier: "urn:isbn:dates",
	})
	path := filepath.Join(dir, "book.epub")
	modTime := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	dateValidator := info.ModTime().UTC().Format(http.TimeFormat)

	ts, lib, _ := startCachedDownloadServer(t, dir, cacheBase)
	client := ts.Client()
	book := lib.List()[0]
	downloadURL := ts.URL + "/books/" + url.PathEscape(book.ID) + "/download"

	resp, body := request(t, client, http.MethodGet, downloadURL, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, original) {
		t.Fatalf("download status = %d, equal = %v", resp.StatusCode, bytes.Equal(body, original))
	}
	assertDownloadHeaders(t, resp)
	etag := resp.Header.Get("ETag")
	assertStrongETag(t, etag)

	// Date-only conditionals must not produce a stale success or failure.
	for _, header := range []string{
		dateValidator,
		info.ModTime().Add(24 * time.Hour).UTC().Format(http.TimeFormat),
	} {
		resp, body = request(t, client, http.MethodGet, downloadURL, map[string]string{"If-Modified-Since": header})
		if resp.StatusCode != http.StatusOK || !bytes.Equal(body, original) {
			t.Fatalf("If-Modified-Since %q: status = %d, equal = %v", header, resp.StatusCode, bytes.Equal(body, original))
		}
		assertDownloadHeaders(t, resp)
	}
	resp, body = request(t, client, http.MethodGet, downloadURL, map[string]string{
		"If-Unmodified-Since": info.ModTime().Add(-24 * time.Hour).UTC().Format(http.TimeFormat),
	})
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, original) {
		t.Fatalf("If-Unmodified-Since: status = %d, equal = %v", resp.StatusCode, bytes.Equal(body, original))
	}

	// An HTTP-date If-Range must not authorize a partial response.
	resp, body = request(t, client, http.MethodGet, downloadURL, map[string]string{
		"Range":    "bytes=5-14",
		"If-Range": dateValidator,
	})
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, original) {
		t.Fatalf("date If-Range: status = %d, equal = %v", resp.StatusCode, bytes.Equal(body, original))
	}
	if got := resp.Header.Get("Content-Range"); got != "" {
		t.Fatalf("date If-Range Content-Range = %q, want empty", got)
	}

	// The strong ETag still handles conditional, range, and If-Range requests.
	resp, body = request(t, client, http.MethodGet, downloadURL, map[string]string{"If-None-Match": etag})
	if resp.StatusCode != http.StatusNotModified || len(body) != 0 {
		t.Fatalf("matching If-None-Match: status = %d, body = %d", resp.StatusCode, len(body))
	}
	assertDownloadHeaders(t, resp)

	resp, body = request(t, client, http.MethodGet, downloadURL, map[string]string{"If-None-Match": `"stale"`})
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, original) {
		t.Fatalf("stale If-None-Match: status = %d, equal = %v", resp.StatusCode, bytes.Equal(body, original))
	}

	resp, body = request(t, client, http.MethodGet, downloadURL, map[string]string{
		"Range":    "bytes=5-14",
		"If-Range": etag,
	})
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, original[5:15]) {
		t.Fatalf("ETag If-Range: status = %d, body = %q", resp.StatusCode, body)
	}
	assertDownloadHeaders(t, resp)

	resp, body = request(t, client, http.MethodGet, downloadURL, map[string]string{
		"Range":    "bytes=5-14",
		"If-Range": `"stale"`,
	})
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, original) {
		t.Fatalf("stale If-Range: status = %d, equal = %v", resp.StatusCode, bytes.Equal(body, original))
	}
}

func TestDownloadSameSecondReplacementUsesETagValidator(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	original := writeBook(t, dir, "book.epub", epubtest.Book{
		Title:      "First Edition",
		Creators:   []string{"Writer"},
		Identifier: "urn:isbn:same",
	})
	path := filepath.Join(dir, "book.epub")
	modTime := time.Date(2024, 6, 7, 8, 9, 10, 0, time.UTC)
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	dateValidator := beforeInfo.ModTime().UTC().Format(http.TimeFormat)

	ts, lib, closeFirst := startCachedDownloadServer(t, dir, cacheBase)
	book := lib.List()[0]
	downloadURL := ts.URL + "/books/" + url.PathEscape(book.ID) + "/download"
	resp, body := request(t, ts.Client(), http.MethodGet, downloadURL, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, original) {
		t.Fatalf("initial download status = %d, equal = %v", resp.StatusCode, bytes.Equal(body, original))
	}
	assertDownloadHeaders(t, resp)
	etagBefore := resp.Header.Get("ETag")
	assertStrongETag(t, etagBefore)
	closeFirst()

	replacement := writeBook(t, dir, "book.epub", epubtest.Book{
		Title:       "Corrected Edition",
		Creators:    []string{"Writer"},
		Identifier:  "urn:isbn:same",
		Subjects:    []string{"Revised"},
		Description: "Replacement bytes for the same edition.",
	})
	if bytes.Equal(replacement, original) {
		t.Fatal("replacement bytes did not change")
	}
	if err := os.Chtimes(path, beforeInfo.ModTime(), beforeInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	afterInfo, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("replacement mtime = %v, want preserved %v", afterInfo.ModTime(), beforeInfo.ModTime())
	}

	ts, lib, _ = startCachedDownloadServer(t, dir, cacheBase)
	replaced, ok := lib.Get(book.ID)
	if !ok {
		t.Fatalf("same-path replacement lost edition ID %q", book.ID)
	}
	if replaced.Title != "Corrected Edition" {
		t.Fatalf("replacement title = %q, want Corrected Edition", replaced.Title)
	}
	downloadURL = ts.URL + "/books/" + url.PathEscape(replaced.ID) + "/download"

	resp, body = request(t, ts.Client(), http.MethodGet, downloadURL, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, replacement) {
		t.Fatalf("replacement download status = %d, equal = %v", resp.StatusCode, bytes.Equal(body, replacement))
	}
	assertDownloadHeaders(t, resp)
	etagAfter := resp.Header.Get("ETag")
	assertStrongETag(t, etagAfter)
	if etagAfter == etagBefore {
		t.Fatalf("replacement ETag did not change: %q", etagAfter)
	}

	// Old date and old ETag validators must not match the replacement bytes.
	for _, tc := range []struct {
		name    string
		headers map[string]string
	}{
		{name: "stale If-Modified-Since", headers: map[string]string{"If-Modified-Since": dateValidator}},
		{name: "stale date If-Range", headers: map[string]string{"Range": "bytes=0-9", "If-Range": dateValidator}},
		{name: "stale If-None-Match", headers: map[string]string{"If-None-Match": etagBefore}},
		{name: "stale ETag If-Range", headers: map[string]string{"Range": "bytes=0-9", "If-Range": etagBefore}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := request(t, ts.Client(), http.MethodGet, downloadURL, tc.headers)
			if resp.StatusCode != http.StatusOK || !bytes.Equal(body, replacement) {
				t.Fatalf("status = %d, equal replacement = %v", resp.StatusCode, bytes.Equal(body, replacement))
			}
			if got := resp.Header.Get("Content-Range"); got != "" {
				t.Fatalf("Content-Range = %q, want empty", got)
			}
			assertDownloadHeaders(t, resp)
		})
	}

	// The replacement ETag remains a strong validator for full and partial requests.
	resp, body = request(t, ts.Client(), http.MethodGet, downloadURL, map[string]string{"If-None-Match": etagAfter})
	if resp.StatusCode != http.StatusNotModified || len(body) != 0 {
		t.Fatalf("new If-None-Match: status = %d, body = %d", resp.StatusCode, len(body))
	}
	assertDownloadHeaders(t, resp)

	resp, body = request(t, ts.Client(), http.MethodGet, downloadURL, map[string]string{
		"Range":    "bytes=5-14",
		"If-Range": "W/" + etagAfter,
	})
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, replacement) {
		t.Fatalf("weak If-Range: status = %d, equal replacement = %v", resp.StatusCode, bytes.Equal(body, replacement))
	}

	resp, body = request(t, ts.Client(), http.MethodGet, downloadURL, map[string]string{
		"Range":    "bytes=5-14",
		"If-Range": etagAfter,
	})
	if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(body, replacement[5:15]) {
		t.Fatalf("new ETag If-Range: status = %d, body = %q", resp.StatusCode, body)
	}
	assertDownloadHeaders(t, resp)
}
