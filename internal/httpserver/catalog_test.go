package httpserver_test

import (
	"encoding/xml"
	"fmt"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/opds"
)

func TestSearchDiscoveryAndValidators(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "one.epub", epubtest.Book{Title: "One"})
	ts, lib := startServer(t, dir)
	before := lib.SourceOpens()
	client := ts.Client()
	root := browseGetFeed(t, client, ts.URL+"/opds", opds.NavigationMediaType)
	link := findContentLink(t, root.Links, "search")
	resp, raw := request(t, client, "GET", ts.URL+link.Href, nil)
	if resp.StatusCode != 200 || link.Type != "application/opensearchdescription+xml" || resp.Header.Get("Content-Type") != link.Type {
		t.Fatalf("description response %v for %+v", resp.Status, link)
	}
	var desc struct {
		XMLName xml.Name `xml:"http://a9.com/-/spec/opensearch/1.1/ OpenSearchDescription"`
		URL     struct {
			Template string `xml:"template,attr"`
			Type     string `xml:"type,attr"`
		} `xml:"Url"`
	}
	if err := xml.Unmarshal(raw, &desc); err != nil || desc.URL.Type != opds.AcquisitionMediaType || !strings.Contains(desc.URL.Template, "{searchTerms}") {
		t.Fatalf("invalid description %s (%v)", raw, err)
	}
	path := strings.Replace(desc.URL.Template, "{searchTerms}", "absent", 1)
	empty := browseGetFeed(t, client, ts.URL+path, opds.AcquisitionMediaType)
	if len(empty.Entries) != 0 || !strings.Contains(empty.Title, "absent") {
		t.Fatalf("unexpected search results %+v", empty)
	}
	tags := map[string]string{}
	for _, path := range []string{"/opds", link.Href, "/opds/authors", "/opds/books", "/opds/books?sort=recent", path, "/opds/search?q=One"} {
		target := ts.URL + path
		resp, body := request(t, client, "GET", target, nil)
		tag := resp.Header.Get("ETag")
		if resp.StatusCode != 200 || tag == "" || tags[tag] != "" {
			t.Fatalf("%s status %s, tag %q also used by %s", path, resp.Status, tag, tags[tag])
		}
		tags[tag] = path
		head, b := request(t, client, "HEAD", target, nil)
		if head.StatusCode != 200 || head.ContentLength != int64(len(body)) || len(b) != 0 || head.Header.Get("ETag") != tag {
			t.Fatalf("HEAD %s headers %v", path, head.Header)
		}
		if path == "/opds/books" {
			target += "?limit=30&page=1"
		}
		for _, validator := range []string{tag, `"other", ` + strings.TrimPrefix(tag, "W/"), "*"} {
			cached, b := request(t, client, "GET", target, map[string]string{"If-None-Match": validator})
			if cached.StatusCode != 304 || len(b) != 0 || cached.Header.Get("ETag") != tag {
				t.Fatalf("%s conditional GET %s %v", path, cached.Status, cached.Header)
			}
		}
	}
	if lib.SourceOpens() != before {
		t.Fatal("catalog requests opened EPUBs")
	}
}

func TestCatalogBoundsAndErrors(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 31; i++ {
		writeBook(t, dir, fmt.Sprintf("%d.epub", i), epubtest.Book{Title: fmt.Sprintf("Book %02d", i)})
	}
	ts, _ := startServer(t, dir)
	for suffix, count := range map[string]int{"": 30, "?page=2": 1, "?limit=100": 31} {
		feed := browseGetFeed(t, ts.Client(), ts.URL+"/opds/books"+suffix, opds.AcquisitionMediaType)
		if len(feed.Entries) != count {
			t.Errorf("%s got %d, want %d", suffix, len(feed.Entries), count)
		}
	}
	for _, path := range []string{"books?page=0", "books?page=3", "books?page=9223372036854775807", "books?page=x", "books?limit=-1", "books?limit=101", "books?limit=1&limit=2", "books?sort=position", "series?sort=unknown", "search", "search?q=%20", "search?q=%FF", "books?extra=x", "authors/missing", "unknown", "recent/id"} {
		resp, _ := request(t, ts.Client(), "GET", ts.URL+"/opds/"+path, map[string]string{"If-None-Match": "*"})
		want := 400
		if path == "authors/missing" || path == "unknown" || path == "recent/id" {
			want = 404
		}
		if resp.StatusCode != want {
			t.Errorf("%s status %d, want %d", path, resp.StatusCode, want)
		}
	}
}
