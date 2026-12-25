package opds_test

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub"
	"github.com/travisennis/colophon/internal/library"
)

type metadataEntry struct {
	Title        string       `xml:"title"`
	ID           string       `xml:"id"`
	Updated      string       `xml:"updated"`
	Published    string       `xml:"published"`
	Authors      []atomAuthor `xml:"author"`
	Contributors []atomAuthor `xml:"contributor"`

	Issued      string   `xml:"http://purl.org/dc/terms/ issued"`
	Languages   []string `xml:"http://purl.org/dc/terms/ language"`
	Publishers  []string `xml:"http://purl.org/dc/terms/ publisher"`
	Identifiers []string `xml:"http://purl.org/dc/terms/ identifier"`
	Subjects    []struct {
		Term string `xml:"term,attr"`
	} `xml:"http://www.w3.org/2005/Atom category"`
	Rights []string `xml:"http://www.w3.org/2005/Atom rights"`

	Summary string     `xml:"summary"`
	Content string     `xml:"content"`
	Links   []atomLink `xml:"link"`
}

type metadataFeed struct {
	XMLName xml.Name        `xml:"http://www.w3.org/2005/Atom feed"`
	Entries []metadataEntry `xml:"entry"`
}

func TestBooksFeedEmitsBibliographicMetadata(t *testing.T) {
	issued := epub.Date{
		Original:  "1895",
		Year:      1895,
		Precision: epub.DatePrecisionYear,
	}
	publication := library.Publication{
		ID:           "urn:colophon:edition:abc",
		Title:        "Pride & Prejudice",
		Creators:     []string{"Ada & Bob"},
		Modified:     time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC),
		Size:         1234,
		Contributors: []string{"Mira T."},
		People: []epub.Person{
			{Kind: epub.PersonCreator, Name: "Ada & Bob", Role: "aut"},
			{Kind: epub.PersonContributor, Name: "Mira T.", Role: "trl"},
		},
		PublicationDate: &issued,
		Languages:       []string{"en", "fr"},
		Publishers:      []string{"Acme Press"},
		Identifiers: []epub.Identifier{
			{Value: "urn:uuid:1", Primary: true},
			{Value: "978-0-14-143951-8", Scheme: "ISBN"},
		},
		Subjects: []string{"Classics", "Romance"},
		Rights:   []string{"CC BY", "Second notice"},
		Series: []epub.Series{
			{Name: "Saga", Type: "series", PositionRaw: "2.5", Position: 2.5, HasPosition: true},
			{Name: "Complete Works", Type: "set"},
		},
		Description: "Tom & friends",
	}
	data, err := renderBooks([]library.Publication{publication}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("http://purl.org/dc/terms/")) {
		t.Fatalf("missing Dublin Core terms namespace:\n%s", data)
	}
	var feed metadataFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		t.Fatalf("parse feed: %v\n%s", err, data)
	}
	if len(feed.Entries) != 1 {
		t.Fatalf("entries = %d", len(feed.Entries))
	}
	entry := feed.Entries[0]
	if entry.Title != "Pride & Prejudice" || entry.ID != publication.ID {
		t.Fatalf("entry = %+v", entry)
	}
	if entry.Updated != "2024-05-06T07:08:09Z" {
		t.Fatalf("updated = %q", entry.Updated)
	}
	if entry.Issued != "1895" {
		t.Fatalf("issued = %q, want precision-preserving 1895", entry.Issued)
	}
	if entry.Published != "" || bytes.Contains(data, []byte("published")) {
		t.Fatalf("date-only work emitted published:\n%s", data)
	}
	if len(entry.Languages) != 2 || entry.Languages[0] != "en" || entry.Languages[1] != "fr" {
		t.Fatalf("languages = %v", entry.Languages)
	}
	if len(entry.Publishers) != 1 || entry.Publishers[0] != "Acme Press" {
		t.Fatalf("publishers = %v", entry.Publishers)
	}
	if len(entry.Identifiers) != 2 || entry.Identifiers[0] != "urn:uuid:1" || entry.Identifiers[1] != "978-0-14-143951-8" {
		t.Fatalf("identifiers = %v", entry.Identifiers)
	}
	if len(entry.Subjects) != 2 || entry.Subjects[0].Term != "Classics" || len(entry.Rights) != 1 || entry.Rights[0] != "CC BY\nSecond notice" {
		t.Fatalf("subjects/rights = %v / %v", entry.Subjects, entry.Rights)
	}
	if len(entry.Authors) != 1 || entry.Authors[0].Name != "Ada & Bob" {
		t.Fatalf("authors = %+v", entry.Authors)
	}
	if len(entry.Contributors) != 1 || entry.Contributors[0].Name != "Mira T." {
		t.Fatalf("contributors = %+v", entry.Contributors)
	}
	if entry.Summary != "Tom & friends" {
		t.Fatalf("summary = %q", entry.Summary)
	}
	for _, want := range []string{"by Ada & Bob", "translated by Mira T.", "series: Saga #2.5", "set: Complete Works"} {
		if !strings.Contains(entry.Content, want) {
			t.Errorf("content %q missing %q", entry.Content, want)
		}
	}
	if strings.Contains(entry.Content, "Complete Works #") {
		t.Fatalf("unnumbered set received a position: %q", entry.Content)
	}
}

func TestBooksFeedPublishedOnlyForReliableTimestamp(t *testing.T) {
	offset := time.FixedZone("UTC+2", 2*60*60)
	tests := []struct {
		name      string
		date      *epub.Date
		issued    string
		published string
	}{
		{
			name: "full timestamp",
			date: &epub.Date{
				Original:   "2020-05-06T07:08:09+02:00",
				Year:       2020,
				Month:      5,
				Day:        6,
				Precision:  epub.DatePrecisionTimestamp,
				Instant:    time.Date(2020, 5, 6, 7, 8, 9, 0, offset),
				HasInstant: true,
			},
			issued:    "2020-05-06T07:08:09+02:00",
			published: "2020-05-06T05:08:09Z",
		},
		{
			name: "day precision",
			date: &epub.Date{
				Original:  "2020-05-06",
				Year:      2020,
				Month:     5,
				Day:       6,
				Precision: epub.DatePrecisionDay,
			},
			issued: "2020-05-06",
		},
		{
			name: "month precision",
			date: &epub.Date{
				Original:  "2020-05",
				Year:      2020,
				Month:     5,
				Precision: epub.DatePrecisionMonth,
			},
			issued: "2020-05",
		},
		{
			name: "year precision",
			date: &epub.Date{
				Original:  "1895",
				Year:      1895,
				Precision: epub.DatePrecisionYear,
			},
			issued: "1895",
		},
		{name: "no date"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := renderBooks([]library.Publication{{
				ID:              "urn:colophon:edition:date",
				Title:           "Dated",
				PublicationDate: tc.date,
			}}, time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			var feed metadataFeed
			if err := xml.Unmarshal(data, &feed); err != nil {
				t.Fatalf("parse feed: %v\n%s", err, data)
			}
			if len(feed.Entries) != 1 {
				t.Fatalf("entries = %d", len(feed.Entries))
			}
			entry := feed.Entries[0]
			if entry.Issued != tc.issued {
				t.Fatalf("issued = %q, want %q", entry.Issued, tc.issued)
			}
			if entry.Published != tc.published {
				t.Fatalf("published = %q, want %q", entry.Published, tc.published)
			}
			if tc.published == "" && bytes.Contains(data, []byte("published")) {
				t.Fatalf("unexpected published element:\n%s", data)
			}
		})
	}
}

func TestBooksFeedUnknownAuthorFallbackWithContributors(t *testing.T) {
	data, err := renderBooks([]library.Publication{{
		ID:           "urn:colophon:edition:anon",
		Title:        "Anonymous",
		Contributors: []string{"Mira T."},
		People: []epub.Person{{
			Kind: epub.PersonContributor,
			Name: "Mira T.",
			Role: "trl",
		}},
	}}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var feed metadataFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		t.Fatal(err)
	}
	if len(feed.Entries) != 1 {
		t.Fatalf("entries = %d", len(feed.Entries))
	}
	content := feed.Entries[0].Content
	if !strings.HasPrefix(content, "by unknown author") {
		t.Fatalf("content = %q", content)
	}
	if !strings.Contains(content, "translated by Mira T.") {
		t.Fatalf("content = %q", content)
	}
}
