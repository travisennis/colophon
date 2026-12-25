package httpserver_test

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/opds"
)

type richAuthor struct {
	Name string `xml:"name"`
}

type richEntry struct {
	Title        string       `xml:"title"`
	ID           string       `xml:"id"`
	Published    string       `xml:"published"`
	Authors      []richAuthor `xml:"author"`
	Contributors []richAuthor `xml:"contributor"`
	Issued       string       `xml:"http://purl.org/dc/terms/ issued"`
	Languages    []string     `xml:"http://purl.org/dc/terms/ language"`
	Publishers   []string     `xml:"http://purl.org/dc/terms/ publisher"`
	Identifiers  []string     `xml:"http://purl.org/dc/terms/ identifier"`
	Subjects     []struct {
		Term string `xml:"term,attr"`
	} `xml:"http://www.w3.org/2005/Atom category"`
	Summary string     `xml:"summary"`
	Content string     `xml:"content"`
	Links   []atomLink `xml:"link"`
}

type richFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	Entries []richEntry `xml:"entry"`
}

func TestFeedCarriesVerifiedPublicationMetadata(t *testing.T) {
	dir := t.TempDir()
	original := writeBook(t, dir, "opaque-file-9.epub", epubtest.Book{
		Titles: []epubtest.TitleSpec{
			{Text: "The Editor Verified Title", Type: "main", Language: "en", FileAs: "Editor Verified Title, The"},
			{Text: "Sous-titre", Type: "subtitle", Language: "fr"},
			{Text: "A Separate Subtitle", Type: "subtitle"},
		},
		CreatorSpecs: []epubtest.PersonSpec{{Name: "Ada Lovelace", Role: "aut"}},
		Contributors: []epubtest.PersonSpec{{Name: "Mira T.", Role: "trl"}},
		Identifiers: []epubtest.IdentifierSpec{
			{ID: "uid", Value: "urn:isbn:9780000000000", Scheme: "ISBN", Primary: true},
			{ID: "oclc", Value: "12345", Scheme: "OCLC"},
		},
		Publishers:  []string{"Acme Press"},
		Languages:   []string{"en", "fr"},
		Dates:       []epubtest.DateSpec{{Text: "1895", Event: "publication"}},
		Subjects:    []string{"Fantasy"},
		Series:      []epubtest.SeriesSpec{{Name: "Saga", Type: "series", Position: "2.5"}},
		Description: `<p>Tom &amp; <b>friends</b></p>`,
	})
	writeBook(t, dir, "anonymous.epub", epubtest.Book{Title: "Anonymous Book"})
	ts, lib := startServer(t, dir)

	var bookID string
	for _, book := range lib.List() {
		if book.Filename != "opaque-file-9.epub" {
			continue
		}
		bookID = book.ID
		if book.Title != "The Editor Verified Title: A Separate Subtitle" {
			t.Fatalf("title = %q", book.Title)
		}
		if book.TitleFallback {
			t.Fatal("unexpected filename fallback")
		}
		if !strings.Contains(book.Search.Text, "the editor verified title") {
			t.Fatalf("search text missing embedded title:\n%s", book.Search.Text)
		}
		if !strings.Contains(book.Search.Text, "a separate subtitle") {
			t.Fatalf("search text missing subtitle:\n%s", book.Search.Text)
		}
		if !strings.Contains(book.Search.Text, "mira t.") || !strings.Contains(book.Search.Text, "9780000000000") {
			t.Fatalf("search text missing translator or identifier:\n%s", book.Search.Text)
		}
		if strings.Contains(book.Search.Filename, "editor verified") {
			t.Fatalf("filename unexpectedly contains embedded title: %q", book.Search.Filename)
		}
	}
	if bookID == "" {
		t.Fatal("fixture book missing from library")
	}

	resp, raw := request(t, ts.Client(), "GET", ts.URL+"/opds/books", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if bytes.Contains(raw, []byte("<b>")) || bytes.Contains(raw, []byte("<script")) {
		t.Fatalf("unescaped markup in feed:\n%s", raw)
	}
	var feed richFeed
	if err := xml.Unmarshal(raw, &feed); err != nil {
		t.Fatalf("parse feed: %v\n%s", err, raw)
	}
	var entry richEntry
	found := false
	for _, candidate := range feed.Entries {
		if candidate.ID == bookID {
			entry = candidate
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("book %q missing from feed:\n%s", bookID, raw)
	}
	if entry.Title != "The Editor Verified Title: A Separate Subtitle" {
		t.Fatalf("title = %q", entry.Title)
	}
	if strings.Contains(entry.Title, "Sous-titre") {
		t.Fatalf("title concatenated translation: %q", entry.Title)
	}
	if entry.Issued != "1895" {
		t.Fatalf("issued = %q", entry.Issued)
	}
	if entry.Published != "" {
		t.Fatalf("published = %q, want omitted", entry.Published)
	}
	if len(entry.Authors) != 1 || entry.Authors[0].Name != "Ada Lovelace" {
		t.Fatalf("authors = %+v", entry.Authors)
	}
	if len(entry.Contributors) != 1 || entry.Contributors[0].Name != "Mira T." {
		t.Fatalf("contributors = %+v", entry.Contributors)
	}
	if len(entry.Languages) != 2 || entry.Languages[0] != "en" || entry.Languages[1] != "fr" {
		t.Fatalf("languages = %v", entry.Languages)
	}
	if len(entry.Publishers) != 1 || entry.Publishers[0] != "Acme Press" {
		t.Fatalf("publishers = %v", entry.Publishers)
	}
	if len(entry.Identifiers) != 2 || entry.Identifiers[0] != "urn:isbn:9780000000000" || entry.Identifiers[1] != "12345" {
		t.Fatalf("identifiers = %v", entry.Identifiers)
	}
	if len(entry.Subjects) != 1 || entry.Subjects[0].Term != "Fantasy" {
		t.Fatalf("subjects = %v", entry.Subjects)
	}
	if entry.Summary != "Tom & friends" {
		t.Fatalf("summary = %q", entry.Summary)
	}
	for _, want := range []string{"by Ada Lovelace", "translated by Mira T.", "series: Saga #2.5"} {
		if !strings.Contains(entry.Content, want) {
			t.Errorf("content %q missing %q", entry.Content, want)
		}
	}

	// Unknown author fallback remains intact.
	anonFound := false
	for _, candidate := range feed.Entries {
		if candidate.Title != "Anonymous Book" {
			continue
		}
		anonFound = true
		if !strings.HasPrefix(candidate.Content, "by unknown author") {
			t.Fatalf("anonymous content = %q", candidate.Content)
		}
	}
	if !anonFound {
		t.Fatal("anonymous book missing from feed")
	}

	acquisition := findContentLink(t, entry.Links, opds.AcquisitionRelation)
	resp, body := request(t, ts.Client(), "GET", resolveURL(t, ts.URL+"/opds/books", acquisition.Href), nil)
	if resp.StatusCode != 200 || !bytes.Equal(body, original) {
		t.Fatalf("download status = %d, equal = %v", resp.StatusCode, bytes.Equal(body, original))
	}
}
