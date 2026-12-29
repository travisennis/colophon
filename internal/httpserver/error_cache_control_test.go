package httpserver_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
)

type errorCachePolicyFixture struct {
	ts        *httptest.Server
	lib       *library.Library
	dir       string
	coverID   string
	goneID    string
	noCoverID string
}

func startErrorCachePolicyServer(t *testing.T, reading bool) errorCachePolicyFixture {
	t.Helper()
	dir := t.TempDir()
	writeBook(t, dir, "Cover.epub", epubtest.Book{
		Title:      "Cover",
		Creators:   []string{"Author"},
		Identifier: "urn:fixture:cover",
		Covers: []epubtest.CoverSpec{{
			Path:      "cover.png",
			MediaType: "image/png",
			Body:      coverImage(t, "png", 40, 60),
		}},
	})
	writeBook(t, dir, "Gone.epub", epubtest.Book{
		Title:      "Gone",
		Creators:   []string{"Author"},
		Identifier: "urn:fixture:gone",
		Covers: []epubtest.CoverSpec{{
			Path:      "cover.png",
			MediaType: "image/png",
			Body:      coverImage(t, "png", 40, 60),
		}},
	})
	writeBook(t, dir, "NoCover.epub", epubtest.Book{
		Title:      "No Cover",
		Creators:   []string{"Author"},
		Identifier: "urn:fixture:no-cover",
	})

	opts := []library.Option{library.WithCacheDir(filepath.Join(t.TempDir(), "cache"))}
	if reading {
		state := t.TempDir()
		if err := os.WriteFile(filepath.Join(state, "history.csv"), []byte("title,author,publication_year,isbn,date_read\nCover,Author,,,1/2/2024\n"), 0600); err != nil {
			t.Fatal(err)
		}
		cfg := filepath.Join(state, "config.json")
		if err := os.WriteFile(cfg, []byte(`{"historyCSV":"history.csv","exposeReading":"read"}`), 0600); err != nil {
			t.Fatal(err)
		}
		opts = append(opts, library.WithConfigFile(cfg))
	}

	lib, err := library.Open(dir, opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lib.Close(); err != nil {
			t.Errorf("close library: %v", err)
		}
	})
	if got := lib.HasReading(); got != reading {
		t.Fatalf("HasReading() = %v, want %v", got, reading)
	}
	ts := httptest.NewServer(httpserver.New(lib))
	t.Cleanup(ts.Close)

	f := errorCachePolicyFixture{ts: ts, lib: lib, dir: dir}
	for _, book := range lib.List() {
		switch book.Filename {
		case "Cover.epub":
			f.coverID = book.ID
		case "Gone.epub":
			f.goneID = book.ID
		case "NoCover.epub":
			f.noCoverID = book.ID
		}
	}
	if f.coverID == "" || f.goneID == "" || f.noCoverID == "" {
		t.Fatalf("missing fixture IDs: %+v", f)
	}
	return f
}

func TestDownloadAndImageErrorsKeepPrivateNoCache(t *testing.T) {
	for _, tc := range []struct {
		name    string
		reading bool
	}{
		{name: "reading disabled"},
		{name: "reading enabled", reading: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startErrorCachePolicyServer(t, tc.reading)
			client := f.ts.Client()
			unknownID := "urn:colophon:edition:unknown"

			checkError := func(name, method, target string, wantStatus int, wantRetry string) {
				t.Helper()
				resp, _ := request(t, client, method, target, nil)
				if resp.StatusCode != wantStatus {
					t.Fatalf("%s status = %d, want %d", name, resp.StatusCode, wantStatus)
				}
				if got := resp.Header.Get("Cache-Control"); got != "private, no-cache" {
					t.Fatalf("%s Cache-Control = %q, want private, no-cache", name, got)
				}
				if got := resp.Header.Get("Retry-After"); got != wantRetry {
					t.Fatalf("%s Retry-After = %q, want %q", name, got, wantRetry)
				}
				if got := resp.Header.Get("ETag"); got != "" {
					t.Fatalf("%s ETag = %q, want empty on error", name, got)
				}
			}

			download := func(id string) string {
				return f.ts.URL + "/books/" + url.PathEscape(id) + "/download"
			}
			image := func(id, kind string) string {
				return f.ts.URL + "/books/" + url.PathEscape(id) + "/" + kind
			}

			for _, method := range []string{http.MethodGet, http.MethodHead} {
				checkError("unknown download "+method, method, download(unknownID), http.StatusNotFound, "")
				checkError("unknown cover "+method, method, image(unknownID, "cover"), http.StatusNotFound, "")
				checkError("missing cover "+method, method, image(f.noCoverID, "cover"), http.StatusNotFound, "")
			}

			// Successful downloads and images keep their normal cache policy
			// even when private reading data is enabled for catalog responses.
			for name, target := range map[string]string{
				"download success": download(f.coverID),
				"image success":    image(f.coverID, "cover"),
			} {
				resp, _ := request(t, client, http.MethodGet, target, nil)
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("%s status = %d, want 200", name, resp.StatusCode)
				}
				if got := resp.Header.Get("Cache-Control"); got != "private, no-cache" {
					t.Fatalf("%s Cache-Control = %q, want private, no-cache", name, got)
				}
				if got := resp.Header.Get("Retry-After"); got != "" {
					t.Fatalf("%s Retry-After = %q, want empty", name, got)
				}
			}

			// Catalog responses retain their separate reading-aware policy.
			wantCatalogCache := "private, no-cache"
			if tc.reading {
				wantCatalogCache = "private, no-store"
			}
			resp, _ := request(t, client, http.MethodGet, f.ts.URL+"/opds/books", nil)
			if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != wantCatalogCache {
				t.Fatalf("catalog = %d, Cache-Control %q, want %q", resp.StatusCode, resp.Header.Get("Cache-Control"), wantCatalogCache)
			}

			if err := os.Remove(filepath.Join(f.dir, "Gone.epub")); err != nil {
				t.Fatal(err)
			}
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				checkError("unavailable download "+method, method, download(f.goneID), http.StatusServiceUnavailable, "5")
				checkError("unavailable cover "+method, method, image(f.goneID, "cover"), http.StatusServiceUnavailable, "5")
			}
		})
	}
}
