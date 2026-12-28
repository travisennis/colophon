package httpserver_test

import (
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/library"
	"github.com/travisennis/colophon/internal/opds"
)

const (
	browseMainTitle     = "The Glass Atlas: A Map of Tides"
	browseSeriesName    = "Tales & Legends — Édition"
	browseSharedSubject = "Café & Thé"
	browseAuthor        = "Zoë & Co"
	browseTranslator    = "Mira Sølver"
	browseISBN          = "urn:isbn:9780000000123"
)

var browseShelfTitles = []string{"Prelude at Half", "Volume Two", browseMainTitle, "Volume Ten", "Unnumbered Atlas"}

func writeBrowseShelf(t *testing.T, dir string) {
	t.Helper()
	writeBook(t, dir, "opaque-main.epub", epubtest.Book{
		Titles:       []epubtest.TitleSpec{{Text: "The Glass Atlas", Type: "main"}, {Text: "A Map of Tides", Type: "subtitle"}},
		CreatorSpecs: []epubtest.PersonSpec{{Name: browseAuthor, Role: "aut"}},
		Contributors: []epubtest.PersonSpec{{Name: browseTranslator, Role: "trl"}},
		Identifiers:  []epubtest.IdentifierSpec{{Value: browseISBN, Scheme: "ISBN", Primary: true}},
		Subjects:     []string{browseSharedSubject, "Sci-Fi & Fantasy — Ünïcode"},
		Series:       []epubtest.SeriesSpec{{Name: browseSeriesName, Type: "series", Position: "2.5"}},
	})
	for _, b := range []struct{ name, title, pos string }{
		{"opaque-half.epub", "Prelude at Half", "0.5"}, {"opaque-two.epub", "Volume Two", "2"},
		{"opaque-ten.epub", "Volume Ten", "10"}, {"opaque-blank.epub", "Unnumbered Atlas", ""},
	} {
		writeBook(t, dir, b.name, epubtest.Book{Title: b.title, Creators: []string{"Sam Plain"},
			Subjects: []string{browseSharedSubject},
			Series:   []epubtest.SeriesSpec{{Name: browseSeriesName, Type: "series", Position: b.pos}}})
	}
}

func browseGetFeed(t *testing.T, client *http.Client, target, wantType string) atomFeed {
	t.Helper()
	resp, raw := request(t, client, http.MethodGet, target, nil)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != wantType {
		t.Fatalf("GET %s = %d %q, want 200 %q", target, resp.StatusCode, resp.Header.Get("Content-Type"), wantType)
	}
	var feed atomFeed
	if err := xml.Unmarshal(raw, &feed); err != nil || feed.XMLName.Space != atomNamespace || feed.Author.Name == "" {
		t.Fatalf("GET %s invalid Atom feed: %v\n%s", target, err, raw)
	}
	return feed
}

func browseBooks(t *testing.T, client *http.Client, base string) (map[string]atomEntry, map[string]atomEntry) {
	t.Helper()
	byTitle, byID := map[string]atomEntry{}, map[string]atomEntry{}
	for _, e := range browseGetFeed(t, client, base+"/opds/books", opds.AcquisitionMediaType).Entries {
		byTitle[e.Title], byID[e.ID] = e, e
		findLink(t, e.Links, opds.AcquisitionRelation, library.EPUBMediaType)
	}
	return byTitle, byID
}

func browseAssertSameAcquisition(t *testing.T, got, want atomEntry) {
	t.Helper()
	if got.ID != want.ID {
		t.Fatalf("entry ID = %q, want %q", got.ID, want.ID)
	}
	gotLink := findLink(t, got.Links, opds.AcquisitionRelation, library.EPUBMediaType)
	wantLink := findLink(t, want.Links, opds.AcquisitionRelation, library.EPUBMediaType)
	if gotLink != wantLink || gotLink.Href == "" {
		t.Fatalf("entry %q acquisition = %+v, want %+v", got.ID, gotLink, wantLink)
	}
}

func browseGroupFeed(t *testing.T, client *http.Client, baseURL, route, name, count string) atomFeed {
	t.Helper()
	var entry atomEntry
	for _, e := range browseGetFeed(t, client, baseURL+route, opds.NavigationMediaType).Entries {
		if e.Title == name {
			entry = e
			break
		}
	}
	if entry.Title == "" || !strings.Contains(entry.Content, count) {
		t.Fatalf("%s group %q missing or count != %q: %+v", route, name, count, entry)
	}
	link := findLink(t, entry.Links, opds.SubsectionRelation, opds.AcquisitionMediaType)
	resolved := resolveURL(t, baseURL+route, link.Href)
	u, err := url.Parse(resolved)
	if err != nil || !strings.HasPrefix(u.Path, route+"/") || u.Path == route+"/" ||
		strings.Contains(u.Path, name) || strings.ContainsAny(link.Href, " \t\r\n") {
		t.Fatalf("%s group %q link is not an escaped opaque URL: %q", route, name, link.Href)
	}
	return browseGetFeed(t, client, resolved, opds.AcquisitionMediaType)
}

func browseNext(t *testing.T, links []atomLink, base, q string, page int, limit string) string {
	t.Helper()
	for _, link := range links {
		if link.Rel != "next" {
			continue
		}
		resolved := resolveURL(t, base, link.Href)
		u, err := url.Parse(resolved)
		if err != nil {
			t.Fatalf("next link %q: %v", link.Href, err)
		}
		v := u.Query()
		if u.Path != "/opds/search" || v.Get("q") != q || v.Get("page") != fmt.Sprint(page) || v.Get("limit") != limit {
			t.Fatalf("next link %q = %s", link.Href, resolved)
		}
		return resolved
	}
	return ""
}

func TestBrowseShelf(t *testing.T) {
	dir := t.TempDir()
	writeBrowseShelf(t, dir)
	ts, _ := startServer(t, dir)
	client := ts.Client()
	rootURL := ts.URL + "/opds"
	wanted := map[string]string{"/opds/books": opds.AcquisitionMediaType, "/opds/recent": opds.AcquisitionMediaType,
		"/opds/authors": opds.NavigationMediaType, "/opds/series": opds.NavigationMediaType, "/opds/subjects": opds.NavigationMediaType}
	visited := map[string]bool{}
	for _, e := range browseGetFeed(t, client, rootURL, opds.NavigationMediaType).Entries {
		for _, link := range e.Links {
			if link.Rel != opds.SubsectionRelation {
				continue
			}
			target := resolveURL(t, rootURL, link.Href)
			u, err := url.Parse(target)
			if err != nil {
				t.Fatalf("root link %q: %v", link.Href, err)
			}
			if wantType, ok := wanted[u.Path]; ok {
				if link.Type != wantType {
					t.Errorf("root link %s type = %q, want %q", u.Path, link.Type, wantType)
				}
				browseGetFeed(t, client, target, wantType)
				visited[u.Path] = true
			}
		}
	}
	for path := range wanted {
		if !visited[path] {
			t.Fatalf("root missing subsection %s", path)
		}
	}

	books, byID := browseBooks(t, client, ts.URL)
	authorFeed := browseGroupFeed(t, client, ts.URL, "/opds/authors", browseAuthor, "1 book")
	if len(authorFeed.Entries) != 1 {
		t.Fatalf("author entries = %d, want 1", len(authorFeed.Entries))
	}
	browseAssertSameAcquisition(t, authorFeed.Entries[0], books[browseMainTitle])
	seriesFeed := browseGroupFeed(t, client, ts.URL, "/opds/series", browseSeriesName, "5 books")
	if len(seriesFeed.Entries) != len(browseShelfTitles) {
		t.Fatalf("series entries = %d, want %d", len(seriesFeed.Entries), len(browseShelfTitles))
	}
	for i, title := range browseShelfTitles {
		browseAssertSameAcquisition(t, seriesFeed.Entries[i], books[title])
	}
	subjectFeed := browseGroupFeed(t, client, ts.URL, "/opds/subjects", browseSharedSubject, "5 books")
	if len(subjectFeed.Entries) != len(browseShelfTitles) {
		t.Fatalf("subject entries = %d, want %d", len(subjectFeed.Entries), len(browseShelfTitles))
	}
	seen := map[string]bool{}
	for _, e := range subjectFeed.Entries {
		want, ok := byID[e.ID]
		if !ok || seen[e.ID] {
			t.Fatalf("subject entry %q unexpected or duplicate", e.ID)
		}
		seen[e.ID] = true
		browseAssertSameAcquisition(t, e, want)
	}
}

func TestBrowseCanonicalGroupFeed(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "a.epub", epubtest.Book{Title: "Alpha", Subjects: []string{"Caf\u00e9"}})
	writeBook(t, dir, "b.epub", epubtest.Book{Title: "Beta", Subjects: []string{"Cafe\u0301"}})
	writeBook(t, dir, "c.epub", epubtest.Book{Title: "Gamma", Subjects: []string{"Cafe"}})
	ts, _ := startServer(t, dir)
	client := ts.Client()
	groups := browseGetFeed(t, client, ts.URL+"/opds/subjects", opds.NavigationMediaType)
	if len(groups.Entries) != 2 {
		t.Fatalf("subject groups = %d, want 2", len(groups.Entries))
	}
	feed := browseGroupFeed(t, client, ts.URL, "/opds/subjects", "Caf\u00e9", "2 books")
	if len(feed.Entries) != 2 {
		t.Fatalf("canonical group entries = %d, want 2", len(feed.Entries))
	}
}

func TestBrowseSearch(t *testing.T) {
	dir := t.TempDir()
	writeBrowseShelf(t, dir)
	ts, _ := startServer(t, dir)
	client := ts.Client()
	books, byID := browseBooks(t, client, ts.URL)
	want := books[browseMainTitle]
	for _, tc := range []struct{ name, query string }{
		{"subtitle", "map of tides"}, {"accented name", "zoe"},
		{"translator", "mira solver"}, {"isbn", "9780000000123"}, {"hyphenated isbn", "978-0-000-00012-3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			feed := browseGetFeed(t, client, ts.URL+"/opds/search?"+url.Values{"q": {tc.query}}.Encode(), opds.AcquisitionMediaType)
			if len(feed.Entries) != 1 {
				t.Fatalf("search %q entries = %d, want 1", tc.query, len(feed.Entries))
			}
			browseAssertSameAcquisition(t, feed.Entries[0], want)
		})
	}
	q := "café & thé"
	pageURL := ts.URL + "/opds/search?q=" + url.QueryEscape(q) + "&page=1&limit=2"
	seen := map[string]bool{}
	pages := 0
	for page := 1; pageURL != ""; page++ {
		pages++
		feed := browseGetFeed(t, client, pageURL, opds.AcquisitionMediaType)
		if len(feed.Entries) == 0 || len(feed.Entries) > 2 {
			t.Fatalf("page %d entries = %d", page, len(feed.Entries))
		}
		for _, e := range feed.Entries {
			want, ok := byID[e.ID]
			if !ok || seen[e.ID] {
				t.Fatalf("page %d unexpected or duplicate entry %q", page, e.ID)
			}
			seen[e.ID] = true
			browseAssertSameAcquisition(t, e, want)
		}
		pageURL = browseNext(t, feed.Links, pageURL, q, page+1, "2")
	}
	if len(seen) != len(browseShelfTitles) || pages != 3 {
		t.Fatalf("search returned %d/%d entries over %d pages", len(seen), len(browseShelfTitles), pages)
	}
}
