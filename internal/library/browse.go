package library

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/travisennis/colophon/internal/epub"
)

type Shelf string

const (
	Kinds        Shelf = "kinds"
	Genres       Shelf = "genres"
	Forms        Shelf = "forms"
	Lengths      Shelf = "lengths"
	Years        Shelf = "years"
	Books        Shelf = "books"
	Recent       Shelf = "recent"
	Authors      Shelf = "authors"
	Series       Shelf = "series"
	Subjects     Shelf = "subjects"
	Search       Shelf = "search"
	DefaultLimit       = 30
	MaxLimit           = 100
)

var ErrQuery = errors.New("invalid catalog query")

// Query selects one shelf in a committed snapshot. GroupID narrows a
// directory to one acquisition feed. Page numbers start at one.
type Query struct {
	Shelf       Shelf
	GroupID     string
	Text        string
	Sort        string
	Page, Limit int
	Reverse     bool
}

// ClassificationShelves defines the optional navigation shared by both clients.
func ClassificationShelves() []Shelf { return []Shelf{Kinds, Genres, Forms, Lengths, Years} }
func (s Shelf) Classification() bool { return slices.Contains(ClassificationShelves(), s) }
func (s Shelf) Label() string {
	switch s {
	case Shortlist:
		return "Shortlist"
	case Read:
		return "Read"
	case Unread:
		return "Unread"
	case Uncertain:
		return "Uncertain"
	case SetAside:
		return "Set aside"
	case History:
		return "Reading history"
	case Kinds:
		return "Kinds"
	case Genres:
		return "Genres"
	case Forms:
		return "Forms"
	case Lengths:
		return "Length classes"
	case Years:
		return "First publication years"
	}
	return ""
}

func (q Query) Directory() bool {
	return q.GroupID == "" && (q.Shelf == Authors || q.Shelf == Series || q.Shelf == Subjects || q.Shelf.Classification())
}

func (q Query) Validate() error {
	if q.Page < 1 || q.Limit < 1 || q.Limit > MaxLimit {
		return ErrQuery
	}
	switch q.Shelf {
	case Books, Recent, Search, Shortlist, Read, Unread, Uncertain, SetAside, History:
		if q.GroupID != "" {
			return ErrQuery
		}
	case Authors, Subjects, Series, Kinds, Genres, Forms, Lengths, Years:
	default:
		return ErrQuery
	}
	switch q.Sort {
	case "":
	case "title", "recent", "author", "published", "length", "last-read":
		if q.Directory() {
			return ErrQuery
		}
	case "position":
		if q.Shelf != Series || q.Directory() {
			return ErrQuery
		}
	default:
		return ErrQuery
	}
	return nil
}

type Group struct {
	ID, Name string
	Count    int
	sortKey  string
}

type Page struct {
	ReadingShelves []Shelf
	Classified     bool
	Query          Query
	GroupName      string
	Total          int
	Groups         []Group
	Books          []Publication
}

func (p Page) Pages() int {
	if p.Total == 0 {
		return 1
	}
	return 1 + (p.Total-1)/p.Query.Limit
}

func (l *Library) Count() int        { return len(l.books) }
func (l *Library) Generation() int64 { return l.generation }

// GroupID keeps accents so search can fold two names to the same text
// without merging their author pages. Canonically equivalent and
// case-folded names share one ID.
func GroupID(s Shelf, name string) string {
	sum := sha256.Sum256([]byte(string(s) + "\x00" + canonicalName(name)))
	return hex.EncodeToString(sum[:16])
}

func memberships(p *Publication, s Shelf, visit func(string, epub.Series)) {
	if s.Classification() {
		c := p.Classification
		if s == Years {
			if c != nil && c.FirstPublishYear > 0 {
				visit(strconv.Itoa(c.FirstPublishYear), epub.Series{})
			} else if d := p.PublicationDate; d != nil && d.Year > 0 {
				visit(strconv.Itoa(d.Year), epub.Series{})
			}
			return
		}
		if c == nil {
			return
		}
		switch s {
		case Kinds:
			visit(c.Kind, epub.Series{})
		case Forms:
			visit(c.Form, epub.Series{})
		case Lengths:
			visit(c.LengthClass, epub.Series{})
		case Genres:
			for _, genre := range c.Genres {
				visit(genre, epub.Series{})
			}
		}
		return
	}
	switch s {
	case Authors:
		for _, name := range p.Authors() {
			visit(name, epub.Series{})
		}
	case Subjects:
		for _, name := range p.Subjects {
			visit(name, epub.Series{})
		}
	case Series:
		for _, m := range p.ShelfSeries() {
			if m.Type == "" || strings.EqualFold(m.Type, "series") {
				visit(m.Name, m)
			}
		}
	}
}

type matchRow struct {
	index    int
	position epub.Series
	key      string
}

// sortableYear pads and offsets years so partial dates, classification
// years, and UTC-normalized timestamps all compare chronologically.
const sortKeyYearOffset = 10_000

func sortableYear(year int) string {
	return fmt.Sprintf("%05d", year+sortKeyYearOffset)
}

// publicationSortKey returns a chronological key for publication dates and
// classification years, or "" when the publication date is unknown.
func publicationSortKey(pub *Publication) string {
	if c := pub.Classification; c != nil && c.FirstPublishYear > 0 {
		return sortableYear(c.FirstPublishYear)
	}
	d := pub.PublicationDate
	if d == nil {
		return ""
	}
	if d.HasInstant {
		t := d.Instant.UTC()
		return fmt.Sprintf("%s-%02d-%02dT%02d:%02d:%02d.%09dZ",
			sortableYear(t.Year()), int(t.Month()), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond())
	}
	if d.Year <= 0 {
		return ""
	}
	switch d.Precision {
	case epub.DatePrecisionYear:
		return sortableYear(d.Year)
	case epub.DatePrecisionMonth:
		return fmt.Sprintf("%s-%02d", sortableYear(d.Year), d.Month)
	case epub.DatePrecisionDay:
		return fmt.Sprintf("%s-%02d-%02d", sortableYear(d.Year), d.Month, d.Day)
	default:
		return ""
	}
}

// Browse filters and sorts lightweight references. Only the requested page
// is copied out; neither navigation nor search opens source files.
func (l *Library) Browse(q Query) (Page, error) {
	if err := q.Validate(); err != nil {
		return Page{}, err
	}
	if !l.Classified() && (q.Shelf.Classification() || q.Sort == "length") {
		return Page{}, ErrNotFound
	}
	if !l.AllowsReading(q) {
		return Page{}, ErrNotFound
	}
	page := Page{Query: q, Classified: l.Classified(), ReadingShelves: l.ReadingShelves()}
	needle := NormalizeText(q.Text)
	compact := compactIdentifier(needle)
	groups := map[string]int{}
	var rows []matchRow
	groupExists := false
	for i := range l.books {
		pub := &l.books[i].pub
		if q.Shelf.Personal() && !pub.Reading.Has(q.Shelf) {
			continue
		}
		matches := needle == "" || strings.Contains(pub.Search.Text, needle)
		if !matches && compact != "" && compact != needle {
			for _, id := range pub.Search.Identifiers {
				if strings.Contains(id, compact) {
					matches = true
					break
				}
			}
		}
		if !matches && q.GroupID == "" {
			continue
		}
		row := matchRow{index: i}
		member := false
		var seen map[string]bool
		memberships(pub, q.Shelf, func(name string, m epub.Series) {
			name = strings.Join(strings.Fields(name), " ")
			if name == "" {
				return
			}
			id := GroupID(q.Shelf, name)
			if q.GroupID != "" {
				if id != q.GroupID {
					return
				}
				groupExists = true
				if matches && !member {
					if page.GroupName == "" {
						page.GroupName = name
					}
					row.position = m
					member = true
				}
				return
			}
			if seen == nil {
				seen = make(map[string]bool)
			}
			if seen[id] {
				return
			}
			seen[id] = true
			index, ok := groups[id]
			if !ok {
				index = len(page.Groups)
				groups[id] = index
				sortKey := NormalizeText(name)
				if q.Shelf == Years {
					if year, err := strconv.Atoi(name); err == nil && year > 0 {
						sortKey = sortableYear(year)
					}
				}
				page.Groups = append(page.Groups, Group{ID: id, Name: name, sortKey: sortKey})
			}
			page.Groups[index].Count++
		})
		if !q.Directory() && matches && (q.GroupID == "" || member) {
			switch q.Order() {
			case "last-read":
				if pub.Reading.Has(History) {
					row.key = pub.Reading.Dates[0]
				}
			case "author":
				row.key = pub.authorSort()
			case "length":
				if c := pub.Classification; c != nil && c.WordCount > 0 {
					row.key = fmt.Sprintf("%010d", c.WordCount)
				}
			case "published":
				row.key = publicationSortKey(pub)
			}
			rows = append(rows, row)
		}
	}
	if q.GroupID != "" && !groupExists {
		return Page{}, ErrNotFound
	}
	page.Total = len(rows)
	if q.Directory() {
		page.Total = len(page.Groups)
	}
	// Check before multiplying to avoid overflow on very large page numbers.
	if q.Page > page.Pages() {
		return Page{}, ErrQuery
	}
	start := (q.Page - 1) * q.Limit
	end := min(start+q.Limit, page.Total)
	if q.Directory() {
		slices.SortFunc(page.Groups, func(a, b Group) int {
			if c := cmp.Compare(a.sortKey, b.sortKey); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
		if q.Reverse {
			slices.Reverse(page.Groups)
		}
		page.Groups = page.Groups[start:end]
		return page, nil
	}
	// The snapshot already has title and edition ID as stable tie-breakers.
	switch q.Order() {
	case "title":
		if q.Reverse {
			slices.Reverse(rows)
		}
	case "recent":
		slices.SortStableFunc(rows, func(a, b matchRow) int {
			if q.Reverse {
				a, b = b, a
			}
			return l.books[b.index].pub.Added.Compare(l.books[a.index].pub.Added)
		})
	case "position":
		slices.SortStableFunc(rows, func(a, b matchRow) int {
			if q.Reverse && a.position.HasPosition && b.position.HasPosition {
				a, b = b, a
			}
			return epub.CompareSeriesPosition(a.position, b.position)
		})
	case "author", "published", "length", "last-read":
		slices.SortStableFunc(rows, func(a, b matchRow) int {
			if a.key == "" || b.key == "" {
				return cmp.Compare(b.key, a.key)
			}
			if q.Reverse != (q.Order() == "last-read") {
				return cmp.Compare(b.key, a.key)
			}
			return cmp.Compare(a.key, b.key)
		})
	}
	for _, row := range rows[start:end] {
		page.Books = append(page.Books, l.visiblePublication(row.index))
	}
	return page, nil
}

// Order resolves the default ordering of a shelf before reversing it.
func (q Query) Order() string {
	if q.Sort != "" {
		return q.Sort
	}
	if q.Shelf == History {
		return "last-read"
	}
	if q.Shelf == Recent {
		return "recent"
	}
	if q.Shelf == Series && !q.Directory() {
		return "position"
	}
	return "title"
}

// Authors respects explicit roles even when a translator is an OPF creator.
func (p *Publication) Authors() []string {
	if len(p.People) == 0 {
		return p.Creators
	}
	var names []string
	for _, person := range p.People {
		if person.RoleLabel() == "author" {
			names = append(names, person.Name)
		}
	}
	return names
}

// Honor the primary author's declared filing name when present.
func (p *Publication) authorSort() string {
	for _, person := range p.People {
		if person.RoleLabel() == "author" {
			if person.FileAs != "" {
				return NormalizeText(person.FileAs)
			}
			return NormalizeText(person.Name)
		}
	}
	if len(p.People) == 0 && len(p.Creators) > 0 {
		return NormalizeText(p.Creators[0])
	}
	return ""
}

func (l *Library) AllowsReading(q Query) bool {
	return (!q.Shelf.Personal() || slices.Contains(l.readingShelves, q.Shelf)) && (q.Sort != "last-read" || slices.Contains(l.readingShelves, History))
}
