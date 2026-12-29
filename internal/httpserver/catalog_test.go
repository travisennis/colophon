package httpserver_test

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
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
		for _, validator := range []string{tag, "W/" + tag, `"other", ` + tag, "*"} {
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

func TestCatalogPreconditionsAndCacheControl(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "one.epub", epubtest.Book{Title: "One"})
	ts, _ := startServer(t, dir)
	client := ts.Client()

	// Catalog errors resolve the resource before preconditions and keep the
	// same cache policy as successful catalog responses.
	for _, path := range []string{"/opds/authors/missing", "/opds/genres"} {
		resp, _ := request(t, client, http.MethodGet, ts.URL+path, map[string]string{"If-Match": "*", "If-None-Match": "*"})
		if resp.StatusCode != http.StatusNotFound || resp.Header.Get("Cache-Control") != "private, no-cache" {
			t.Errorf("GET %s = %d, Cache-Control %q", path, resp.StatusCode, resp.Header.Get("Cache-Control"))
		}
	}

	resp, _ := request(t, client, http.MethodGet, ts.URL+"/opds/books", nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("GET /opds/books = %d, Cache-Control %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	tag := resp.Header.Get("ETag")
	if !strings.HasPrefix(tag, `"`) || strings.HasPrefix(tag, "W/") {
		t.Fatalf("catalog ETag = %q, want a strong validator", tag)
	}
	weak := "W/" + tag
	for _, tc := range []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"If-Match wildcard", map[string]string{"If-Match": "*"}, http.StatusOK},
		{"If-Match wildcard with whitespace", map[string]string{"If-Match": "  *  "}, http.StatusOK},
		{"If-Match current tag", map[string]string{"If-Match": tag}, http.StatusOK},
		{"If-Match current tag after quoted comma", map[string]string{"If-Match": `"a,b", ` + tag}, http.StatusOK},
		{"If-Match wildcard then matching If-None-Match", map[string]string{"If-Match": "*", "If-None-Match": tag}, http.StatusNotModified},
		{"If-Match current then matching If-None-Match", map[string]string{"If-Match": tag, "If-None-Match": tag}, http.StatusNotModified},
		{"weak If-Match never satisfies strong comparison", map[string]string{"If-Match": weak}, http.StatusPreconditionFailed},
		{"stale If-Match", map[string]string{"If-Match": `"stale"`}, http.StatusPreconditionFailed},
		{"failed If-Match precedes matching If-None-Match", map[string]string{"If-Match": `"stale"`, "If-None-Match": tag}, http.StatusPreconditionFailed},
		{"malformed If-Match wildcard suffix", map[string]string{"If-Match": "*garbage"}, http.StatusPreconditionFailed},
		{"malformed If-Match tag suffix", map[string]string{"If-Match": tag + "garbage"}, http.StatusPreconditionFailed},
		{"malformed If-Match adjacent tags", map[string]string{"If-Match": tag + tag}, http.StatusPreconditionFailed},
		{"malformed If-Match mixed wildcard", map[string]string{"If-Match": "*, " + tag}, http.StatusPreconditionFailed},
		{"malformed If-Match lowercase weak prefix", map[string]string{"If-Match": "w/" + tag}, http.StatusPreconditionFailed},
		{"If-None-Match current tag", map[string]string{"If-None-Match": tag}, http.StatusNotModified},
		{"If-None-Match weak list matches", map[string]string{"If-None-Match": `"other", ` + weak}, http.StatusNotModified},
		{"If-None-Match quoted comma in opaque tag", map[string]string{"If-None-Match": `"a,b", ` + tag}, http.StatusNotModified},
		{"weak If-None-Match uses weak comparison", map[string]string{"If-None-Match": weak}, http.StatusNotModified},
		{"If-None-Match tolerates empty list elements", map[string]string{"If-None-Match": `, , "other", ` + tag + " ,"}, http.StatusNotModified},
		{"stale If-None-Match", map[string]string{"If-None-Match": `"stale"`}, http.StatusOK},
		{"malformed If-None-Match wildcard suffix", map[string]string{"If-None-Match": "*garbage"}, http.StatusOK},
		{"malformed If-None-Match tag suffix", map[string]string{"If-None-Match": tag + "garbage"}, http.StatusOK},
		{"malformed If-None-Match adjacent tags", map[string]string{"If-None-Match": tag + tag}, http.StatusOK},
		{"malformed If-None-Match mixed wildcard", map[string]string{"If-None-Match": "*, " + tag}, http.StatusOK},
		{"malformed If-None-Match lowercase weak prefix", map[string]string{"If-None-Match": "w/" + tag}, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := request(t, client, http.MethodGet, ts.URL+"/opds/books", tc.headers)
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d; body %s", resp.StatusCode, tc.want, body)
			}
			if got := resp.Header.Get("Cache-Control"); got != "private, no-cache" {
				t.Fatalf("Cache-Control = %q", got)
			}
			if got := resp.Header.Get("ETag"); got != tag {
				t.Fatalf("ETag = %q, want %q", got, tag)
			}
			if tc.want == http.StatusNotModified && len(body) != 0 {
				t.Fatalf("304 body = %q", body)
			}
			if tc.want == http.StatusOK && (len(body) == 0 || !strings.Contains(string(body), "<feed")) {
				t.Fatalf("200 body = %q", body)
			}
			if tc.want == http.StatusPreconditionFailed && !strings.Contains(string(body), "precondition failed") {
				t.Fatalf("412 body = %q", body)
			}
		})
	}

	checkHeaders := func(name string, values []string, want int) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/opds/books", nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range values {
			req.Header.Add(name, value)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s %q = %d, want %d", name, values, resp.StatusCode, want)
		}
	}
	checkHeaders("If-None-Match", []string{`"other"`, tag}, http.StatusNotModified)
	checkHeaders("If-None-Match", []string{tag, "garbage"}, http.StatusOK)
	checkHeaders("If-Match", []string{`"other"`, tag}, http.StatusOK)
	checkHeaders("If-Match", []string{"*", tag}, http.StatusPreconditionFailed)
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
