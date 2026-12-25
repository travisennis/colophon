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

type categoryXML struct {
	Term string `xml:"term,attr"`
}

type entryXML struct {
	Title        string      `xml:"title"`
	ID           string      `xml:"id"`
	Updated      string      `xml:"updated"`
	Published    string      `xml:"published,omitempty"`
	Authors      []authorXML `xml:"author,omitempty"`
	Contributors []authorXML `xml:"contributor,omitempty"`

	Issued      string        `xml:"http://purl.org/dc/terms/ issued,omitempty"`
	Languages   []string      `xml:"http://purl.org/dc/terms/ language,omitempty"`
	Publishers  []string      `xml:"http://purl.org/dc/terms/ publisher,omitempty"`
	Identifiers []string      `xml:"http://purl.org/dc/terms/ identifier,omitempty"`
	Categories  []categoryXML `xml:"category,omitempty"`
	Rights      string        `xml:"rights,omitempty"`

	Summary *textXML `xml:"summary,omitempty"`
	Content *textXML `xml:"content,omitempty"`

	Links []linkXML `xml:"link"`
}

func bookEntry(book library.Publication) entryXML {
	authors := make([]authorXML, 0, len(book.Creators))
	for _, creator := range book.Authors() {
		authors = append(authors, authorXML{Name: creator})
	}
	contributors := make([]authorXML, 0, len(book.Contributors))
	if len(book.People) == 0 {
		for _, contributor := range book.Contributors {
			contributors = append(contributors, authorXML{Name: contributor})
		}
	} else {
		for _, person := range book.People {
			if person.RoleLabel() != "author" {
				contributors = append(contributors, authorXML{Name: person.Name})
			}
		}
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
		Rights:       strings.Join(book.Rights, "\n"),
		Content:      &textXML{Type: "text", Text: bookDescription(book)},
		Links: []linkXML{{
			Rel:    AcquisitionRelation,
			Href:   downloadHref(book.ID),
			Type:   library.EPUBMediaType,
			Length: book.Size,
		}},
	}
	// OPDS 1.2 §5.1 prefers Atom categories and a single Atom rights statement.
	for _, subject := range book.Subjects {
		entry.Categories = append(entry.Categories, categoryXML{Term: subject})
	}
	if c := book.Classification; c != nil {
		for _, g := range c.Genres {
			entry.Categories = append(entry.Categories, categoryXML{Term: g})
		}
	}
	if book.Cover != nil && !book.Stale {
		base := "/books/" + url.PathEscape(book.ID)
		entry.Links = append(entry.Links,
			linkXML{Rel: "http://opds-spec.org/image", Href: base + "/cover", Type: "image/jpeg"},
			linkXML{Rel: "http://opds-spec.org/image/thumbnail", Href: base + "/thumbnail", Type: "image/jpeg"})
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
	if authors := book.Authors(); len(authors) > 0 {
		parts = append(parts, "by "+strings.Join(authors, ", "))
	} else {
		parts = append(parts, "by unknown author")
	}
	for _, person := range book.People {
		if person.RoleLabel() == "author" {
			continue
		}
		parts = append(parts, contributorPhrase(person))
	}
	if len(book.People) == 0 && len(book.Contributors) > 0 {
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
	if c := book.Classification; c != nil {
		var labels []string
		for _, v := range []string{c.Kind, strings.Join(c.Genres, ", "), c.Form} {
			if v != "" {
				labels = append(labels, v)
			}
		}
		if c.LengthClass != "" {
			labels = append(labels, "length: "+c.LengthClass)
		}
		if c.WordCount > 0 {
			labels = append(labels, fmt.Sprintf("%d words", c.WordCount))
		}
		if c.PagesPrint > 0 {
			labels = append(labels, fmt.Sprintf("%d print pages", c.PagesPrint))
		}
		if c.PagesEst > 0 {
			labels = append(labels, fmt.Sprintf("%d estimated pages", c.PagesEst))
		}
		if c.FirstPublishYear > 0 {
			labels = append(labels, fmt.Sprintf("first published %d", c.FirstPublishYear))
		}
		if c.Series != "" || c.SeriesIndex != "" {
			if series := book.ShelfSeries(); len(series) > 0 {
				name := series[0].Name
				if series[0].PositionRaw != "" {
					name += " #" + series[0].PositionRaw
				}
				labels = append(labels, name)
			}
		}
		if len(labels) > 0 {
			parts = append(parts, "book-agent: "+strings.Join(labels, ", "))
		}
		parts = append(parts, book.Conflicts()...)
	}
	if summary := book.Reading.Summary(); summary != "" {
		parts = append(parts, summary)
	}
	if book.Reading != nil {
		parts = append(parts, book.Reading.Series...)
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
