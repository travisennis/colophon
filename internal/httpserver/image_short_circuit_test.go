package httpserver_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/httpserver"
	"github.com/travisennis/colophon/internal/library"
)

func startImageShortCircuitServer(t *testing.T, dir, cacheBase string) (*httptest.Server, *library.Library) {
	t.Helper()
	lib, err := library.Open(dir, library.WithCacheDir(cacheBase))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lib.Close(); err != nil {
			t.Errorf("close library: %v", err)
		}
	})
	ts := httptest.NewServer(httpserver.New(lib))
	t.Cleanup(ts.Close)
	return ts, lib
}

func writeImageShortCircuitBook(t *testing.T, dir, name string, width, height int) {
	t.Helper()
	writeBook(t, dir, name, epubtest.Book{
		Title:      name,
		Identifier: "urn:fixture:" + name,
		Covers: []epubtest.CoverSpec{{
			Path:      "cover.png",
			MediaType: "image/png",
			Body:      coverImage(t, "png", width, height),
		}},
	})
}

func cachedJPEGNames(t *testing.T, dir, cacheBase string) []string {
	t.Helper()
	cacheDir, err := library.CacheDir(dir, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(cacheDir, "thumbs"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".jpg") {
			names = append(names, entry.Name())
		}
	}
	return names
}

func imageShortCircuitURL(ts *httptest.Server, id, kind string) string {
	return ts.URL + "/books/" + url.PathEscape(id) + "/" + kind
}

func TestImageConditionalAndHeadShortCircuitCachedWork(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	writeImageShortCircuitBook(t, dir, "Cached.epub", 100, 50)
	ts, lib := startImageShortCircuitServer(t, dir, cacheBase)
	client := ts.Client()
	book := lib.List()[0]

	for _, path := range []struct {
		name string
		kind library.ImageKind
	}{
		{"cover", library.CoverImage},
		{"thumbnail", library.Thumbnail},
	} {
		t.Run(path.name, func(t *testing.T) {
			target := imageShortCircuitURL(ts, book.ID, path.name)
			baseResp, full := request(t, client, http.MethodGet, target, nil)
			if baseResp.StatusCode != http.StatusOK {
				t.Fatalf("baseline GET = %d", baseResp.StatusCode)
			}
			tag := baseResp.Header.Get("ETag")
			if tag == "" || baseResp.Header.Get("Content-Type") != "image/jpeg" ||
				baseResp.Header.Get("Cache-Control") != "private, no-cache" ||
				baseResp.Header.Get("Accept-Ranges") != "bytes" ||
				baseResp.ContentLength != int64(len(full)) ||
				baseResp.Header.Get("Last-Modified") != "" {
				t.Fatalf("baseline headers = %v, length %d", baseResp.Header, len(full))
			}

			beforeDecodes, beforeRenders := lib.ImageWork()
			beforeOpens := lib.SourceOpens()

			resp, body := request(t, client, http.MethodGet, target, map[string]string{"If-None-Match": tag})
			if resp.StatusCode != http.StatusNotModified || len(body) != 0 {
				t.Fatalf("matching GET = %d with %d bytes", resp.StatusCode, len(body))
			}
			if resp.Header.Get("Cache-Control") != "private, no-cache" || resp.Header.Get("ETag") != tag {
				t.Fatalf("matching GET headers = %v", resp.Header)
			}

			resp, body = request(t, client, http.MethodGet, target, map[string]string{
				"Range": "bytes=0-9", "If-None-Match": tag,
			})
			if resp.StatusCode != http.StatusNotModified || len(body) != 0 {
				t.Fatalf("matching Range GET = %d with %d bytes", resp.StatusCode, len(body))
			}

			resp, body = request(t, client, http.MethodHead, target, nil)
			if resp.StatusCode != http.StatusOK || len(body) != 0 ||
				resp.ContentLength != int64(len(full)) ||
				resp.Header.Get("Content-Type") != "image/jpeg" ||
				resp.Header.Get("Cache-Control") != "private, no-cache" ||
				resp.Header.Get("ETag") != tag ||
				resp.Header.Get("Accept-Ranges") != "bytes" ||
				resp.Header.Get("Last-Modified") != "" {
				t.Fatalf("HEAD = %d with %d bytes; headers = %v", resp.StatusCode, len(body), resp.Header)
			}

			resp, body = request(t, client, http.MethodHead, target, map[string]string{"If-None-Match": tag})
			if resp.StatusCode != http.StatusNotModified || len(body) != 0 || resp.Header.Get("ETag") != tag {
				t.Fatalf("matching HEAD = %d with %d bytes; headers = %v", resp.StatusCode, len(body), resp.Header)
			}

			resp, body = request(t, client, http.MethodHead, target, map[string]string{"Range": "bytes=0-9"})
			if resp.StatusCode != http.StatusPartialContent || len(body) != 0 || resp.ContentLength != 10 ||
				resp.Header.Get("Content-Range") != fmt.Sprintf("bytes 0-9/%d", len(full)) {
				t.Fatalf("Range HEAD = %d with %d bytes; headers = %v", resp.StatusCode, len(body), resp.Header)
			}

			resp, body = request(t, client, http.MethodGet, target, map[string]string{"If-None-Match": `"stale"`})
			if resp.StatusCode != http.StatusOK || !bytes.Equal(body, full) ||
				resp.Header.Get("Content-Type") != "image/jpeg" ||
				resp.Header.Get("Cache-Control") != "private, no-cache" ||
				resp.Header.Get("ETag") != tag ||
				resp.ContentLength != int64(len(full)) {
				t.Fatalf("stale conditional GET = %d with %d bytes; headers = %v", resp.StatusCode, len(body), resp.Header)
			}

			resp, body = request(t, client, http.MethodGet, target, map[string]string{"If-Match": `"stale"`})
			if resp.StatusCode != http.StatusPreconditionFailed || string(body) != "precondition failed\n" ||
				resp.Header.Get("ETag") != tag || resp.Header.Get("Cache-Control") != "private, no-cache" {
				t.Fatalf("failing If-Match = %d body %q headers %v", resp.StatusCode, body, resp.Header)
			}

			if decodes, renders := lib.ImageWork(); decodes != beforeDecodes || renders != beforeRenders {
				t.Fatalf("cached requests changed work from %d/%d to %d/%d", beforeDecodes, beforeRenders, decodes, renders)
			}
			if opens := lib.SourceOpens(); opens != beforeOpens {
				t.Fatalf("cached requests opened sources: %d -> %d", beforeOpens, opens)
			}
		})
	}

	// Cached bytes stay servable without cover work even if the source disappears.
	if err := os.Remove(filepath.Join(dir, "Cached.epub")); err != nil {
		t.Fatal(err)
	}
	target := imageShortCircuitURL(ts, book.ID, "cover")
	warm, full := request(t, client, http.MethodGet, target, nil)
	tag := warm.Header.Get("ETag")
	beforeDecodes, beforeRenders := lib.ImageWork()
	resp, body := request(t, client, http.MethodGet, target, map[string]string{"If-None-Match": tag})
	if resp.StatusCode != http.StatusNotModified || len(body) != 0 {
		t.Fatalf("offline cached conditional = %d with %d bytes", resp.StatusCode, len(body))
	}
	resp, body = request(t, client, http.MethodHead, target, nil)
	if resp.StatusCode != http.StatusOK || len(body) != 0 || resp.ContentLength != int64(len(full)) {
		t.Fatalf("offline cached HEAD = %d with %d bytes, length %d", resp.StatusCode, len(body), resp.ContentLength)
	}
	resp, body = request(t, client, http.MethodGet, target, nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, full) {
		t.Fatalf("offline cached GET = %d with %d bytes", resp.StatusCode, len(body))
	}
	if decodes, renders := lib.ImageWork(); decodes != beforeDecodes || renders != beforeRenders {
		t.Fatalf("offline cached requests changed work from %d/%d to %d/%d", beforeDecodes, beforeRenders, decodes, renders)
	}
}

func TestFirstTimeImageConditionalAndHeadSkipRender(t *testing.T) {
	t.Run("matching conditional GET", func(t *testing.T) {
		dir := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		writeImageShortCircuitBook(t, dir, "Book.epub", 120, 80)
		ts, lib := startImageShortCircuitServer(t, dir, cacheBase)
		book := lib.List()[0]
		target := imageShortCircuitURL(ts, book.ID, "cover")
		info, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage)
		if err != nil || info.Cached || info.ETag == "" {
			t.Fatalf("ImageInfo = %+v, %v", info, err)
		}

		resp, body := request(t, ts.Client(), http.MethodGet, target, map[string]string{"If-None-Match": info.ETag})
		if resp.StatusCode != http.StatusNotModified || len(body) != 0 ||
			resp.Header.Get("Cache-Control") != "private, no-cache" ||
			resp.Header.Get("ETag") != info.ETag {
			t.Fatalf("conditional GET = %d with %d bytes; headers = %v", resp.StatusCode, len(body), resp.Header)
		}
		if decodes, renders := lib.ImageWork(); decodes != 1 || renders != 0 {
			t.Fatalf("conditional work = %d/%d, want 1/0", decodes, renders)
		}
		if names := cachedJPEGNames(t, dir, cacheBase); len(names) != 0 {
			t.Fatalf("conditional GET wrote cached JPEGs: %v", names)
		}
	})

	t.Run("HEAD", func(t *testing.T) {
		dir := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		writeImageShortCircuitBook(t, dir, "Book.epub", 120, 80)
		ts, lib := startImageShortCircuitServer(t, dir, cacheBase)
		book := lib.List()[0]
		target := imageShortCircuitURL(ts, book.ID, "thumbnail")
		info, err := lib.ImageInfo(t.Context(), book.ID, library.Thumbnail)
		if err != nil || info.Cached || info.ETag == "" {
			t.Fatalf("ImageInfo = %+v, %v", info, err)
		}

		resp, body := request(t, ts.Client(), http.MethodHead, target, nil)
		if resp.StatusCode != http.StatusOK || len(body) != 0 ||
			resp.Header.Get("Content-Type") != "image/jpeg" ||
			resp.Header.Get("Cache-Control") != "private, no-cache" ||
			resp.Header.Get("ETag") != info.ETag {
			t.Fatalf("HEAD = %d with %d bytes; headers = %v", resp.StatusCode, len(body), resp.Header)
		}
		if decodes, renders := lib.ImageWork(); decodes != 1 || renders != 0 {
			t.Fatalf("HEAD work = %d/%d, want 1/0", decodes, renders)
		}
		if names := cachedJPEGNames(t, dir, cacheBase); len(names) != 0 {
			t.Fatalf("HEAD wrote cached JPEGs: %v", names)
		}
	})

	t.Run("HEAD matching conditional", func(t *testing.T) {
		dir := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		writeImageShortCircuitBook(t, dir, "Book.epub", 120, 80)
		ts, lib := startImageShortCircuitServer(t, dir, cacheBase)
		book := lib.List()[0]
		target := imageShortCircuitURL(ts, book.ID, "cover")
		info, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage)
		if err != nil || info.Cached {
			t.Fatalf("ImageInfo = %+v, %v", info, err)
		}

		resp, body := request(t, ts.Client(), http.MethodHead, target, map[string]string{"If-None-Match": info.ETag})
		if resp.StatusCode != http.StatusNotModified || len(body) != 0 || resp.Header.Get("ETag") != info.ETag {
			t.Fatalf("conditional HEAD = %d with %d bytes; headers = %v", resp.StatusCode, len(body), resp.Header)
		}
		if decodes, renders := lib.ImageWork(); decodes != 1 || renders != 0 {
			t.Fatalf("conditional HEAD work = %d/%d, want 1/0", decodes, renders)
		}
	})

	t.Run("nonmatching conditional GET renders bytes", func(t *testing.T) {
		dir := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		writeImageShortCircuitBook(t, dir, "Book.epub", 120, 80)
		ts, lib := startImageShortCircuitServer(t, dir, cacheBase)
		client := ts.Client()
		book := lib.List()[0]
		target := imageShortCircuitURL(ts, book.ID, "cover")
		info, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage)
		if err != nil || info.Cached {
			t.Fatalf("ImageInfo = %+v, %v", info, err)
		}

		resp, body := request(t, client, http.MethodGet, target, map[string]string{"If-None-Match": `"stale"`})
		if resp.StatusCode != http.StatusOK || len(body) == 0 ||
			resp.Header.Get("Content-Type") != "image/jpeg" ||
			resp.Header.Get("Cache-Control") != "private, no-cache" ||
			resp.Header.Get("ETag") != info.ETag ||
			resp.ContentLength != int64(len(body)) {
			t.Fatalf("conditional GET = %d with %d bytes; headers = %v", resp.StatusCode, len(body), resp.Header)
		}
		if decodes, renders := lib.ImageWork(); decodes != 1 || renders != 2 {
			t.Fatalf("conditional GET work = %d/%d, want 1/2", decodes, renders)
		}
		_, again := request(t, client, http.MethodGet, target, nil)
		if !bytes.Equal(again, body) {
			t.Fatal("second GET bytes differ from first GET")
		}
		if names := cachedJPEGNames(t, dir, cacheBase); len(names) != 2 {
			t.Fatalf("cached JPEGs = %v, want 2", names)
		}
	})
}

func TestFirstTimeBrokenCoverNeverReturnsNotModified(t *testing.T) {
	brokenBook := func(dir string) {
		png := coverImage(t, "png", 50, 80)
		writeBook(t, dir, "Broken.epub", epubtest.Book{
			Title: "Broken",
			Covers: []epubtest.CoverSpec{{
				Path:      "cover.png",
				MediaType: "image/png",
				Body:      png[:33],
			}},
		})
	}

	t.Run("conditional GET", func(t *testing.T) {
		dir := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		brokenBook(dir)
		ts, lib := startImageShortCircuitServer(t, dir, cacheBase)
		book := lib.List()[0]
		target := imageShortCircuitURL(ts, book.ID, "cover")
		info, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage)
		if err != nil || info.Cached || info.ETag == "" {
			t.Fatalf("ImageInfo = %+v, %v", info, err)
		}

		resp, _ := request(t, ts.Client(), http.MethodGet, target, map[string]string{"If-None-Match": info.ETag})
		if resp.StatusCode != http.StatusNotFound || resp.Header.Get("ETag") != "" {
			t.Fatalf("broken conditional GET = %d, headers = %v", resp.StatusCode, resp.Header)
		}
		if decodes, renders := lib.ImageWork(); decodes != 1 || renders != 0 {
			t.Fatalf("broken validation work = %d/%d, want 1/0", decodes, renders)
		}
		if names := cachedJPEGNames(t, dir, cacheBase); len(names) != 0 {
			t.Fatalf("broken validation wrote cached JPEGs: %v", names)
		}

		resp, _ = request(t, ts.Client(), http.MethodGet, target, map[string]string{"If-None-Match": "*"})
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("known-broken wildcard GET = %d, want 404", resp.StatusCode)
		}
		if decodes, renders := lib.ImageWork(); decodes != 1 || renders != 0 {
			t.Fatalf("known-broken work = %d/%d, want 1/0", decodes, renders)
		}
	})

	t.Run("HEAD", func(t *testing.T) {
		dir := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		brokenBook(dir)
		ts, lib := startImageShortCircuitServer(t, dir, cacheBase)
		book := lib.List()[0]
		target := imageShortCircuitURL(ts, book.ID, "thumbnail")
		info, err := lib.ImageInfo(t.Context(), book.ID, library.Thumbnail)
		if err != nil || info.Cached || info.ETag == "" {
			t.Fatalf("ImageInfo = %+v, %v", info, err)
		}

		resp, _ := request(t, ts.Client(), http.MethodHead, target, map[string]string{"If-None-Match": info.ETag})
		if resp.StatusCode != http.StatusNotFound || resp.Header.Get("ETag") != "" {
			t.Fatalf("broken HEAD = %d, headers = %v", resp.StatusCode, resp.Header)
		}
		if decodes, renders := lib.ImageWork(); decodes != 1 || renders != 0 {
			t.Fatalf("broken HEAD work = %d/%d, want 1/0", decodes, renders)
		}
	})
}

func TestImageFailuresNeverBecomeNotModified(t *testing.T) {
	t.Run("unavailable uncached source", func(t *testing.T) {
		dir := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		writeImageShortCircuitBook(t, dir, "Gone.epub", 80, 60)
		ts, lib := startImageShortCircuitServer(t, dir, cacheBase)
		book := lib.List()[0]
		target := imageShortCircuitURL(ts, book.ID, "cover")
		info, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage)
		if err != nil || info.Cached || info.ETag == "" {
			t.Fatalf("ImageInfo = %+v, %v", info, err)
		}
		if err := os.Remove(filepath.Join(dir, "Gone.epub")); err != nil {
			t.Fatal(err)
		}

		resp, body := request(t, ts.Client(), http.MethodGet, target, map[string]string{"If-None-Match": info.ETag})
		if resp.StatusCode != http.StatusServiceUnavailable || string(body) != "image unavailable\n" ||
			resp.Header.Get("Retry-After") != "5" || resp.Header.Get("ETag") != "" {
			t.Fatalf("unavailable conditional = %d body %q headers %v", resp.StatusCode, body, resp.Header)
		}
		resp, _ = request(t, ts.Client(), http.MethodHead, target, map[string]string{"If-None-Match": "*"})
		if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "5" {
			t.Fatalf("unavailable HEAD = %d headers %v", resp.StatusCode, resp.Header)
		}
		if decodes, renders := lib.ImageWork(); decodes != 0 || renders != 0 {
			t.Fatalf("unavailable work = %d/%d, want 0/0", decodes, renders)
		}
	})

	t.Run("stale source", func(t *testing.T) {
		dir := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		writeImageShortCircuitBook(t, dir, "Stale.epub", 80, 60)
		first, err := library.Open(dir, library.WithCacheDir(cacheBase))
		if err != nil {
			t.Fatal(err)
		}
		id := first.List()[0].ID
		if err := first.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Stale.epub"), []byte("corrupted"), 0600); err != nil {
			t.Fatal(err)
		}
		lib, err := library.Open(dir, library.WithCacheDir(cacheBase))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = lib.Close() })
		book, ok := lib.Get(id)
		if !ok || !book.Stale || book.Cover == nil {
			t.Fatalf("preserved stale book = %+v, %v", book, ok)
		}
		ts := httptest.NewServer(httpserver.New(lib))
		t.Cleanup(ts.Close)
		target := imageShortCircuitURL(ts, id, "cover")
		resp, _ := request(t, ts.Client(), http.MethodGet, target, map[string]string{"If-None-Match": "*"})
		if resp.StatusCode != http.StatusServiceUnavailable || resp.Header.Get("Retry-After") != "5" {
			t.Fatalf("stale conditional = %d headers %v", resp.StatusCode, resp.Header)
		}
		if decodes, renders := lib.ImageWork(); decodes != 0 || renders != 0 {
			t.Fatalf("stale work = %d/%d, want 0/0", decodes, renders)
		}
	})

	t.Run("missing book and no cover", func(t *testing.T) {
		dir := t.TempDir()
		writeBook(t, dir, "NoCover.epub", epubtest.Book{Title: "No Cover"})
		ts, lib := startImageShortCircuitServer(t, dir, filepath.Join(t.TempDir(), "cache"))
		for _, id := range []string{"urn:colophon:edition:unknown", lib.List()[0].ID} {
			target := imageShortCircuitURL(ts, id, "cover")
			resp, _ := request(t, ts.Client(), http.MethodGet, target, map[string]string{"If-None-Match": "*"})
			if resp.StatusCode != http.StatusNotFound || resp.Header.Get("ETag") != "" {
				t.Fatalf("GET %s = %d headers %v, want 404", id, resp.StatusCode, resp.Header)
			}
		}
		if decodes, renders := lib.ImageWork(); decodes != 0 || renders != 0 {
			t.Fatalf("missing work = %d/%d, want 0/0", decodes, renders)
		}
	})

	t.Run("canceled request context", func(t *testing.T) {
		dir := t.TempDir()
		writeImageShortCircuitBook(t, dir, "Book.epub", 80, 60)
		lib, err := library.Open(dir, library.WithCacheDir(filepath.Join(t.TempDir(), "cache")))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = lib.Close() })
		book := lib.List()[0]
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(http.MethodGet, imageShortCircuitURL(&httptest.Server{URL: "http://example.invalid"}, book.ID, "cover"), nil)
		req = req.WithContext(ctx)
		req.Header.Set("If-None-Match", "*")
		rec := httptest.NewRecorder()
		httpserver.New(lib).ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "5" {
			t.Fatalf("canceled request = %d headers %v body %q", rec.Code, rec.Header(), rec.Body.String())
		}
		if decodes, renders := lib.ImageWork(); decodes != 0 || renders != 0 {
			t.Fatalf("canceled request work = %d/%d, want 0/0", decodes, renders)
		}
	})
}
