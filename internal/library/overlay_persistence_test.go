package library

import (
	"context"
	"io"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
)

func classificationRow(name, kind, genre string) string {
	return name + "," + kind + "," + genre + ",novel,50000,novel,200,220,2000,,,OLW,curated\n"
}

func TestOverlayTimestampsSurviveWarmRestarts(t *testing.T) {
	dir, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	writeInternalBook(t, dir, "a.epub", epubtest.Book{Title: "A", Creators: []string{"Author"}})
	writeInternalBook(t, dir, "b.epub", epubtest.Book{Title: "B", Creators: []string{"Author"}})
	cfg, csv := filepath.Join(state, "config.json"), filepath.Join(state, "table.csv")
	putFile(t, cfg, `{"libraryCSV":"table.csv"}`)
	table := func(a, b string) string {
		return csvHeader + classificationRow("a.epub", "fiction", a) + classificationRow("b.epub", "nonfiction", b)
	}
	putFile(t, csv, table("fantasy", "history"))

	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	now := t0
	open := func() *Library {
		t.Helper()
		l, err := Open(dir, WithCacheDir(cache), WithConfigFile(cfg), WithClock(func() time.Time { return now }))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	byName := func(l *Library) map[string]Publication {
		out := map[string]Publication{}
		for _, p := range l.List() {
			out[p.Filename] = p
		}
		return out
	}

	first := open()
	books := byName(first)
	if !first.CatalogUpdated().Equal(t0) || !books["a.epub"].Updated.Equal(t0) || !books["b.epub"].Updated.Equal(t0) {
		t.Fatalf("initial timestamps = %v / %v / %v", first.CatalogUpdated(), books["a.epub"].Updated, books["b.epub"].Updated)
	}
	if books["a.epub"].Classification == nil || books["a.epub"].Classification.Genres[0] != "fantasy" {
		t.Fatalf("initial classification = %+v", books["a.epub"].Classification)
	}
	firstDigest := first.ClassificationDigest()
	if firstDigest == ([32]byte{}) {
		t.Fatal("overlay produced an empty digest")
	}
	_ = first.Close()

	// A live-style edit in the next process advances only the changed book and
	// the catalog timestamp.
	t1 := t0.Add(3 * time.Hour)
	now = t1
	replaceFile(t, csv, table("horror", "history"))
	edited := open()
	books = byName(edited)
	if !edited.CatalogUpdated().Equal(t1) || !books["a.epub"].Updated.Equal(t1) || !books["b.epub"].Updated.Equal(t0) {
		t.Fatalf("edited timestamps = %v / %v / %v, want %v / %v / %v", edited.CatalogUpdated(), books["a.epub"].Updated, books["b.epub"].Updated, t1, t1, t0)
	}
	if books["a.epub"].Classification.Genres[0] != "horror" {
		t.Fatalf("edited classification = %+v", books["a.epub"].Classification)
	}
	editedDigest := edited.ClassificationDigest()
	if editedDigest == firstDigest {
		t.Fatal("visible edit did not change the overlay digest")
	}
	_ = edited.Close()

	// Reopening the cache without an overlay change preserves CatalogUpdated,
	// the edited book's timestamp, the untouched book's timestamp, and the
	// digest even when the scan clock has moved forward.
	t2 := t1.Add(time.Hour)
	now = t2
	warm := open()
	books = byName(warm)
	if warm.SourceOpens() != 0 {
		t.Fatalf("warm restart opened %d EPUBs", warm.SourceOpens())
	}
	if !warm.CatalogUpdated().Equal(t1) || !books["a.epub"].Updated.Equal(t1) || !books["b.epub"].Updated.Equal(t0) {
		t.Fatalf("warm timestamps = %v / %v / %v, want %v / %v / %v", warm.CatalogUpdated(), books["a.epub"].Updated, books["b.epub"].Updated, t1, t1, t0)
	}
	if warm.ClassificationDigest() != editedDigest {
		t.Fatalf("warm digest changed: %x -> %x", editedDigest, warm.ClassificationDigest())
	}
	_ = warm.Close()

	// An edit made while the cache is closed advances at the new scan clock
	// and leaves the previously edited book's timestamp intact.
	t3 := t2.Add(time.Hour)
	now = t3
	replaceFile(t, csv, table("horror", "science"))
	later := open()
	books = byName(later)
	if !later.CatalogUpdated().Equal(t3) || !books["a.epub"].Updated.Equal(t1) || !books["b.epub"].Updated.Equal(t3) {
		t.Fatalf("later timestamps = %v / %v / %v, want %v / %v / %v", later.CatalogUpdated(), books["a.epub"].Updated, books["b.epub"].Updated, t3, t1, t3)
	}
	_ = later.Close()

	// A rolled-back scan clock still advances monotonically past the prior
	// visible overlay timestamp.
	now = t0
	replaceFile(t, csv, table("western", "science"))
	rolledBack := open()
	books = byName(rolledBack)
	want := t3.Add(time.Nanosecond)
	if !rolledBack.CatalogUpdated().Equal(want) || !books["a.epub"].Updated.Equal(want) || !books["b.epub"].Updated.Equal(t3) {
		t.Fatalf("rolled-back timestamps = %v / %v / %v, want %v / %v / %v", rolledBack.CatalogUpdated(), books["a.epub"].Updated, books["b.epub"].Updated, want, want, t3)
	}
	_ = rolledBack.Close()
}

func TestReadingOverlayTimestampsSurviveWarmRestarts(t *testing.T) {
	dir, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	writeInternalBook(t, dir, "north.epub", epubtest.Book{Title: "North", Creators: []string{"Author"}})
	cfg, history := filepath.Join(state, "config.json"), filepath.Join(state, "history.csv")
	putFile(t, cfg, `{"historyCSV":"history.csv","exposeReading":"read,history"}`)
	putFile(t, history, "title,author,publication_year,isbn,date_read\nNorth,Author,,,1/1/2020\n")

	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	now := t0
	open := func() *Library {
		t.Helper()
		l, err := Open(dir, WithCacheDir(cache), WithConfigFile(cfg), WithClock(func() time.Time { return now }))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	first := open()
	p := first.List()[0]
	if !first.CatalogUpdated().Equal(t0) || !p.Updated.Equal(t0) || p.Reading == nil || p.Reading.Status != Read {
		t.Fatalf("initial reading = %v / %v / %+v", first.CatalogUpdated(), p.Updated, p.Reading)
	}
	firstDigest := first.ClassificationDigest()
	if firstDigest == ([32]byte{}) {
		t.Fatal("reading overlay produced an empty digest")
	}
	_ = first.Close()

	t1 := t0.Add(2 * time.Hour)
	now = t1
	replaceFile(t, history, "title,author,publication_year,isbn,date_read\nNorth,Author,,,2/1/2021\n")
	edited := open()
	p = edited.List()[0]
	if !edited.CatalogUpdated().Equal(t1) || !p.Updated.Equal(t1) || p.Reading == nil || len(p.Reading.Dates) != 1 || p.Reading.Dates[0] != "2021-02-01" {
		t.Fatalf("edited reading = %v / %v / %+v", edited.CatalogUpdated(), p.Updated, p.Reading)
	}
	editedDigest := edited.ClassificationDigest()
	if editedDigest == firstDigest {
		t.Fatal("visible reading edit did not change the overlay digest")
	}
	_ = edited.Close()

	t2 := t1.Add(time.Hour)
	now = t2
	warm := open()
	p = warm.List()[0]
	if warm.SourceOpens() != 0 || !warm.CatalogUpdated().Equal(t1) || !p.Updated.Equal(t1) {
		t.Fatalf("warm reading timestamps = opens %d, %v / %v, want 0, %v / %v", warm.SourceOpens(), warm.CatalogUpdated(), p.Updated, t1, t1)
	}
	if warm.ClassificationDigest() != editedDigest || p.Reading == nil || len(p.Reading.Dates) != 1 || p.Reading.Dates[0] != "2021-02-01" {
		t.Fatalf("warm reading projection = %x / %+v", warm.ClassificationDigest(), p.Reading)
	}
	_ = warm.Close()

	t3 := t2.Add(time.Hour)
	now = t3
	replaceFile(t, history, "title,author,publication_year,isbn,date_read\nNorth,Author,,,3/1/2022\n")
	later := open()
	p = later.List()[0]
	if !later.CatalogUpdated().Equal(t3) || !p.Updated.Equal(t3) || p.Reading == nil || len(p.Reading.Dates) != 1 || p.Reading.Dates[0] != "2022-03-01" {
		t.Fatalf("later reading timestamps = %v / %v / %+v", later.CatalogUpdated(), p.Updated, p.Reading)
	}
	_ = later.Close()
}

func TestLiveWarmRestartPreservesOverlayTimestamps(t *testing.T) {
	dir, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	writeInternalBook(t, dir, "book.epub", epubtest.Book{Title: "Book", Creators: []string{"Author"}})
	cfg, csv := filepath.Join(state, "config.json"), filepath.Join(state, "table.csv")
	putFile(t, cfg, `{"libraryCSV":"table.csv"}`)
	putFile(t, csv, csvHeader+classificationRow("book.epub", "fiction", "fantasy"))

	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	raw, err := Open(dir, WithCacheDir(cache), WithClock(func() time.Time { return t0 }))
	if err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	var nanos atomic.Int64
	nanos.Store(t0.UnixNano())
	clock := func() time.Time { return time.Unix(0, nanos.Load()).UTC() }
	waitFor := func(live *Live, what string, ready func(*Library) bool) *Library {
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

	live := NewLive()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- live.Run(ctx, dir, 10*time.Millisecond, io.Discard, WithCacheDir(cache), WithConfigFile(cfg), WithClock(clock))
	}()
	initial := waitFor(live, "initial classification", func(l *Library) bool { return l.Classified() })
	if !initial.CatalogUpdated().Equal(t0) || !initial.List()[0].Updated.Equal(t0) {
		t.Fatalf("initial live timestamps = %v / %v, want %v", initial.CatalogUpdated(), initial.List()[0].Updated, t0)
	}

	t1 := t0.Add(3 * time.Hour)
	nanos.Store(t1.UnixNano())
	replaceFile(t, csv, csvHeader+classificationRow("book.epub", "fiction", "horror"))
	edited := waitFor(live, "classification edit", func(l *Library) bool {
		books := l.List()
		return len(books) == 1 && books[0].Classification != nil && books[0].Classification.Genres[0] == "horror"
	})
	if !edited.CatalogUpdated().Equal(t1) || !edited.List()[0].Updated.Equal(t1) {
		t.Fatalf("edited live timestamps = %v / %v, want %v", edited.CatalogUpdated(), edited.List()[0].Updated, t1)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// Block the restarted scan after its warm publish so both the warm view and
	// the post-scan view can be checked for timestamp stability.
	t2 := t1.Add(time.Hour)
	gate := make(chan struct{})
	reached := make(chan struct{}, 1)
	var restartNanos atomic.Int64
	restartNanos.Store(t2.UnixNano())
	restartClock := func() time.Time {
		select {
		case reached <- struct{}{}:
		default:
		}
		<-gate
		return time.Unix(0, restartNanos.Load()).UTC()
	}
	restarted := NewLive()
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan error, 1)
	go func() {
		done2 <- restarted.Run(ctx2, dir, time.Hour, io.Discard, WithCacheDir(cache), WithConfigFile(cfg), WithClock(restartClock))
	}()
	defer func() {
		cancel2()
		if err := <-done2; err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("restarted scan did not start")
	}
	warm := restarted.Current()
	if warm == nil || !warm.Classified() || !warm.CatalogUpdated().Equal(t1) || !warm.List()[0].Updated.Equal(t1) {
		t.Fatalf("warm snapshot timestamps = %v / %v, want %v", warm.CatalogUpdated(), warm.List()[0].Updated, t1)
	}
	if warm.SourceOpens() != 0 {
		t.Fatalf("warm snapshot opened %d EPUBs", warm.SourceOpens())
	}
	close(gate)
	rescanned := awaitSnapshot(t, restarted, warm)
	if rescanned.SourceOpens() != 0 || !rescanned.CatalogUpdated().Equal(t1) || !rescanned.List()[0].Updated.Equal(t1) {
		t.Fatalf("post-scan timestamps = opens %d, %v / %v, want 0, %v", rescanned.SourceOpens(), rescanned.CatalogUpdated(), rescanned.List()[0].Updated, t1)
	}

	t3 := t2.Add(time.Hour)
	restartNanos.Store(t3.UnixNano())
	replaceFile(t, csv, csvHeader+classificationRow("book.epub", "fiction", "western"))
	later := waitFor(restarted, "later classification edit", func(l *Library) bool {
		books := l.List()
		return len(books) == 1 && books[0].Classification != nil && books[0].Classification.Genres[0] == "western"
	})
	if !later.CatalogUpdated().Equal(t3) || !later.List()[0].Updated.Equal(t3) {
		t.Fatalf("later live timestamps = %v / %v, want %v", later.CatalogUpdated(), later.List()[0].Updated, t3)
	}
}

func TestOverlayMetadataInvalidatedOnCacheRebuild(t *testing.T) {
	dir, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	writeInternalBook(t, dir, "book.epub", epubtest.Book{Title: "Book", Creators: []string{"Author"}})
	cfg, csv := filepath.Join(state, "config.json"), filepath.Join(state, "table.csv")
	putFile(t, cfg, `{"libraryCSV":"table.csv"}`)
	putFile(t, csv, csvHeader+classificationRow("book.epub", "fiction", "fantasy"))

	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	now := t0
	open := func() *Library {
		t.Helper()
		l, err := Open(dir, WithCacheDir(cache), WithConfigFile(cfg), WithClock(func() time.Time { return now }))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	first := open()
	_ = first.Close()
	t1 := t0.Add(time.Hour)
	now = t1
	replaceFile(t, csv, csvHeader+classificationRow("book.epub", "fiction", "horror"))
	edited := open()
	if !edited.CatalogUpdated().Equal(t1) {
		t.Fatalf("edited CatalogUpdated = %v, want %v", edited.CatalogUpdated(), t1)
	}
	_ = edited.Close()

	// Schema rebuild discards private overlay metadata and derives the visible
	// timestamps from the rebuilt scan clock again.
	db := openTestDB(t, dir, cache)
	if _, err := db.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(time.Hour)
	now = t2
	rebuilt := open()
	p := rebuilt.List()[0]
	if rebuilt.SourceOpens() != 1 || !rebuilt.CatalogUpdated().Equal(t2) || !p.Updated.Equal(t2) {
		t.Fatalf("schema rebuild = opens %d, %v / %v, want 1, %v", rebuilt.SourceOpens(), rebuilt.CatalogUpdated(), p.Updated, t2)
	}
	if p.Classification == nil || p.Classification.Genres[0] != "horror" {
		t.Fatalf("rebuilt classification = %+v", p.Classification)
	}
	_ = rebuilt.Close()

	// Extractor rebuild behaves the same way.
	db = openTestDB(t, dir, cache)
	if _, err := db.Exec("UPDATE cache_meta SET meta_value = '999' WHERE meta_key = 'extractor_version'"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	t3 := t2.Add(time.Hour)
	now = t3
	rebuilt = open()
	p = rebuilt.List()[0]
	if rebuilt.SourceOpens() != 1 || !rebuilt.CatalogUpdated().Equal(t3) || !p.Updated.Equal(t3) {
		t.Fatalf("extractor rebuild = opens %d, %v / %v, want 1, %v", rebuilt.SourceOpens(), rebuilt.CatalogUpdated(), p.Updated, t3)
	}
	if p.Classification == nil || p.Classification.Genres[0] != "horror" {
		t.Fatalf("extractor rebuilt classification = %+v", p.Classification)
	}
	_ = rebuilt.Close()
}

func TestMalformedOverlayMetadataIsIgnored(t *testing.T) {
	dir, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	writeInternalBook(t, dir, "book.epub", epubtest.Book{Title: "Book", Creators: []string{"Author"}})
	cfg, csv := filepath.Join(state, "config.json"), filepath.Join(state, "table.csv")
	putFile(t, cfg, `{"libraryCSV":"table.csv"}`)
	putFile(t, csv, csvHeader+classificationRow("book.epub", "fiction", "fantasy"))
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	now := t0
	open := func() *Library {
		t.Helper()
		l, err := Open(dir, WithCacheDir(cache), WithConfigFile(cfg), WithClock(func() time.Time { return now }))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	first := open()
	_ = first.Close()

	db := openTestDB(t, dir, cache)
	if _, err := db.Exec("UPDATE cache_meta SET meta_value = 'not-json' WHERE meta_key = ?", overlayStateMetaKey); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	now = t0.Add(time.Hour)
	recovered := open()
	p := recovered.List()[0]
	if !recovered.CatalogUpdated().Equal(t0) || !p.Updated.Equal(t0) || p.Classification == nil || p.Classification.Genres[0] != "fantasy" {
		t.Fatalf("recovered overlay = %v / %v / %+v", recovered.CatalogUpdated(), p.Updated, p.Classification)
	}
	_ = recovered.Close()
}
