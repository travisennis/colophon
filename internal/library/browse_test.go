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
