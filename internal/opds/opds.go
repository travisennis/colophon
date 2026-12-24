// Package opds renders library results as OPDS 1.2 Atom feeds.
package opds

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/travisennis/colophon/internal/epub"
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
	Title        string      `xml:"title"`
	ID           string      `xml:"id"`
	Updated      string      `xml:"updated"`
	Published    string      `xml:"published,omitempty"`
	Authors      []authorXML `xml:"author,omitempty"`
	Contributors []authorXML `xml:"contributor,omitempty"`

	Issued      string   `xml:"http://purl.org/dc/terms/ issued,omitempty"`
	Languages   []string `xml:"http://purl.org/dc/terms/ language,omitempty"`
	Publishers  []string `xml:"http://purl.org/dc/terms/ publisher,omitempty"`
	Identifiers []string `xml:"http://purl.org/dc/terms/ identifier,omitempty"`
	Subjects    []string `xml:"http://purl.org/dc/terms/ subject,omitempty"`
	Rights      []string `xml:"http://purl.org/dc/terms/ rights,omitempty"`

	Summary *textXML `xml:"summary,omitempty"`
	Content *textXML `xml:"content,omitempty"`

	Links []linkXML `xml:"link"`
}

// Navigation renders the root OPDS navigation feed. updated is the persisted
// committed catalog change time for the generation being served.
func Navigation(books []library.Publication, updated time.Time) ([]byte, error) {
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

// Books renders the acquisition feed for all books. updated is the persisted
// committed catalog change time for the generation being served.
func Books(books []library.Publication, updated time.Time) ([]byte, error) {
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
	contributors := make([]authorXML, 0, len(book.Contributors))
	for _, contributor := range book.Contributors {
		contributors = append(contributors, authorXML{Name: contributor})
	}
	entry := entryXML{
		Title:        book.Title,
		ID:           book.ID,
		Updated:      formatTime(entryUpdated(book)),
		Authors:      authors,
		Contributors: contributors,
		Issued:       bibliographicDate(book),
		Languages:    languagesOf(book),
		Publishers:   publishersOf(book),
		Identifiers:  identifiersOf(book),
		Subjects:     append([]string(nil), book.Subjects...),
		Rights:       append([]string(nil), book.Rights...),
		Content:      &textXML{Type: "text", Text: bookDescription(book)},
		Links: []linkXML{{
			Rel:    AcquisitionRelation,
			Href:   downloadHref(book.ID),
			Type:   library.EPUBMediaType,
			Length: book.Size,
		}},
	}
	if book.PublicationDate != nil && book.PublicationDate.HasInstant {
		entry.Published = book.PublicationDate.Instant.UTC().Format(time.RFC3339)
	}
	if strings.TrimSpace(book.Description) != "" {
		entry.Summary = &textXML{Type: "text", Text: book.Description}
	}
	return entry
}

func bibliographicDate(book library.Publication) string {
	if book.PublicationDate == nil {
		return ""
	}
	return book.PublicationDate.Format()
}

func languagesOf(book library.Publication) []string {
	if len(book.Languages) > 0 {
		return append([]string(nil), book.Languages...)
	}
	if book.Language != "" {
		return []string{book.Language}
	}
	return nil
}

func publishersOf(book library.Publication) []string {
	if len(book.Publishers) > 0 {
		return append([]string(nil), book.Publishers...)
	}
	if book.Publisher != "" {
		return []string{book.Publisher}
	}
	return nil
}

func identifiersOf(book library.Publication) []string {
	if len(book.Identifiers) > 0 {
		out := make([]string, 0, len(book.Identifiers))
		for _, identifier := range book.Identifiers {
			if identifier.Value != "" {
				out = append(out, identifier.Value)
			}
		}
		return out
	}
	if book.PrimaryIdentifier != "" {
		return []string{book.PrimaryIdentifier}
	}
	return nil
}

func bookDescription(book library.Publication) string {
	var parts []string
	if book.Stale {
		parts = append(parts, "Temporarily unavailable")
	}
	if len(book.Creators) > 0 {
		parts = append(parts, "by "+strings.Join(book.Creators, ", "))
	} else {
		parts = append(parts, "by unknown author")
	}
	usedPeople := false
	for _, person := range book.People {
		if person.Kind != epub.PersonContributor {
			continue
		}
		usedPeople = true
		parts = append(parts, contributorPhrase(person))
	}
	if !usedPeople && len(book.Contributors) > 0 {
		parts = append(parts, "contributors: "+strings.Join(book.Contributors, ", "))
	}
	for _, membership := range book.Series {
		kind := membership.Type
		if kind == "" {
			kind = "series"
		}
		text := kind + ": " + membership.Name
		if membership.PositionRaw != "" {
			text += " #" + membership.PositionRaw
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "; ")
}

func contributorPhrase(person epub.Person) string {
	switch person.RoleLabel() {
	case "translator":
		return "translated by " + person.Name
	case "editor":
		return "edited by " + person.Name
	case "illustrator":
		return "illustrated by " + person.Name
	case "composer":
		return "composed by " + person.Name
	case "narrator":
		return "narrated by " + person.Name
	case "author of introduction":
		return "introduction by " + person.Name
	case "", "contributor":
		return "with " + person.Name
	default:
		return person.RoleLabel() + " " + person.Name
	}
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

func entryUpdated(book library.Publication) time.Time {
	if !book.Updated.IsZero() {
		return book.Updated
	}
	return book.Modified
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		t = epoch
	}
	return t.UTC().Format(time.RFC3339Nano)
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
