package httpserver_test

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"net/http"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/opds"
)

const (
	imageRelation     = "http://opds-spec.org/image"
	thumbnailRelation = "http://opds-spec.org/image/thumbnail"
)

func coverImage(t *testing.T, format string, width, height int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{R: 40, G: 100, B: 160, A: 255}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	var err error
	if format == "png" {
		err = png.Encode(&buf, img)
	} else {
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85})
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func fetchImage(t *testing.T, client *http.Client, target string) (*http.Response, image.Rectangle) {
	t.Helper()
	resp, body := request(t, client, http.MethodGet, target, nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("GET %s = %d %q, want 200 image/jpeg", target, resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	img, err := jpeg.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("GET %s decode JPEG: %v", target, err)
	}
	return resp, img.Bounds()
}

func TestCoverImages(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name, title, version, method, path, format string
		width, height                              int
		thumbW, thumbH, coverW, coverH             int
	}{
		{"epub2-meta.epub", "EPUB2 Meta Cover", "2.0", "meta", "images/cover.png", "png", 1000, 500, 160, 80, 720, 360},
		{"epub3-cover.epub", "EPUB3 Cover Image", "3.0", "cover-image", "images/cover.jpg", "jpeg", 400, 800, 80, 160, 360, 720},
		{"epub3-small.epub", "EPUB3 Small Cover", "3.0", "cover-image", "images/small.jpg", "jpeg", 120, 60, 120, 60, 120, 60},
	}
	for _, c := range cases {
		writeBook(t, dir, c.name, epubtest.Book{
			Title: c.title, Version: c.version,
			Covers: []epubtest.CoverSpec{{
				ID: "cover-img", Path: c.path, Method: c.method,
				MediaType: "image/" + c.format, Body: coverImage(t, c.format, c.width, c.height),
			}},
		})
	}
	ts, lib := startServer(t, dir)
	client := ts.Client()
	entries := map[string]atomEntry{}
	for _, entry := range browseGetFeed(t, client, ts.URL+"/opds/books", opds.AcquisitionMediaType).Entries {
		entries[entry.Title] = entry
	}

	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			entry, ok := entries[c.title]
			if !ok {
				t.Fatalf("missing acquisition entry %q", c.title)
			}
			coverLink := findLink(t, entry.Links, imageRelation, "image/jpeg")
			thumbLink := findLink(t, entry.Links, thumbnailRelation, "image/jpeg")
			if coverLink.Href == "" || thumbLink.Href == "" || coverLink.Href == thumbLink.Href {
				t.Fatalf("image URLs not distinct: cover %q thumbnail %q", coverLink.Href, thumbLink.Href)
			}
			base := ts.URL + "/opds/books"
			coverURL, thumbURL := resolveURL(t, base, coverLink.Href), resolveURL(t, base, thumbLink.Href)

			coverResp, coverBounds := fetchImage(t, client, coverURL)
			thumbResp, thumbBounds := fetchImage(t, client, thumbURL)
			for _, got := range []struct {
				name, url string
				bounds    image.Rectangle
				w, h      int
			}{
				{"cover", coverURL, coverBounds, c.coverW, c.coverH},
				{"thumbnail", thumbURL, thumbBounds, c.thumbW, c.thumbH},
			} {
				if got.bounds.Dx() != got.w || got.bounds.Dy() != got.h {
					t.Fatalf("%s %s dimensions = %dx%d, want %dx%d", got.name, got.url,
						got.bounds.Dx(), got.bounds.Dy(), got.w, got.h)
				}
			}
			coverTag, thumbTag := coverResp.Header.Get("ETag"), thumbResp.Header.Get("ETag")
			if coverTag == "" || thumbTag == "" || coverTag == thumbTag {
				t.Fatalf("ETags not independent: cover %q thumbnail %q", coverTag, thumbTag)
			}

			reps := []struct{ name, url, tag, otherTag string }{
				{"cover", coverURL, coverTag, thumbTag},
				{"thumbnail", thumbURL, thumbTag, coverTag},
			}
			for _, rep := range reps {
				resp, body := request(t, client, http.MethodGet, rep.url, map[string]string{"If-None-Match": rep.tag})
				if resp.StatusCode != http.StatusNotModified || len(body) != 0 {
					t.Fatalf("%s conditional GET = %d with %d bytes, want 304", rep.name, resp.StatusCode, len(body))
				}
				resp, _ = request(t, client, http.MethodGet, rep.url, map[string]string{"If-None-Match": rep.otherTag})
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("%s accepted another image's ETag: %d", rep.name, resp.StatusCode)
				}
				resp, body = request(t, client, http.MethodHead, rep.url, nil)
				if resp.StatusCode != http.StatusOK || len(body) != 0 ||
					resp.Header.Get("Content-Type") != "image/jpeg" || resp.Header.Get("ETag") != rep.tag {
					t.Fatalf("%s HEAD = %d %d %q %q", rep.name, resp.StatusCode, len(body),
						resp.Header.Get("Content-Type"), resp.Header.Get("ETag"))
				}
			}

			before := lib.SourceOpens()
			for _, rep := range reps {
				fetchImage(t, client, rep.url)
				resp, _ := request(t, client, http.MethodGet, rep.url, map[string]string{"If-None-Match": rep.tag})
				if resp.StatusCode != http.StatusNotModified {
					t.Fatalf("%s warm conditional GET = %d, want 304", rep.name, resp.StatusCode)
				}
			}
			if after := lib.SourceOpens(); after != before {
				t.Fatalf("warm image requests opened sources: %d -> %d", before, after)
			}
		})
	}
}
