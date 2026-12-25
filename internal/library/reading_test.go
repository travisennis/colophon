package library

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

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
	l.Close()
	plain := open("")
	defer plain.Close()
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
	defer l.Close()
	r := l.List()[0].Reading
	if !l.HasReading() || len(l.ReadingShelves()) != 0 || r == nil || r.Rating != 3 || r.Status != "" || len(r.Dates) > 0 {
		t.Fatal("rating implied a completion or opened a disabled source")
	}
}
