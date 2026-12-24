package library

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/travisennis/colophon/internal/epub"
)

type Shelf string

const (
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
}

func (q Query) Directory() bool {
	return q.GroupID == "" && (q.Shelf == Authors || q.Shelf == Series || q.Shelf == Subjects)
}

func (q Query) Validate() error {
	if q.Page < 1 || q.Limit < 1 || q.Limit > MaxLimit {
		return ErrQuery
	}
	switch q.Shelf {
	case Books, Recent, Search:
		if q.GroupID != "" {
			return ErrQuery
		}
	case Authors, Subjects, Series:
	default:
		return ErrQuery
	}
	switch q.Sort {
	case "":
	case "title", "recent":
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
	Query     Query
	GroupName string
	Total     int
	Groups    []Group
	Books     []Publication
}

func (p Page) Pages() int {
	if p.Total == 0 {
		return 1
	}
	return 1 + (p.Total-1)/p.Query.Limit
}

func (l *Library) Count() int        { return len(l.books) }
func (l *Library) Generation() int64 { return l.generation }

// Membership keys retain accents: search can fold two different names to
// the same text without merging their author pages.
func groupID(s Shelf, name string) string {
	sum := sha256.Sum256([]byte(string(s) + "\x00" + strings.ToLower(name)))
	return hex.EncodeToString(sum[:16])
}

func memberships(p *Publication, s Shelf, visit func(string, epub.Series)) {
	switch s {
	case Authors:
		for _, name := range p.Creators {
			visit(name, epub.Series{})
		}
	case Subjects:
		for _, name := range p.Subjects {
			visit(name, epub.Series{})
		}
	case Series:
		for _, m := range p.Series {
			if m.Type == "" || strings.EqualFold(m.Type, "series") {
				visit(m.Name, m)
			}
		}
	}
}

type matchRow struct {
	index    int
	position epub.Series
}

// Browse filters and sorts lightweight references. Only the requested page
// is copied out; neither navigation nor search opens source files.
func (l *Library) Browse(q Query) (Page, error) {
	if err := q.Validate(); err != nil {
		return Page{}, err
	}
	page := Page{Query: q}
	needle := NormalizeText(q.Text)
	compact := compactIdentifier(needle)
	groups := map[string]int{}
	var rows []matchRow
	for i := range l.books {
		pub := &l.books[i].pub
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
			id := groupID(q.Shelf, name)
			if q.GroupID != "" {
				if id == q.GroupID && !member {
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
				page.Groups = append(page.Groups, Group{ID: id, Name: name, sortKey: NormalizeText(name)})
			}
			page.Groups[index].Count++
		})
		if !q.Directory() && matches && (q.GroupID == "" || member) {
			rows = append(rows, row)
		}
	}
	if q.GroupID != "" && page.GroupName == "" {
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
		page.Groups = page.Groups[start:end]
		return page, nil
	}
	// The snapshot already has title and edition ID as stable tie-breakers.
	switch {
	case q.Sort == "recent" || (q.Sort == "" && q.Shelf == Recent):
		slices.SortStableFunc(rows, func(a, b matchRow) int {
			return l.books[b.index].pub.Added.Compare(l.books[a.index].pub.Added)
		})
	case q.Sort == "position" || (q.Sort == "" && q.Shelf == Series):
		slices.SortStableFunc(rows, func(a, b matchRow) int { return epub.CompareSeriesPosition(a.position, b.position) })
	}
	for _, row := range rows[start:end] {
		page.Books = append(page.Books, clonePublication(l.books[row.index].pub))
	}
	return page, nil
}
