package opds_test

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/library"
	"github.com/travisennis/colophon/internal/opds"
)

const atomNamespace = "http://www.w3.org/2005/Atom"

type atomFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	ID      string      `xml:"id"`
	Title   string      `xml:"title"`
	Updated string      `xml:"updated"`
	Author  atomAuthor  `xml:"author"`
	Links   []atomLink  `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

type atomAuthor struct {
	Name string `xml:"name"`
}

type atomLink struct {
	Rel    string `xml:"rel,attr"`
	Href   string `xml:"href,attr"`
	Type   string `xml:"type,attr"`
	Length int64  `xml:"length,attr"`
}

type atomEntry struct {
	Title   string       `xml:"title"`
	ID      string       `xml:"id"`
	Updated string       `xml:"updated"`
	Authors []atomAuthor `xml:"author"`
	Content string       `xml:"content"`
	Summary string       `xml:"summary"`
	Links   []atomLink   `xml:"link"`
}

func TestNavigationFeed(t *testing.T) {
	books := []library.Publication{{ID: "urn:colophon:edition:abc", Title: "One"}}
	data, err := opds.Navigation(books, time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`xmlns="`+atomNamespace+`"`)) {
		t.Fatal("missing Atom namespace")
	}
	var feed atomFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		t.Fatal(err)
	}
	if feed.ID != "urn:colophon:feed:root" {
		t.Fatalf("feed ID = %q", feed.ID)
	}
	if feed.Author.Name == "" {
		t.Fatal("missing feed author")
	}
	assertLink(t, feed.Links, "self", "/opds", opds.NavigationMediaType)
	assertLink(t, feed.Links, "start", "/opds", opds.NavigationMediaType)
	if len(feed.Entries) != 1 {
		t.Fatalf("entries = %d", len(feed.Entries))
	}
	entry := feed.Entries[0]
	if entry.Title != "All Books" || entry.ID != "urn:colophon:feed:books" {
		t.Fatalf("entry = %+v", entry)
	}
	assertLink(t, entry.Links, "subsection", "/opds/books", opds.AcquisitionMediaType)
	if _, err := time.Parse(time.RFC3339, entry.Updated); err != nil {
		t.Fatalf("updated = %q: %v", entry.Updated, err)
	}
}

func TestBooksFeedEscapesAndLinks(t *testing.T) {
	books := []library.Publication{{
		ID:       "urn:colophon:edition:abc",
		Title:    `Tom & <script>alert("x")</script>`,
		Creators: []string{`Ada & Bob <b>`},
		Modified: time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC),
		Size:     1234,
	}}
	data, err := opds.Books(books, time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("<script>")) || bytes.Contains(data, []byte("<b>")) {
		t.Fatalf("unescaped markup in feed:\n%s", data)
	}
	if !bytes.Contains(data, []byte("&lt;script&gt;")) || !bytes.Contains(data, []byte("&amp;")) {
		t.Fatalf("expected escaped text:\n%s", data)
	}
	var feed atomFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		t.Fatal(err)
	}
	if feed.ID != "urn:colophon:feed:books" {
		t.Fatalf("feed ID = %q", feed.ID)
	}
	if feed.Updated != "2024-05-06T07:08:09Z" {
		t.Fatalf("feed updated = %q", feed.Updated)
	}
	assertLink(t, feed.Links, "self", "/opds/books", opds.AcquisitionMediaType)
	assertLink(t, feed.Links, "start", "/opds", opds.NavigationMediaType)
	if len(feed.Entries) != 1 {
		t.Fatalf("entries = %d", len(feed.Entries))
	}
	entry := feed.Entries[0]
	if entry.Title != books[0].Title {
		t.Fatalf("title = %q", entry.Title)
	}
	if entry.ID != books[0].ID {
		t.Fatalf("entry ID = %q", entry.ID)
	}
	if len(entry.Authors) != 1 || entry.Authors[0].Name != books[0].Creators[0] {
		t.Fatalf("authors = %+v", entry.Authors)
	}
	if !strings.HasPrefix(entry.Content, "by ") || entry.Summary == entry.Content {
		t.Fatalf("content = %q, summary = %q", entry.Content, entry.Summary)
	}
	link := assertLink(t, entry.Links, opds.AcquisitionRelation, "/books/urn:colophon:edition:abc/download", library.EPUBMediaType)
	if link.Length != 1234 {
		t.Fatalf("link length = %d", link.Length)
	}
}

func TestAcquisitionEntriesHaveContentOrAlternate(t *testing.T) {
	books := []library.Publication{
		{ID: "urn:colophon:edition:with-author", Title: "With Author", Creators: []string{"Ada Lovelace"}},
		{ID: "urn:colophon:edition:no-author", Title: "No Author"},
	}
	data, err := opds.Books(books, time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	var feed atomFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		t.Fatal(err)
	}
	if len(feed.Entries) != len(books) {
		t.Fatalf("entries = %d, want %d", len(feed.Entries), len(books))
	}
	for _, entry := range feed.Entries {
		if !entryHasContentOrAlternate(entry) {
			t.Fatalf("entry %q has neither content nor alternate link: %+v", entry.ID, entry)
		}
		if strings.TrimSpace(entry.Content) == "" {
			t.Fatalf("entry %q content = %q, want text content", entry.ID, entry.Content)
		}
	}
}

func entryHasContentOrAlternate(entry atomEntry) bool {
	if strings.TrimSpace(entry.Content) != "" {
		return true
	}
	for _, link := range entry.Links {
		if link.Rel == "alternate" {
			return true
		}
	}
	return false
}

func TestEmptyBooksFeedIsValid(t *testing.T) {
	data, err := opds.Books(nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var feed atomFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		t.Fatal(err)
	}
	if len(feed.Entries) != 0 {
		t.Fatalf("entries = %d", len(feed.Entries))
	}
	if feed.Updated != "1970-01-01T00:00:00Z" {
		t.Fatalf("updated = %q", feed.Updated)
	}
}

func assertLink(t *testing.T, links []atomLink, rel, href, mediaType string) atomLink {
	t.Helper()
	for _, link := range links {
		if link.Rel == rel && link.Href == href && link.Type == mediaType {
			return link
		}
	}
	t.Fatalf("missing link rel=%q href=%q type=%q in %+v", rel, href, mediaType, links)
	return atomLink{}
}
