package library

import (
	"errors"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/bookagent"
	"github.com/travisennis/colophon/internal/epub"
)

func validationLibrary() *Library {
	added := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	books := []entry{
		{pub: Publication{
			ID:             "alpha",
			Title:          "Alpha",
			Added:          added,
			Creators:       []string{"Alice"},
			Subjects:       []string{"Café"},
			Series:         []epub.Series{{Name: "Orbit", Type: "series", Position: 1, HasPosition: true}},
			Classification: &bookagent.Classification{Kind: "novel", Genres: []string{"fantasy"}, Form: "prose", WordCount: 1000, LengthClass: "short", FirstPublishYear: 1990},
			Search:         SearchInputs{Text: "alpha alice orbit cafe fantasy prose short 1990", Identifiers: []string{"9780000000123"}},
			Reading:        &Reading{Shortlisted: true, Status: Read, Dates: []string{"2025-01-02"}},
		}},
		{pub: Publication{
			ID:             "beta",
			Title:          "Beta",
			Added:          added.Add(time.Hour),
			Creators:       []string{"Bob"},
			Subjects:       []string{"Cafe"},
			Series:         []epub.Series{{Name: "Orbit", Type: "series", Position: 2, HasPosition: true}},
			Classification: &bookagent.Classification{Kind: "novel", Genres: []string{"scifi"}, Form: "prose", WordCount: 20000, LengthClass: "medium", FirstPublishYear: 2000},
			Search:         SearchInputs{Text: "beta bob orbit cafe scifi prose medium 2000"},
			Reading:        &Reading{Status: Unread},
		}},
		{pub: Publication{
			ID:             "gamma",
			Title:          "Gamma",
			Added:          added.Add(2 * time.Hour),
			Creators:       []string{"Alice"},
			Subjects:       []string{"Café"},
			Series:         []epub.Series{{Name: "Chronicles", Type: "series"}},
			Classification: &bookagent.Classification{Kind: "book", Genres: []string{"fantasy"}, Form: "comic", WordCount: 5000, LengthClass: "short", FirstPublishYear: 2010},
			Search:         SearchInputs{Text: "gamma alice chronicles cafe fantasy comic short 2010"},
		}},
	}
	return &Library{books: books, classified: true, readingShelves: []Shelf{Shortlist, Read, History}}
}

func sameBrowseResult(got, want error) bool {
	if want == nil {
		return got == nil
	}
	return errors.Is(got, want)
}

func TestValidateBrowseMatchesBrowseOutcome(t *testing.T) {
	lib := validationLibrary()
	authorGroup := GroupID(Authors, "Alice")
	subjectGroup := GroupID(Subjects, "Café")
	seriesGroup := GroupID(Series, "Orbit")
	genreGroup := GroupID(Genres, "fantasy")
	yearGroup := GroupID(Years, "2000")

	queries := []struct {
		name string
		q    Query
		want error
	}{
		{"valid first page", Query{Shelf: Books, Page: 1, Limit: 2}, nil},
		{"valid first page with sort", Query{Shelf: Books, Sort: "author", Page: 1, Limit: 2}, nil},
		{"valid paged search", Query{Shelf: Search, Text: "alpha", Page: 1, Limit: 2}, nil},
		{"valid compact identifier search", Query{Shelf: Books, Text: "978-0-000-00012-3", Page: 1, Limit: 2}, nil},
		{"valid page two", Query{Shelf: Books, Page: 2, Limit: 2}, nil},
		{"invalid page three", Query{Shelf: Books, Page: 3, Limit: 2}, ErrQuery},
		{"invalid page zero", Query{Shelf: Books, Page: 0, Limit: 2}, ErrQuery},
		{"invalid limit", Query{Shelf: Books, Page: 1, Limit: MaxLimit + 1}, ErrQuery},
		{"invalid group on book shelf", Query{Shelf: Books, GroupID: "x", Page: 1, Limit: 2}, ErrQuery},
		{"valid empty search page one", Query{Shelf: Search, Text: "missing", Page: 1, Limit: 2}, nil},
		{"invalid empty search page two", Query{Shelf: Search, Text: "missing", Page: 2, Limit: 2}, ErrQuery},
		{"valid directory first page", Query{Shelf: Authors, Page: 1, Limit: 1}, nil},
		{"valid directory later page", Query{Shelf: Authors, Page: 2, Limit: 1}, nil},
		{"invalid directory past last page", Query{Shelf: Authors, Page: 3, Limit: 1}, ErrQuery},
		{"valid filtered directory first page", Query{Shelf: Authors, Text: "alpha", Page: 1, Limit: 1}, nil},
		{"invalid filtered directory later page", Query{Shelf: Authors, Text: "alpha", Page: 2, Limit: 1}, ErrQuery},
		{"invalid sort on directory listing", Query{Shelf: Authors, Sort: "title", Page: 1, Limit: 1}, ErrQuery},
		{"valid existing group first page", Query{Shelf: Authors, GroupID: authorGroup, Page: 1, Limit: 1}, nil},
		{"valid existing group page two", Query{Shelf: Authors, GroupID: authorGroup, Page: 2, Limit: 1}, nil},
		{"invalid existing group past last page", Query{Shelf: Authors, GroupID: authorGroup, Page: 3, Limit: 1}, ErrQuery},
		{"invalid missing group first page", Query{Shelf: Authors, GroupID: "missing", Page: 1, Limit: 1}, ErrNotFound},
		{"invalid missing group later page", Query{Shelf: Authors, GroupID: "missing", Page: 2, Limit: 1}, ErrNotFound},
		{"valid group with no matching text", Query{Shelf: Authors, GroupID: authorGroup, Text: "missing", Page: 1, Limit: 1}, nil},
		{"invalid group with no matching text page two", Query{Shelf: Authors, GroupID: authorGroup, Text: "missing", Page: 2, Limit: 1}, ErrQuery},
		{"valid group matching subset page one", Query{Shelf: Authors, GroupID: authorGroup, Text: "gamma", Page: 1, Limit: 1}, nil},
		{"invalid group matching subset page two", Query{Shelf: Authors, GroupID: authorGroup, Text: "gamma", Page: 2, Limit: 1}, ErrQuery},
		{"valid series group position sort", Query{Shelf: Series, GroupID: seriesGroup, Sort: "position", Page: 1, Limit: 1}, nil},
		{"valid series group page two", Query{Shelf: Series, GroupID: seriesGroup, Sort: "position", Page: 2, Limit: 1}, nil},
		{"invalid series directory position sort", Query{Shelf: Series, Sort: "position", Page: 1, Limit: 1}, ErrQuery},
		{"valid canonical subject group page two", Query{Shelf: Subjects, GroupID: subjectGroup, Page: 2, Limit: 1}, nil},
		{"valid classification group page two", Query{Shelf: Genres, GroupID: genreGroup, Page: 2, Limit: 1}, nil},
		{"valid classification directory page two", Query{Shelf: Genres, Page: 2, Limit: 1}, nil},
		{"valid year group", Query{Shelf: Years, GroupID: yearGroup, Page: 1, Limit: 1}, nil},
		{"invalid single-book year group page two", Query{Shelf: Years, GroupID: yearGroup, Page: 2, Limit: 1}, ErrQuery},
		{"valid shortlist first page", Query{Shelf: Shortlist, Page: 1, Limit: 1}, nil},
		{"invalid shortlist past last page", Query{Shelf: Shortlist, Page: 2, Limit: 1}, ErrQuery},
		{"invalid disabled personal shelf", Query{Shelf: Unread, Page: 1, Limit: 1}, ErrNotFound},
		{"valid last-read sort", Query{Shelf: Books, Sort: "last-read", Page: 1, Limit: 2}, nil},
	}
	for _, tc := range queries {
		t.Run(tc.name, func(t *testing.T) {
			_, browseErr := lib.Browse(tc.q)
			validateErr := lib.ValidateBrowse(tc.q)
			if !sameBrowseResult(browseErr, tc.want) {
				t.Fatalf("Browse error = %v, want %v", browseErr, tc.want)
			}
			if !sameBrowseResult(validateErr, tc.want) {
				t.Fatalf("ValidateBrowse error = %v, want %v", validateErr, tc.want)
			}
			if (browseErr == nil) != (validateErr == nil) {
				t.Fatalf("Browse error = %v, ValidateBrowse error = %v", browseErr, validateErr)
			}
		})
	}

	unclassified := *lib
	unclassified.classified = false
	for _, tc := range []struct {
		name string
		q    Query
		want error
	}{
		{"unclassified shelf unavailable", Query{Shelf: Genres, Page: 1, Limit: 1}, ErrNotFound},
		{"unclassified length sort unavailable", Query{Shelf: Books, Sort: "length", Page: 1, Limit: 1}, ErrNotFound},
		{"unclassified title sort still valid", Query{Shelf: Books, Sort: "title", Page: 1, Limit: 1}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, browseErr := unclassified.Browse(tc.q)
			validateErr := unclassified.ValidateBrowse(tc.q)
			if !sameBrowseResult(browseErr, tc.want) || !sameBrowseResult(validateErr, tc.want) {
				t.Fatalf("Browse error = %v, ValidateBrowse error = %v, want %v", browseErr, validateErr, tc.want)
			}
		})
	}

	noReading := *lib
	noReading.readingShelves = nil
	for _, tc := range []struct {
		name string
		q    Query
		want error
	}{
		{"disabled shortlist unavailable", Query{Shelf: Shortlist, Page: 1, Limit: 1}, ErrNotFound},
		{"disabled last-read sort unavailable", Query{Shelf: Books, Sort: "last-read", Page: 1, Limit: 1}, ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, browseErr := noReading.Browse(tc.q)
			validateErr := noReading.ValidateBrowse(tc.q)
			if !sameBrowseResult(browseErr, tc.want) || !sameBrowseResult(validateErr, tc.want) {
				t.Fatalf("Browse error = %v, ValidateBrowse error = %v, want %v", browseErr, validateErr, tc.want)
			}
		})
	}
}

func TestValidateBrowseMatchesBrowseAcrossContexts(t *testing.T) {
	lib := validationLibrary()
	shelves := []Shelf{
		Books, Recent, Search, Shortlist, Read, Unread, Uncertain, SetAside, History,
		Authors, Subjects, Series, Kinds, Genres, Forms, Lengths, Years,
	}
	groups := make(map[Shelf][]string, len(shelves))
	for _, shelf := range shelves {
		groups[shelf] = []string{""}
	}
	groups[Authors] = []string{"", GroupID(Authors, "Alice"), GroupID(Authors, "Bob"), "missing"}
	groups[Subjects] = []string{"", GroupID(Subjects, "Café"), GroupID(Subjects, "Cafe"), "missing"}
	groups[Series] = []string{"", GroupID(Series, "Orbit"), "missing"}
	groups[Kinds] = []string{"", GroupID(Kinds, "novel"), "missing"}
	groups[Genres] = []string{"", GroupID(Genres, "fantasy"), "missing"}
	groups[Forms] = []string{"", GroupID(Forms, "prose"), "missing"}
	groups[Lengths] = []string{"", GroupID(Lengths, "short"), "missing"}
	groups[Years] = []string{"", GroupID(Years, "2000"), "missing"}
	sorts := []string{"", "title", "recent", "author", "published", "length", "last-read", "position"}
	pages := []int{1, 2, 3}
	limits := []int{1, 2}
	texts := []string{"", "alpha", "missing", "978-0-000-00012-3"}

	check := func(name string, l *Library) {
		t.Helper()
		for _, shelf := range shelves {
			for _, group := range groups[shelf] {
				for _, sort := range sorts {
					for _, page := range pages {
						for _, limit := range limits {
							for _, text := range texts {
								q := Query{Shelf: shelf, GroupID: group, Text: text, Sort: sort, Page: page, Limit: limit}
								_, browseErr := l.Browse(q)
								validateErr := l.ValidateBrowse(q)
								if (browseErr == nil) != (validateErr == nil) || (browseErr != nil && browseErr != validateErr) {
									t.Fatalf("%s: Browse(%+v) error = %v, ValidateBrowse error = %v", name, q, browseErr, validateErr)
								}
							}
						}
					}
				}
			}
		}
	}

	check("classified with reading", lib)
	unclassified := *lib
	unclassified.classified = false
	check("unclassified", &unclassified)
	noReading := *lib
	noReading.readingShelves = nil
	check("without reading", &noReading)
}

func TestValidateBrowseDoesNotBuildPage(t *testing.T) {
	lib := validationLibrary()
	builds := 0
	lib.browsePageBuildHook = func() { builds++ }

	for _, q := range []Query{
		{Shelf: Books, Page: 2, Limit: 2},
		{Shelf: Authors, Page: 2, Limit: 1},
		{Shelf: Genres, Page: 1, Limit: 1},
		{Shelf: Authors, GroupID: GroupID(Authors, "Alice"), Page: 2, Limit: 1},
		{Shelf: Authors, GroupID: "missing", Page: 1, Limit: 1},
		{Shelf: Unread, Page: 1, Limit: 1},
	} {
		_ = lib.ValidateBrowse(q)
	}
	if builds != 0 {
		t.Fatalf("ValidateBrowse built %d pages, want 0", builds)
	}

	if _, err := lib.Browse(Query{Shelf: Books, Page: 1, Limit: 1}); err != nil {
		t.Fatal(err)
	}
	if builds != 1 {
		t.Fatalf("Browse build hook calls = %d, want 1", builds)
	}
}
