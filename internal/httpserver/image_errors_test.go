package httpserver_test

import (
	"bytes"
	"encoding/xml"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/opds"
)

func TestCoverFailureKeepsAcquisition(t *testing.T) {
	dir := t.TempDir()
	png := coverImage(t, "png", 50, 80)
	originals := map[string][]byte{}
	for title, body := range map[string]string{"Bad": "invalid", "Truncated": png[:33], "Oversized": coverImage(t, "png", 8193, 1)} {
		originals[title] = writeBook(t, dir, title+".epub", epubtest.Book{Title: title, Covers: []epubtest.CoverSpec{{Body: body, Path: "cover.png", MediaType: "image/png"}}})
	}
	ts, lib := startServer(t, dir)
	client := ts.Client()
	url := ts.URL + "/opds/books"
	first, raw := request(t, client, "GET", url, nil)
	var feed atomFeed
	if err := xml.Unmarshal(raw, &feed); err != nil || len(feed.Entries) != 3 {
		t.Fatalf("bad feed %s %v", raw, err)
	}
	for _, e := range feed.Entries {
		if e.Title == "Truncated" {
			l := findLink(t, e.Links, imageRelation, "image/jpeg")
			resp, _ := request(t, client, "GET", ts.URL+l.Href, nil)
			if resp.StatusCode != 404 {
				t.Fatalf("invalid cover status %s", resp.Status)
			}
		} else if len(e.Links) != 1 {
			t.Fatalf("advertised invalid image %+v", e)
		}
	}
	before := lib.SourceOpens()
	next, raw := request(t, client, "GET", url, map[string]string{"If-None-Match": first.Header.Get("ETag")})
	var after atomFeed
	if next.StatusCode != 200 || xml.Unmarshal(raw, &after) != nil || len(after.Entries) != 3 || lib.SourceOpens() != before {
		t.Fatalf("failed to refresh feed %s %s", next.Status, raw)
	}
	for _, e := range after.Entries {
		if len(e.Links) != 1 || e.Links[0].Rel != opds.AcquisitionRelation {
			t.Fatalf("broken image link %+v", e)
		}
		resp, data := request(t, client, "GET", ts.URL+e.Links[0].Href, nil)
		if resp.StatusCode != 200 || !bytes.Equal(data, originals[e.Title]) {
			t.Fatalf("download failed: %s", e.Title)
		}
	}
}

func TestGuideCover(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "guide.epub", epubtest.Book{Title: "Guide", Version: "2.0",
		Covers:     []epubtest.CoverSpec{{Method: "guide", Path: "text/cover.xhtml", MediaType: "application/xhtml+xml", Body: `<html><body><img src="../images/cover%20art.png"/></body></html>`}},
		ExtraFiles: []epubtest.File{{Name: "OEBPS/images/cover art.png", Body: coverImage(t, "png", 40, 60)}}})
	ts, _ := startServer(t, dir)
	feed := browseGetFeed(t, ts.Client(), ts.URL+"/opds/books", opds.AcquisitionMediaType)
	link := findLink(t, feed.Entries[0].Links, thumbnailRelation, "image/jpeg")
	_, bounds := fetchImage(t, ts.Client(), ts.URL+link.Href)
	if bounds.Dx() != 40 || bounds.Dy() != 60 {
		t.Fatalf("guide image bounds %v", bounds)
	}
}
