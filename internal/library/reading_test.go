package library

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/config"
	"github.com/travisennis/colophon/internal/epub/epubtest"
)

func TestReadingSnapshotIsolation(t *testing.T) {
	dir, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	cfg, log, short := filepath.Join(state, "cfg"), filepath.Join(state, "log"), filepath.Join(state, "short")
	writeInternalBook(t, dir, "edition.epub", epubtest.Book{Title: "North", Creators: []string{"Author"}})
	putFile(t, log, "title,author,publication_year,isbn,date_read\nNorth,Other,,,1/1/2001\nNorth,Author,,,2/1/2002\nNorth,Author,,,2/1/2002\n")
	putFile(t, short, "filename,note\nedition.epub,DO_NOT_CACHE\n")
	putFile(t, cfg, `{"historyCSV":"log","shortlistCSV":"short","exposeReading":"history,shortlist,uncertain"}`)
	open := func(path string) *Library {
		l, err := Open(dir, WithCacheDir(cache), WithConfigFile(path))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	l := open(cfg)
	p := l.List()[0]
	if p.Reading == nil || p.Reading.Status != "" || !p.Reading.Shortlisted || !slices.Equal(p.Reading.Dates, []string{"2002-02-01", "2002-02-01"}) {
		t.Fatal(p.Reading)
	}
	p.Reading.Dates[0] = "corrupt"
	if l.List()[0].Reading.Dates[0] == "corrupt" {
		t.Fatal("mutable snapshot")
	}
	_ = l.Close()
	plain := open("")
	defer func() { _ = plain.Close() }()
	if plain.SourceOpens() != 0 || plain.List()[0].Reading != nil || len(plain.ReadingShelves()) != 0 {
		t.Fatal("reading context persisted")
	}
	var out bytes.Buffer
	s := classifications{configFile: cfg}
	if !s.poll(true, &out) || s.reading.records == nil {
		t.Fatal("initial load")
	}
	putFile(t, cfg, `{"historyCSV":`)
	if !s.poll(false, &out) || s.reading.records != nil {
		t.Fatal("retained data on broken config")
	}
	s = classifications{configFile: cfg}
	putFile(t, cfg, `{"historyCSV":"log","exposeReading":"read"}`)
	s.poll(true, &out)
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	if !s.poll(false, &out) || s.reading.records != nil {
		t.Fatal("retained data on deletion")
	}
}

func TestLastReadSort(t *testing.T) {
	l := Library{readingShelves: []Shelf{History}}
	for _, dates := range [][]string{nil, {""}, {"2000-01-01"}, {"2024-01-01", "2002-01-01"}} {
		l.books = append(l.books, entry{pub: Publication{Reading: &Reading{Dates: dates}}})
	}
	for _, reverse := range []bool{false, true} {
		p, err := l.Browse(Query{Shelf: Books, Sort: "last-read", Reverse: reverse, Page: 1, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		want := "2024-01-01"
		if reverse {
			want = "2000-01-01"
		}
		if p.Books[0].Reading.Dates[0] != want || len(p.Books[2].Reading.Dates) != 0 || p.Books[3].Reading.Dates[0] != "" {
			t.Fatal("incorrect ordering")
		}
	}
}

func TestRatingsWithoutHistory(t *testing.T) {
	dir, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	writeInternalBook(t, dir, "edition.epub", epubtest.Book{Title: "North", Creators: []string{"Author"}})
	cfg := filepath.Join(state, "cfg")
	putFile(t, cfg, `{"ratingsCSV":"stars","historyCSV":"missing","exposeReading":"ratings"}`)
	putFile(t, filepath.Join(state, "stars"), "title,author,rating,rated_on\nNorth,Author,3,2/1/2024\n")
	l, err := Open(dir, WithCacheDir(cache), WithConfigFile(cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	r := l.List()[0].Reading
	if !l.HasReading() || len(l.ReadingShelves()) != 0 || r == nil || r.Rating != 3 || r.Status != "" || len(r.Dates) > 0 {
		t.Fatal("rating implied a completion or opened a disabled source")
	}
}

func TestRatingsOnlyDuplicateSourceRejected(t *testing.T) {
	dir, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	writeInternalBook(t, dir, "dune.epub", epubtest.Book{Title: "Dune", Creators: []string{"Frank Herbert"}})
	writeInternalBook(t, dir, "brian-dune.epub", epubtest.Book{Title: "Dune", Creators: []string{"Brian Herbert"}})
	writeInternalBook(t, dir, "emma.epub", epubtest.Book{Title: "Emma", Creators: []string{"Jane Austen"}})
	ratings := filepath.Join(state, "ratings")
	cfg := filepath.Join(state, "config.json")
	putFile(t, cfg, `{"ratingsCSV":"ratings","exposeReading":"ratings"}`)

	for _, rows := range []string{
		"Dune,Frank Herbert,4,1/1/2020\nDUNE,Frank Herbert,5,1/2/2020\n",
		"Dune,\"Herbert, Frank\",4,1/1/2020\nDune,\"Frank Herbert\",5,1/2/2020\n",
		"\"Dune\",\"Frank Herbert\",4,1/1/2020\n\" Dune \",\" Frank Herbert \",5,1/2/2020\n",
	} {
		putFile(t, ratings, "title,author,rating,rated_on\n"+rows)
		if err := CheckReading(config.Reading{RatingsCSV: ratings, ExposeReading: "ratings"}); err == nil {
			t.Fatalf("CheckReading accepted duplicate ratings: %q", rows)
		}
		l, err := Open(dir, WithCacheDir(cache), WithConfigFile(cfg))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range l.List() {
			if p.Reading != nil {
				_ = l.Close()
				t.Fatalf("invalid ratings produced a reading snapshot for %s: %+v", p.Filename, p.Reading)
			}
		}
		_ = l.Close()
	}

	putFile(t, ratings, "title,author,rating,rated_on\nDune,Frank Herbert,4,1/1/2020\nDune,Brian Herbert,5,1/2/2020\nEmma,Jane Austen,3,1/3/2020\n")
	l, err := Open(dir, WithCacheDir(cache), WithConfigFile(cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	got := map[string]int{}
	for _, p := range l.List() {
		if p.Reading != nil {
			got[p.Filename] = p.Reading.Rating
		}
	}
	if got["dune.epub"] != 4 || got["brian-dune.epub"] != 5 || got["emma.epub"] != 3 || len(got) != 3 {
		t.Fatalf("distinct ratings = %v", got)
	}
}

func TestConfirmedSetAsideTakesPrecedence(t *testing.T) {
	dir, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	writeInternalBook(t, dir, "first.epub", epubtest.Book{Title: "First", Creators: []string{"Author"}})
	writeInternalBook(t, dir, "second.epub", epubtest.Book{Title: "Second", Creators: []string{"Author"}})
	stopped := filepath.Join(state, "stopped")
	putFile(t, stopped, "title,author,isbn,date_stopped,reason\n"+
		"First,Other,,1/1/2020,possible\n"+
		"First,Author,,1/2/2020,confirmed\n"+
		"Second,Author,,1/3/2020,confirmed\n"+
		"Second,Other,,1/4/2020,possible\n")
	cfg := filepath.Join(state, "config.json")
	putFile(t, cfg, `{"setAsideCSV":"stopped","exposeReading":"set-aside,uncertain"}`)

	l, err := Open(dir, WithCacheDir(cache), WithConfigFile(cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	for _, p := range l.List() {
		r := p.Reading
		if r == nil || !r.Stopped || r.PossibleStop || !r.Has(SetAside) || r.Has(Uncertain) {
			t.Fatalf("%s reading = %+v", p.Filename, r)
		}
		if summary := r.Summary(); !strings.Contains(summary, "Set aside") || strings.Contains(summary, "Possible set-aside") {
			t.Fatalf("%s summary = %q", p.Filename, summary)
		}
	}

	both := &Reading{Stopped: true, PossibleStop: true}
	if both.Has(Uncertain) || strings.Contains(both.Summary(), "Possible set-aside") || !strings.Contains(both.Summary(), "Set aside") {
		t.Fatalf("manual precedence summary = %q", both.Summary())
	}
}

func TestOversizedShortlistDefersReadingRefresh(t *testing.T) {
	dir := t.TempDir()
	var shortlist strings.Builder
	shortlist.WriteString("filename,note\n")
	for i := 0; i <= 10_000; i++ {
		fmt.Fprintf(&shortlist, "book%d.epub,note\n", i)
	}
	path := filepath.Join(dir, "shortlist")
	putFile(t, path, shortlist.String())
	cfg := config.Reading{ShortlistCSV: path, ExposeReading: "shortlist"}
	if err := CheckReading(cfg); err == nil || err.Error() != "invalid reading source" {
		t.Fatalf("CheckReading error = %v, want invalid reading source", err)
	}
	var out bytes.Buffer
	source := new(readingSource)
	if source.poll(cfg, true, &out) || source.records != nil {
		t.Fatal("oversized shortlist was accepted")
	}
	if !strings.Contains(out.String(), "reading refresh deferred") {
		t.Fatalf("poll output = %q, want deferred message", out.String())
	}
}

func TestReadingSourcesAcceptUppercaseShortlistExtension(t *testing.T) {
	dir, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	writeInternalBook(t, dir, "north.EPUB", epubtest.Book{Title: "North", Creators: []string{"Author"}})
	writeInternalBook(t, dir, "south.epub", epubtest.Book{Title: "South", Creators: []string{"Author"}})
	putFile(t, filepath.Join(state, "history"), "title,author,publication_year,isbn,date_read\nSeptentrion,Author,,,2/1/2002\n")
	putFile(t, filepath.Join(state, "set-aside"), "title,author,isbn,date_stopped,reason\nSouth,Author,,3/1/2004,private\n")
	putFile(t, filepath.Join(state, "shortlist"), "filename,note\nnorth.EPUB,keep\nsouth.EPUB,must not match\n")
	putFile(t, filepath.Join(state, "ratings"), "title,author,rating,rated_on\nNorth,Author,5,4/1/2005\n")
	putFile(t, filepath.Join(state, "aliases"), `[{"evidence":"Reviewed title","reviewed_on":"2026-12-27","left":{"title":"Septentrion","author":"Author"},"right":{"title":"North","author":"Author"}}]`)
	cfg := filepath.Join(state, "config.json")
	putFile(t, cfg, `{"historyCSV":"history","setAsideCSV":"set-aside","shortlistCSV":"shortlist","ratingsCSV":"ratings","aliasesJSON":"aliases","exposeReading":"shortlist,read,set-aside,history,ratings"}`)

	l, err := Open(dir, WithCacheDir(cache), WithConfigFile(cfg))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if !l.HasReading() || !slices.Equal(l.ReadingShelves(), []Shelf{Shortlist, Read, SetAside, History}) {
		t.Fatalf("reading shelves = %v, hasReading = %v", l.ReadingShelves(), l.HasReading())
	}
	byName := map[string]Publication{}
	for _, p := range l.List() {
		byName[p.Filename] = p
	}
	north, south := byName["north.EPUB"].Reading, byName["south.epub"].Reading
	if north == nil || !north.Shortlisted || north.Status != Read || !slices.Equal(north.Dates, []string{"2002-02-01"}) || north.Rating != 5 || north.Stopped {
		t.Fatalf("north reading = %+v", north)
	}
	if south == nil || south.Shortlisted || south.Status != "" || len(south.Dates) != 0 || south.Rating != 0 || !south.Stopped {
		t.Fatalf("south reading = %+v", south)
	}
}
