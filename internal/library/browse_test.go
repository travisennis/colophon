package library_test

import (
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/library"
)

func TestBrowseRecentAndFilteredGroups(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	clock := &testClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	writeBook(t, dir, "a.epub", epubtest.Book{Title: "Alpha", Subjects: []string{"Café", "CAFÉ", "Cafe"}})
	first := openCached(t, dir, cache, clock)
	generation := first.Generation()
	closeLib(t, first)
	clock.set(clock.now().Add(time.Hour))
	writeBook(t, dir, "z.epub", epubtest.Book{Title: "Zulu", Subjects: []string{"Café"}})
	lib := openCached(t, dir, cache, clock)
	if lib.Generation() <= generation {
		t.Fatal("unchanged generation after addition")
	}
	q := library.Query{Shelf: library.Recent, Page: 1, Limit: 1}
	page, err := lib.Browse(q)
	if err != nil || len(page.Books) != 1 || page.Books[0].Title != "Zulu" {
		t.Fatalf("recent %+v %v", page, err)
	}
	q.Sort = "title"
	page, err = lib.Browse(q)
	if err != nil || len(page.Books) != 1 || page.Books[0].Title != "Alpha" {
		t.Fatalf("title sort %+v %v", page, err)
	}
	q = library.Query{Shelf: library.Subjects, Page: 1, Limit: 10, Text: "cafe"}
	page, err = lib.Browse(q)
	if err != nil || len(page.Groups) != 2 {
		t.Fatalf("groups %+v %v", page, err)
	}
	for _, g := range page.Groups {
		want := 1
		if g.Name == "Café" {
			want = 2
		}
		if g.Count != want {
			t.Errorf("group %+v want %d", g, want)
		}
		q.GroupID = g.ID
		q.Text = "Zulu"
		filtered, err := lib.Browse(q)
		if err != nil || filtered.Total != want-1 {
			t.Fatalf("filtered %+v %v", filtered, err)
		}
	}
}

func TestReversibleBookOrders(t *testing.T) {
	dir := t.TempDir()
	for _, spec := range []struct{ title, name, fileAs, date, position string }{
		{"One", "Zed Green", "Green, Zed", "2015", "2.5"},
		{"Two", "Amy Smith", "Smith, Amy", "1980", "10"},
		{"Three", "", "", "", ""},
	} {
		b := epubtest.Book{Title: spec.title, Series: []epubtest.SeriesSpec{{Type: "series", Name: "Orbit", Position: spec.position}}}
		if spec.name != "" {
			b.CreatorSpecs = []epubtest.PersonSpec{{Name: spec.name, Role: "aut", FileAs: spec.fileAs}}
			b.Dates = []epubtest.DateSpec{{Text: spec.date}}
		}
		writeBook(t, dir, spec.title+".epub", b)
	}
	l := openLibrary(t, dir)
	for _, order := range []string{"author", "published", "position"} {
		for _, reverse := range []bool{false, true} {
			q := library.Query{Shelf: library.Series, GroupID: library.GroupID(library.Series, "Orbit"), Sort: order, Page: 1, Limit: 3, Reverse: reverse}
			p, err := l.Browse(q)
			if err != nil || len(p.Books) != 3 {
				t.Fatalf("%s books %d, err %v", order, len(p.Books), err)
			}
			want := "One"
			if (order == "published") != reverse {
				want = "Two"
			}
			if p.Books[0].Title != want || p.Books[2].Title != "Three" {
				t.Errorf("%s reversed=%v got %s ... %s", order, reverse, p.Books[0].Title, p.Books[2].Title)
			}
		}
	}
}
