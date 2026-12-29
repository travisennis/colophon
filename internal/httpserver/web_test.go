package httpserver_test

import (
	"bytes"
	"encoding/json"
	htmlpkg "html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/library"
	"github.com/travisennis/colophon/internal/opds"
)

type webBook struct {
	ID, Title, Description, DescriptionSource, URL, Thumbnail, Download string
	Authors, Translators                                                []string
}

type webPage struct {
	Page, Limit, Total int
	Books              []webBook
}

func webGet(t *testing.T, c *http.Client, target, ct string, out any) []byte {
	t.Helper()
	resp, raw := request(t, c, http.MethodGet, target, nil)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), ct) {
		t.Fatalf("GET %s = %d %q", target, resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("GET %s: %v\n%s", target, err, raw)
		}
	}
	return raw
}

func webNoLeak(t *testing.T, label string, body []byte, dir string) {
	for _, bad := range []string{dir, ".epub", "data:image", "/9j/", "\xff\xd8\xff", "diagnostic", "warnings"} {
		if strings.Contains(string(body), bad) {
			t.Fatalf("%s leaks %q", label, bad)
		}
	}
}

func TestWebCatalog(t *testing.T) {
	dir := t.TempDir()
	writeBrowseShelf(t, dir)
	title := `<b>Danger</b> & "Tides"`
	writeBook(t, dir, "timeless-cover.epub", epubtest.Book{Title: "Timeless Cover", Creators: []string{"Cover Author"}, Covers: []epubtest.CoverSpec{{}}})
	original := writeBook(t, dir, "hidden-name-7.epub", epubtest.Book{
		Title: title, CreatorSpecs: []epubtest.PersonSpec{{Name: browseAuthor, Role: "aut"}},
		Contributors: []epubtest.PersonSpec{{Name: browseTranslator, Role: "trl"}},
		Description:  `<p>Mapped <b>tides</b> &amp; storms</p>`, Covers: []epubtest.CoverSpec{{}},
	})
	if err := os.WriteFile(filepath.Join(dir, "private-diagnostic-998.epub"), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	ts, lib := startServer(t, dir)
	c, before := ts.Client(), lib.SourceOpens()
	var all webPage
	webNoLeak(t, "list JSON", webGet(t, c, ts.URL+"/api/books?limit=100", "application/json", &all), dir)
	if all.Page != 1 || all.Limit != 100 || all.Total != 7 || len(all.Books) != 7 {
		t.Fatalf("full page = %+v", all)
	}
	byTitle := map[string]webBook{}
	for _, b := range all.Books {
		byTitle[b.Title] = b
	}
	mainID, detailID, cover := byTitle[browseMainTitle].ID, byTitle[title].ID, byTitle["Timeless Cover"]
	var page webPage
	webNoLeak(t, "page JSON", webGet(t, c, ts.URL+"/api/books?limit=2&page=2", "application/json", &page), dir)
	if page.Page != 2 || page.Limit != 2 || page.Total != all.Total || len(page.Books) != 2 ||
		page.Books[0].ID != all.Books[2].ID || page.Books[1].ID != all.Books[3].ID {
		t.Fatalf("paged JSON = %+v", page)
	}
	for _, b := range page.Books {
		if b.ID == "" || b.Title == "" || len(b.Authors) == 0 || b.URL == "" || b.Download == "" {
			t.Fatalf("incomplete book JSON: %+v", b)
		}
	}
	pageHTMLRaw := webGet(t, c, ts.URL+"/?limit=2&page=2", "text/html", nil)
	webNoLeak(t, "page HTML", pageHTMLRaw, dir)
	pageHTML := string(pageHTMLRaw)
	if !strings.Contains(pageHTML, htmlpkg.EscapeString(page.Books[0].Title)) || !strings.Contains(pageHTML, htmlpkg.EscapeString(page.Books[1].Title)) {
		t.Fatalf("page HTML missing paged titles")
	}
	if strings.Contains(pageHTML, htmlpkg.EscapeString(all.Books[0].Title)) || strings.Contains(pageHTML, htmlpkg.EscapeString(all.Books[4].Title)) {
		t.Fatalf("page HTML includes off-page titles")
	}
	if !strings.Contains(pageHTML, `rel="prev" href="/?limit=2"`) || !strings.Contains(pageHTML, `rel="next" href="/?limit=2&amp;page=3"`) {
		t.Fatalf("page HTML missing pagination links")
	}
	var found webPage
	webGet(t, c, ts.URL+"/api/books?q=map%20of%20tides", "application/json", &found)
	if len(found.Books) != 1 || found.Books[0].ID != mainID {
		t.Fatalf("search q = %+v", found)
	}
	searchHTML := string(webGet(t, c, ts.URL+"/?q=map%20of%20tides", "text/html", nil))
	if !strings.Contains(searchHTML, browseMainTitle) || strings.Contains(searchHTML, "Prelude at Half") {
		t.Fatalf("HTML search did not filter results")
	}
	var asc, desc webPage
	webGet(t, c, ts.URL+"/api/books?sort=title&limit=100", "application/json", &asc)
	webGet(t, c, ts.URL+"/api/books?sort=title&reverse=1&limit=100", "application/json", &desc)
	if len(asc.Books) != 7 || len(desc.Books) != 7 {
		t.Fatalf("sort counts = %d, %d", len(asc.Books), len(desc.Books))
	}
	for i := range asc.Books {
		if desc.Books[i].ID != asc.Books[len(asc.Books)-1-i].ID {
			t.Fatalf("reverse sort mismatch at %d", i)
		}
	}
	var detail webBook
	webNoLeak(t, "detail JSON", webGet(t, c, ts.URL+"/api/books/"+detailID, "application/json", &detail), dir)
	if detail.ID != detailID || detail.Title != title || detail.Description != "Mapped tides & storms" ||
		len(detail.Authors) != 1 || detail.Authors[0] != browseAuthor ||
		len(detail.Translators) != 1 || detail.Translators[0] != browseTranslator ||
		!strings.EqualFold(detail.DescriptionSource, "epub") {
		t.Fatalf("detail JSON = %+v", detail)
	}
	detailHTMLRaw := webGet(t, c, ts.URL+"/books/"+detailID, "text/html", nil)
	webNoLeak(t, "detail HTML", detailHTMLRaw, dir)
	if got := lib.SourceOpens(); got != before {
		t.Fatalf("browsing opened %d additional sources", got-before)
	}
	detailHTML := string(detailHTMLRaw)
	if !strings.Contains(detailHTML, htmlpkg.EscapeString(title)) || strings.Contains(detailHTML, "<b>Danger</b>") ||
		!strings.Contains(detailHTML, htmlpkg.EscapeString(detail.Description)) {
		t.Fatalf("detail HTML missing escaped title or description")
	}
	if !regexp.MustCompile(`(?is)(translator|translated by|translation by).{0,160}` + regexp.QuoteMeta(browseTranslator)).MatchString(detailHTML) {
		t.Fatalf("translator not shown separately")
	}
	if !regexp.MustCompile(`(?is)((source|from)[^<>]{0,40}epub|epub[^<>]{0,40}(source|from)|description.{0,200}epub)`).MatchString(detailHTML) {
		t.Fatalf("missing EPUB description attribution")
	}
	if !strings.Contains(detailHTML, "/download") {
		t.Fatalf("download link missing from detail HTML")
	}
	resp, img := request(t, c, http.MethodGet, resolveURL(t, ts.URL, cover.Thumbnail), nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/jpeg" || !bytes.HasPrefix(img, []byte{0xff, 0xd8}) {
		t.Fatalf("thumbnail = %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	resp, downloaded := request(t, c, http.MethodGet, resolveURL(t, ts.URL, detail.Download), nil)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != library.EPUBMediaType || !bytes.Equal(downloaded, original) {
		t.Fatalf("download = %d %q, equal = %v", resp.StatusCode, resp.Header.Get("Content-Type"), bytes.Equal(downloaded, original))
	}
	for path, want := range map[string]int{
		"/api/books?page=0": 400, "/api/books?page=99": 400, "/api/books?limit=0": 400, "/api/books?limit=101": 400,
		"/?page=0": 400, "/?limit=101": 400, "/api/books/missing": 404, "/books/missing": 404,
	} {
		if resp, _ := request(t, c, http.MethodGet, ts.URL+path, nil); resp.StatusCode != want {
			t.Errorf("GET %s = %d, want %d", path, resp.StatusCode, want)
		}
	}
	emptyTS, _ := startServer(t, t.TempDir())
	var empty webPage
	webGet(t, emptyTS.Client(), emptyTS.URL+"/api/books", "application/json", &empty)
	if empty.Total != 0 || empty.Books == nil || len(empty.Books) != 0 {
		t.Fatalf("empty catalog = %+v", empty)
	}
	webGet(t, emptyTS.Client(), emptyTS.URL+"/", "text/html", nil)
}

func TestWebGroupNavigationAndAssets(t *testing.T) {
	dir := t.TempDir()
	writeBrowseShelf(t, dir)
	ts, _ := startServer(t, dir)
	client := ts.Client()
	var directory struct {
		Groups []struct {
			Name, URL string
			Count     int
		}
	}
	webGet(t, client, ts.URL+"/api/books?shelf=series&limit=2&q=caf%C3%A9+%26+th%C3%A9", "application/json", &directory)
	if len(directory.Groups) != 1 || directory.Groups[0].Name != browseSeriesName || directory.Groups[0].Count != 5 {
		t.Fatalf("unexpected series %+v", directory)
	}
	target := directory.Groups[0].URL
	if !strings.HasPrefix(target, "/?") || !strings.Contains(target, "group=") || !strings.Contains(target, "q=caf%C3%A9+%26+th%C3%A9") {
		t.Fatal(target)
	}
	var result struct {
		Books          []webBook
		Next, Previous string
	}
	webGet(t, client, ts.URL+"/api/books"+target[1:]+"&reverse=1", "application/json", &result)
	if len(result.Books) != 2 || result.Books[0].Title != "Volume Ten" || !strings.HasPrefix(result.Next, "/api/books?") {
		t.Fatalf("unexpected group %+v", result)
	}
	var second webPage
	webGet(t, client, ts.URL+result.Next, "application/json", &second)
	if len(second.Books) != 2 || second.Books[0].Title != "Volume Two" || second.Total != 5 {
		t.Fatalf("next page %+v", second)
	}
	detail := webGet(t, client, ts.URL+second.Books[0].URL, "text/html", nil)
	if !strings.Contains(htmlpkg.UnescapeString(string(detail)), strings.TrimPrefix(result.Next, "/api/books")) {
		t.Fatal("detail lost the return page")
	}
	resp, body := request(t, client, "GET", ts.URL+"/", nil)
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'none'") || resp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("missing browser protections")
	}
	for file, mime := range map[string]string{"catalog.css": "text/css", "catalog.js": "text/javascript"} {
		path := "/assets/" + file
		if !bytes.Contains(body, []byte(path)) || len(webGet(t, client, ts.URL+path, mime, nil)) == 0 {
			t.Errorf("missing asset %s", file)
		}
	}
}

func searchForm(t *testing.T, raw string) (string, url.Values) {
	t.Helper()
	form := regexp.MustCompile(`(?s)<form[^>]*action="([^"]+)"[^>]*>(.*?)</form>`).FindStringSubmatch(raw)
	if form == nil {
		t.Fatal("search form missing")
	}
	params := url.Values{}
	for _, match := range regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`).FindAllStringSubmatch(form[2], -1) {
		params.Set(htmlpkg.UnescapeString(match[1]), htmlpkg.UnescapeString(match[2]))
	}
	return htmlpkg.UnescapeString(form[1]), params
}

func TestSearchFormClearingReturnsLibraryList(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "one.epub", epubtest.Book{Title: "Alpha Book", Creators: []string{"Author"}})
	writeBook(t, dir, "two.epub", epubtest.Book{Title: "Beta Book", Creators: []string{"Author"}})
	ts, _ := startServer(t, dir)
	client := ts.Client()
	raw := string(webGet(t, client, ts.URL+"/?shelf=search&q=Alpha", "text/html", nil))
	action, params := searchForm(t, raw)
	if params.Get("shelf") != "search" {
		t.Fatalf("search form shelf = %q, want search", params.Get("shelf"))
	}
	// Simulate clearing the visible search input and submitting the form.
	params.Set("q", "")
	resp, body := request(t, client, http.MethodGet, ts.URL+action+"?"+params.Encode(), nil)
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("<title>All books · Colophon</title>")) || !bytes.Contains(body, []byte("Alpha Book")) || !bytes.Contains(body, []byte("Beta Book")) {
		t.Fatalf("cleared search = %d %s", resp.StatusCode, body)
	}
}

func TestSearchFormEditingPreservesSearchShelf(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "one.epub", epubtest.Book{Title: "Alpha Book", Creators: []string{"Author"}})
	writeBook(t, dir, "two.epub", epubtest.Book{Title: "Beta Book", Creators: []string{"Author"}})
	ts, _ := startServer(t, dir)
	client := ts.Client()
	raw := string(webGet(t, client, ts.URL+"/?shelf=search&q=Alpha", "text/html", nil))
	action, params := searchForm(t, raw)
	if params.Get("shelf") != "search" {
		t.Fatalf("search form shelf = %q, want search", params.Get("shelf"))
	}
	// Simulate editing the query without clearing it first.
	params.Set("q", "Beta")
	resp, body := request(t, client, http.MethodGet, ts.URL+action+"?"+params.Encode(), nil)
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("<title>Search results · Colophon</title>")) ||
		!bytes.Contains(body, []byte("Matching “Beta”")) || !bytes.Contains(body, []byte("Beta Book")) || bytes.Contains(body, []byte("Alpha Book")) {
		t.Fatalf("edited search = %d %s", resp.StatusCode, body)
	}
}

func detailBack(t *testing.T, client *http.Client, target string) string {
	t.Helper()
	raw := string(webGet(t, client, target, "text/html", nil))
	match := regexp.MustCompile(`<a class="back" href="([^"]+)">`).FindStringSubmatch(raw)
	if match == nil {
		t.Fatalf("GET %s: back link missing", target)
	}
	return htmlpkg.UnescapeString(match[1])
}

func TestDetailContextValidation(t *testing.T) {
	dir := t.TempDir()
	writeBrowseShelf(t, dir)
	ts, _ := startServer(t, dir)
	client := ts.Client()
	var page webPage
	webGet(t, client, ts.URL+"/api/books?limit=100", "application/json", &page)
	if len(page.Books) == 0 {
		t.Fatal("no books")
	}
	detail := ts.URL + "/books/" + page.Books[0].ID
	apiDetailURL := ts.URL + "/api/books/" + page.Books[0].ID
	apiBaseline := webGet(t, client, apiDetailURL, "application/json", nil)
	var apiDetail webBook
	webGet(t, client, apiDetailURL+"?page=999&shelf=authors&group=deadbeef", "application/json", &apiDetail)
	if apiDetail.ID != page.Books[0].ID {
		t.Fatalf("API detail with list context = %+v", apiDetail)
	}
	var directory struct {
		Groups []struct {
			URL string
		}
	}
	webGet(t, client, ts.URL+"/api/books?shelf=series&limit=100", "application/json", &directory)
	if len(directory.Groups) != 1 {
		t.Fatalf("series groups = %+v", directory.Groups)
	}
	group, err := url.Parse(directory.Groups[0].URL)
	if err != nil {
		t.Fatal(err)
	}
	valid := group.Query()
	valid.Set("limit", "2")
	valid.Set("page", "2")
	valid.Set("reverse", "1")
	validQuery := valid.Encode()
	overflow := group.Query()
	overflow.Set("limit", "2")
	overflow.Set("page", "999")
	overflow.Set("reverse", "1")

	validated := map[string]string{
		"?" + validQuery:  "/?" + validQuery,
		"?shelf=authors":  "/?shelf=authors",
		"?limit=2&page=2": "/?limit=2&page=2",
	}
	invalid := []string{
		"?page=999",
		"?shelf=genres",
		"?shelf=authors&group=deadbeef",
		"?shelf=series&sort=position",
		"?shelf=books&group=deadbeef",
		"?limit=abc",
		"?unknown=1",
		"?page=1&page=2",
		"?" + overflow.Encode(),
	}
	for path, want := range validated {
		if got := detailBack(t, client, detail+path); got != want {
			t.Errorf("valid context %s back = %q, want %q", path, got, want)
		}
		if resp, _ := request(t, client, http.MethodGet, ts.URL+want, nil); resp.StatusCode != http.StatusOK {
			t.Errorf("valid back target %s = %d", want, resp.StatusCode)
		}
	}
	for _, path := range invalid {
		if got := detailBack(t, client, detail+path); got != "/" {
			t.Errorf("invalid context %s back = %q, want default /", path, got)
		}
		if got := webGet(t, client, apiDetailURL+path, "application/json", nil); !bytes.Equal(got, apiBaseline) {
			t.Errorf("API detail changed for list context %s", path)
		}
	}
	for path, want := range map[string]int{
		"/books/missing?page=999":        http.StatusNotFound,
		"/books/missing?limit=abc":       http.StatusNotFound,
		"/api/books/missing?page=999":    http.StatusNotFound,
		"/?page=999":                     http.StatusBadRequest,
		"/?shelf=series&sort=position":   http.StatusBadRequest,
		"/?shelf=books&group=deadbeef":   http.StatusBadRequest,
		"/?limit=abc":                    http.StatusBadRequest,
		"/?shelf=genres":                 http.StatusNotFound,
		"/?shelf=authors&group=deadbeef": http.StatusNotFound,
		"/api/books?page=999":            http.StatusBadRequest,
		"/api/books?shelf=genres":        http.StatusNotFound,
	} {
		if resp, _ := request(t, client, http.MethodGet, ts.URL+path, nil); resp.StatusCode != want {
			t.Errorf("GET %s = %d, want %d", path, resp.StatusCode, want)
		}
	}
}

func TestWebTranslatorCreator(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "book.epub", epubtest.Book{Title: "Two credits", CreatorSpecs: []epubtest.PersonSpec{
		{Name: "Alex North", Role: "aut"}, {Name: "Rae South", Role: "trl"},
	}})
	ts, _ := startServer(t, dir)
	var page webPage
	webGet(t, ts.Client(), ts.URL+"/api/books", "application/json", &page)
	if len(page.Books) != 1 || strings.Join(page.Books[0].Authors, ",") != "Alex North" || strings.Join(page.Books[0].Translators, ",") != "Rae South" {
		t.Fatalf("mixed roles %+v", page)
	}
	feed := browseGetFeed(t, ts.Client(), ts.URL+"/opds/books", opds.AcquisitionMediaType)
	entry := feed.Entries[0]
	if entry.ID != page.Books[0].ID || len(entry.Authors) != 1 || entry.Authors[0].Name != "Alex North" || !strings.Contains(entry.Content, "translated by Rae South") {
		t.Fatalf("unexpected OPDS credits %+v", entry)
	}
}
