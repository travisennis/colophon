package library

import (
	"context"
	"io"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
)

type overlayFastFixture struct {
	s       *classifications
	base    *Library
	cfg     string
	csv     string
	history string
	scan    time.Time
	now     time.Time
}

func newOverlayFastFixture(t *testing.T) *overlayFastFixture {
	t.Helper()
	state := t.TempDir()
	f := &overlayFastFixture{
		cfg:     filepath.Join(state, "config.json"),
		csv:     filepath.Join(state, "table.csv"),
		history: filepath.Join(state, "history.csv"),
		scan:    time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC),
	}
	f.now = f.scan
	putFile(t, f.cfg, `{"libraryCSV":"table.csv","historyCSV":"history.csv","exposeReading":"read,history"}`)
	putFile(t, f.csv, csvHeader+classificationRow("book.epub", "fiction", "fantasy"))
	putFile(t, f.history, "title,author,publication_year,isbn,date_read\nBook,Author,,,1/2/2020\n")
	f.base = &Library{
		books: []entry{
			{pub: Publication{ID: "book", Filename: "book.epub", Title: "Book", Creators: []string{"Author"}}},
			{pub: Publication{ID: "other", Filename: "other.epub", Title: "Other", Creators: []string{"Author"}}},
		},
		byID:           map[string]int{"book": 0, "other": 1},
		generation:     7,
		catalogUpdated: f.scan,
		config:         openConfig{now: func() time.Time { return f.now }},
	}
	s := newClassifications(f.cfg, nil)
	f.s = &s
	if !f.s.poll(true, io.Discard) {
		t.Fatal("initial overlay poll failed")
	}
	return f
}

func (f *overlayFastFixture) apply(previous *Library) *Library {
	next := *f.base
	next.books = slices.Clone(f.base.books)
	return f.s.apply(&next, previous, io.Discard)
}

func TestUnchangedOverlayApplyReusesPreviousProjection(t *testing.T) {
	f := newOverlayFastFixture(t)
	first := f.apply(nil)
	if !first.classified || !first.hasReading || len(first.readingShelves) == 0 {
		t.Fatalf("initial overlay state = classified %v, reading %v, shelves %v", first.classified, first.hasReading, first.readingShelves)
	}
	if first.books[0].pub.Classification == nil || first.books[0].pub.Reading == nil {
		t.Fatalf("initial book overlay = %+v", first.books[0].pub)
	}
	if f.base.books[0].pub.Classification != nil || f.base.books[0].pub.Reading != nil {
		t.Fatal("apply mutated the base snapshot")
	}
	projection := f.s.reading.projected
	if projection == nil {
		t.Fatal("missing initial reading projection")
	}

	// Simulate the fresh snapshot wrapper built by an unchanged periodic scan.
	next := *f.base
	next.books = slices.Clone(f.base.books)
	next.warnings = []Warning{{Name: "broken.epub", Message: "broken sibling"}}
	next.incomplete = true
	next.sourceOpens = new(atomic.Int64)
	next.sourceOpens.Store(4)

	second := f.s.apply(&next, first, io.Discard)
	if second == first {
		t.Fatal("unchanged rescan did not publish a new snapshot wrapper")
	}
	if len(second.books) == 0 || &second.books[0] != &first.books[0] {
		t.Fatal("unchanged rescan cloned the book slice")
	}
	if next.books[0].pub.Classification != nil || next.books[0].pub.Reading != nil {
		t.Fatal("fast path mutated the new base snapshot")
	}
	if second.overlayDigest != first.overlayDigest ||
		second.hasReading != first.hasReading ||
		second.classified != first.classified ||
		!slices.Equal(second.readingShelves, first.readingShelves) ||
		!second.catalogUpdated.Equal(first.catalogUpdated) {
		t.Fatalf("fast path changed visible overlay state: %+v vs %+v", second, first)
	}
	for i := range first.books {
		if !second.books[i].pub.Updated.Equal(first.books[i].pub.Updated) {
			t.Fatalf("book %d timestamp changed: %v -> %v", i, first.books[i].pub.Updated, second.books[i].pub.Updated)
		}
	}
	if f.s.reading.projected != projection {
		t.Fatal("unchanged rescan rebuilt the reading projection")
	}
	if got := second.Warnings(); len(got) != 1 || got[0].Name != "broken.epub" || !second.incomplete || second.SourceOpens() != 4 {
		t.Fatalf("fast path lost scan state: warnings %+v, incomplete %v, opens %d", got, second.incomplete, second.SourceOpens())
	}
}

func TestOverlayFastPathChecksVisibleState(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Library)
	}{
		{name: "generation", mutate: func(l *Library) { l.generation++ }},
		{name: "overlay digest", mutate: func(l *Library) { l.overlayDigest[0] ^= 0xff }},
		{name: "reading shelves", mutate: func(l *Library) {
			l.readingShelves = append(slices.Clone(l.readingShelves), Shelf("shortlist"))
		}},
		{name: "has reading", mutate: func(l *Library) { l.hasReading = !l.hasReading }},
		{name: "classified", mutate: func(l *Library) { l.classified = !l.classified }},
		{name: "catalog timestamp", mutate: func(l *Library) { l.catalogUpdated = l.catalogUpdated.Add(time.Hour) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOverlayFastFixture(t)
			first := f.apply(nil)
			previous := *first
			tc.mutate(&previous)

			next := *f.base
			next.books = slices.Clone(f.base.books)
			got := f.s.apply(&next, &previous, io.Discard)
			if len(got.books) == 0 || &got.books[0] == &first.books[0] {
				t.Fatal("mutated previous view took the fast path")
			}
			if got.generation != f.base.generation ||
				got.overlayDigest != first.overlayDigest ||
				got.hasReading != first.hasReading ||
				got.classified != first.classified ||
				!slices.Equal(got.readingShelves, first.readingShelves) {
				t.Fatalf("slow path did not restore visible state: %+v vs %+v", got, first)
			}
		})
	}
}

func TestOverlayFastPathInvalidatedBySources(t *testing.T) {
	t.Run("classification rows", func(t *testing.T) {
		f := newOverlayFastFixture(t)
		first := f.apply(nil)
		replaceFile(t, f.csv, csvHeader+classificationRow("book.epub", "fiction", "horror"))
		if f.s.poll(false, io.Discard) {
			t.Fatal("classification edit accepted before confirmation")
		}
		if !f.s.poll(false, io.Discard) {
			t.Fatal("classification edit was not confirmed")
		}
		f.now = f.scan.Add(time.Hour)
		got := f.apply(first)
		if len(got.books) == 0 || &got.books[0] == &first.books[0] {
			t.Fatal("classification change took the fast path")
		}
		if got.books[0].pub.Classification == nil || got.books[0].pub.Classification.Genres[0] != "horror" {
			t.Fatalf("classification = %+v", got.books[0].pub.Classification)
		}
		if got.overlayDigest == first.overlayDigest {
			t.Fatal("classification change did not change overlay digest")
		}
		if !got.catalogUpdated.Equal(f.now) || !got.books[0].pub.Updated.Equal(f.now) {
			t.Fatalf("classification timestamps = %v / %v, want %v", got.catalogUpdated, got.books[0].pub.Updated, f.now)
		}
		if !got.books[1].pub.Updated.Equal(first.books[1].pub.Updated) {
			t.Fatalf("untouched book timestamp changed: %v -> %v", first.books[1].pub.Updated, got.books[1].pub.Updated)
		}
	})

	t.Run("reading records", func(t *testing.T) {
		f := newOverlayFastFixture(t)
		first := f.apply(nil)
		replaceFile(t, f.history, "title,author,publication_year,isbn,date_read\nBook,Author,,,2/1/2021\n")
		if f.s.poll(false, io.Discard) {
			t.Fatal("reading edit accepted before confirmation")
		}
		if !f.s.poll(false, io.Discard) {
			t.Fatal("reading edit was not confirmed")
		}
		f.now = f.scan.Add(2 * time.Hour)
		got := f.apply(first)
		if len(got.books) == 0 || &got.books[0] == &first.books[0] {
			t.Fatal("reading change took the fast path")
		}
		reading := got.books[0].pub.Reading
		if reading == nil || !slices.Equal(reading.Dates, []string{"2021-02-01"}) {
			t.Fatalf("reading = %+v", reading)
		}
		if got.overlayDigest == first.overlayDigest {
			t.Fatal("reading change did not change overlay digest")
		}
		if !got.catalogUpdated.Equal(f.now) || !got.books[0].pub.Updated.Equal(f.now) {
			t.Fatalf("reading timestamps = %v / %v, want %v", got.catalogUpdated, got.books[0].pub.Updated, f.now)
		}
	})

	t.Run("reading configuration", func(t *testing.T) {
		f := newOverlayFastFixture(t)
		first := f.apply(nil)
		replaceFile(t, f.cfg, `{"libraryCSV":"table.csv","historyCSV":"history.csv"}`)
		if !f.s.poll(false, io.Discard) {
			t.Fatal("reading visibility change was not reported")
		}
		f.now = f.scan.Add(3 * time.Hour)
		got := f.apply(first)
		if len(got.books) == 0 || &got.books[0] == &first.books[0] {
			t.Fatal("reading configuration change took the fast path")
		}
		if got.hasReading || len(got.readingShelves) != 0 || got.books[0].pub.Reading != nil {
			t.Fatalf("reading remained visible: %+v / %v / %+v", got.hasReading, got.readingShelves, got.books[0].pub.Reading)
		}
		if got.books[0].pub.Classification == nil {
			t.Fatal("reading visibility change lost classification")
		}
		if got.overlayDigest == first.overlayDigest {
			t.Fatal("reading visibility change did not change overlay digest")
		}
		if !got.catalogUpdated.Equal(f.now) {
			t.Fatalf("reading visibility timestamp = %v, want %v", got.catalogUpdated, f.now)
		}
	})

	t.Run("reading projection invalidation", func(t *testing.T) {
		f := newOverlayFastFixture(t)
		first := f.apply(nil)
		f.s.reading.projected = nil
		got := f.apply(first)
		if len(got.books) == 0 || &got.books[0] == &first.books[0] {
			t.Fatal("invalidated reading projection took the fast path")
		}
		if f.s.reading.projected == nil {
			t.Fatal("reading projection was not rebuilt")
		}
		if got.overlayDigest != first.overlayDigest || !got.catalogUpdated.Equal(first.catalogUpdated) {
			t.Fatalf("reading projection invalidation changed visible state: %+v vs %+v", got, first)
		}
	})
}

func TestLiveUnchangedRescanPublishesReusedOverlay(t *testing.T) {
	dir, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	writeInternalBook(t, dir, "book.epub", epubtest.Book{Title: "Book", Creators: []string{"Author"}})
	cfg, csv, history := filepath.Join(state, "config.json"), filepath.Join(state, "table.csv"), filepath.Join(state, "history.csv")
	putFile(t, cfg, `{"libraryCSV":"table.csv","historyCSV":"history.csv","exposeReading":"read"}`)
	putFile(t, csv, csvHeader+classificationRow("book.epub", "fiction", "fantasy"))
	putFile(t, history, "title,author,publication_year,isbn,date_read\nBook,Author,,,1/2/2020\n")

	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	var nanos atomic.Int64
	nanos.Store(t0.UnixNano())
	clock := func() time.Time { return time.Unix(0, nanos.Load()).UTC() }
	live := NewLive()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- live.Run(ctx, dir, 10*time.Millisecond, io.Discard, WithCacheDir(cache), WithConfigFile(cfg), WithClock(clock))
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	waitFor := func(what string, ready func(*Library) bool) *Library {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if l := live.Current(); l != nil && ready(l) {
				return l
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", what)
		return nil
	}

	first := waitFor("initial overlay", func(l *Library) bool {
		return l.Classified() && l.HasReading() && len(l.List()) == 1 && l.List()[0].Classification != nil
	})
	second := awaitSnapshot(t, live, first)
	if &second.books[0] != &first.books[0] {
		t.Fatal("unchanged live rescan cloned the book slice")
	}
	if second.overlayDigest != first.overlayDigest ||
		!slices.Equal(second.readingShelves, first.readingShelves) ||
		second.hasReading != first.hasReading ||
		second.classified != first.classified ||
		!second.CatalogUpdated().Equal(first.CatalogUpdated()) ||
		!second.books[0].pub.Updated.Equal(first.books[0].pub.Updated) {
		t.Fatalf("unchanged live rescan changed visible state: %+v vs %+v", second, first)
	}
	if second.SourceOpens() != 0 {
		t.Fatalf("unchanged live rescan opened %d sources", second.SourceOpens())
	}

	t1 := t0.Add(time.Hour)
	nanos.Store(t1.UnixNano())
	replaceFile(t, csv, csvHeader+classificationRow("book.epub", "fiction", "horror"))
	edited := waitFor("classification edit", func(l *Library) bool {
		books := l.List()
		return len(books) == 1 && books[0].Classification != nil && books[0].Classification.Genres[0] == "horror"
	})
	if &edited.books[0] == &second.books[0] {
		t.Fatal("classification edit reused the unchanged book slice")
	}
	if edited.overlayDigest == second.overlayDigest || !edited.CatalogUpdated().Equal(t1) || !edited.books[0].pub.Updated.Equal(t1) {
		t.Fatalf("edited overlay = digest changed %v, timestamps %v / %v, want %v", edited.overlayDigest != second.overlayDigest, edited.CatalogUpdated(), edited.books[0].pub.Updated, t1)
	}
	if !edited.HasReading() || edited.List()[0].Reading == nil {
		t.Fatal("classification edit lost reading projection")
	}
}
