// Package opds renders library results as OPDS 1.2 Atom feeds.
package opds

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/travisennis/colophon/internal/library"
)

const (
	// NavigationMediaType is the OPDS navigation feed media type.
	NavigationMediaType = "application/atom+xml;profile=opds-catalog;kind=navigation"
	// AcquisitionMediaType is the OPDS acquisition feed media type.
	AcquisitionMediaType = "application/atom+xml;profile=opds-catalog;kind=acquisition"
	// AcquisitionRelation is the standard OPDS acquisition link relation.
	AcquisitionRelation = "http://opds-spec.org/acquisition"
	// SubsectionRelation is the standard OPDS navigation entry relation.
	SubsectionRelation = "subsection"

	navigationPath = "/opds"
	booksPath      = "/opds/books"
	feedAuthorName = "Colophon"
)

var epoch = time.Unix(0, 0).UTC()

type feedXML struct {
	XMLName xml.Name   `xml:"http://www.w3.org/2005/Atom feed"`
	ID      string     `xml:"id"`
	Title   string     `xml:"title"`
	Updated string     `xml:"updated"`
	Author  authorXML  `xml:"author"`
	Links   []linkXML  `xml:"link"`
	Entries []entryXML `xml:"entry,omitempty"`
}

type authorXML struct {
	Name string `xml:"name"`
}

type linkXML struct {
	Rel    string `xml:"rel,attr"`
	Href   string `xml:"href,attr"`
	Type   string `xml:"type,attr,omitempty"`
	Length int64  `xml:"length,attr,omitempty"`
}

type textXML struct {
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}

type entryXML struct {
	Title   string      `xml:"title"`
	ID      string      `xml:"id"`
	Updated string      `xml:"updated"`
	Authors []authorXML `xml:"author,omitempty"`
	Content *textXML    `xml:"content,omitempty"`

	Links []linkXML `xml:"link"`
}

// Navigation renders the root OPDS navigation feed.
func Navigation(books []library.Publication) ([]byte, error) {
	updated := feedUpdated(books)
	count := len(books)
	feed := feedXML{
		ID:      "urn:colophon:feed:root",
		Title:   "Colophon",
		Updated: formatTime(updated),
		Author:  authorXML{Name: feedAuthorName},
		Links: []linkXML{
			{Rel: "self", Href: navigationPath, Type: NavigationMediaType},
			{Rel: "start", Href: navigationPath, Type: NavigationMediaType},
		},
		Entries: []entryXML{{
			Title:   "All Books",
			ID:      "urn:colophon:feed:books",
			Updated: formatTime(updated),
			Content: &textXML{Type: "text", Text: formatCount(count)},
			Links: []linkXML{{
				Rel:  SubsectionRelation,
				Href: booksPath,
				Type: AcquisitionMediaType,
			}},
		}},
	}
	return marshalFeed(feed)
}

// Books renders the acquisition feed for all books.
func Books(books []library.Publication) ([]byte, error) {
	updated := feedUpdated(books)
	entries := make([]entryXML, 0, len(books))
	for _, book := range books {
		entries = append(entries, bookEntry(book))
	}
	feed := feedXML{
		ID:      "urn:colophon:feed:books",
		Title:   "All Books",
		Updated: formatTime(updated),
		Author:  authorXML{Name: feedAuthorName},
		Links: []linkXML{
			{Rel: "self", Href: booksPath, Type: AcquisitionMediaType},
			{Rel: "start", Href: navigationPath, Type: NavigationMediaType},
		},
		Entries: entries,
	}
	return marshalFeed(feed)
}

func bookEntry(book library.Publication) entryXML {
	authors := make([]authorXML, 0, len(book.Creators))
	for _, creator := range book.Creators {
		authors = append(authors, authorXML{Name: creator})
	}
	return entryXML{
		Title:   book.Title,
		ID:      book.ID,
		Updated: formatTime(book.Modified),
		Authors: authors,
		Content: &textXML{Type: "text", Text: bookDescription(book)},
		Links: []linkXML{{
			Rel:    AcquisitionRelation,
			Href:   downloadHref(book.ID),
			Type:   library.EPUBMediaType,
			Length: book.Size,
		}},
	}
}

func bookDescription(book library.Publication) string {
	if len(book.Creators) > 0 {
		return "by " + strings.Join(book.Creators, ", ")
	}
	return "by unknown author"
}

func downloadHref(id string) string {
	return "/books/" + url.PathEscape(id) + "/download"
}

func formatCount(count int) string {
	if count == 1 {
		return "1 book"
	}
	return fmt.Sprintf("%d books", count)
}

func feedUpdated(books []library.Publication) time.Time {
	updated := epoch
	for _, book := range books {
		if book.Modified.After(updated) {
			updated = book.Modified
		}
	}
	return updated
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		t = epoch
	}
	return t.UTC().Format(time.RFC3339)
}

func marshalFeed(feed feedXML) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(xml.Header)
	enc := xml.NewEncoder(&buf)
	enc.Indent("", "  ")
	if err := enc.Encode(feed); err != nil {
		return nil, err
	}
	if err := enc.Flush(); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}
