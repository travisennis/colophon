package library

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/bookagent"
	"github.com/travisennis/colophon/internal/epub"
	"github.com/travisennis/colophon/internal/epub/epubtest"
)

const csvHeader = "filename,kind,genre,form,word_count,length_class,pages_est,pages_print,first_publish_year,series,series_index,ol_work_key,source\n"
const csvRow = "book.epub,fiction,fantasy; mystery,novel,54000,novel,180,212,1998,Orbit,2.5,OL1W,curated\n"

func putFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func replaceFile(t *testing.T, path, data string) {
	t.Helper()
	tmp := path + ".new"
	putFile(t, tmp, data)
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func TestClassificationTransactions(t *testing.T) {
	dir := t.TempDir()
	cfg, table := filepath.Join(dir, "settings.json"), filepath.Join(dir, "table.csv")
	putFile(t, cfg, `{"libraryCSV":"table.csv"}`)
	putFile(t, table, csvHeader+csvRow)
	s := classifications{configFile: cfg}
	var log bytes.Buffer
	if !s.poll(true, &log) || s.table == nil {
		t.Fatal(log.String())
	}
	original := s.table
	for _, broken := range []string{"", csvHeader, csvHeader + "book.epub,fiction,", csvHeader + csvRow + csvRow, csvHeader + csvRow + "\"partial"} {
		putFile(t, table, broken)
		for range 4 {
			if s.poll(false, &log) || s.table != original {
				t.Fatal("partial write replaced good table")
			}
		}
	}
	putFile(t, table, strings.Replace(csvHeader+csvRow, "fantasy", "horror", 1))
	if s.poll(false, &log) || s.table != original {
		t.Fatal("accepted unstable CSV")
	}
	if !s.poll(false, &log) || s.table == original {
		t.Fatal("never recovered")
	}
	putFile(t, cfg, `{"libraryCSV":`)
	if s.poll(false, &log) || s.table == nil {
		t.Fatal("invalid JSON replaced good table")
	}
	putFile(t, cfg, `{"libraryCSV":"missing.csv"}`)
	if !s.poll(false, &log) || s.table != nil {
		t.Fatal("previous source remained visible after switch")
	}
	if strings.Contains(log.String(), dir) || strings.Contains(log.String(), "book.epub") {
		t.Fatal("diagnostic leaked path")
	}
}

func TestClassificationsStaySeparate(t *testing.T) {
	dir, base, data := t.TempDir(), t.TempDir(), t.TempDir()
	cfg := filepath.Join(data, "config.json")
	putFile(t, cfg, `{"libraryCSV":"library.csv"}`)
	csv := filepath.Join(data, "library.csv")
	putFile(t, csv, csvHeader+csvRow+"Book.epub,wrong,,,,,,,,,,,\n")
	writeInternalBook(t, dir, "book.epub", epubtest.Book{Title: "First", Dates: []epubtest.DateSpec{{Text: "2010"}}, Series: []epubtest.SeriesSpec{{Name: "Orbit", Type: "series", Position: "8"}}})
	report, err := CheckWithCSV(dir, csv)
	if err != nil || report.Classifications == nil || *report.Classifications != (ClassificationTotals{Matched: 1, Unmatched: 1, Conflicts: 1}) {
		t.Fatalf("report %+v %v", report, err)
	}
	lib, err := Open(dir, WithCacheDir(base), WithConfigFile(cfg))
	if err != nil {
		t.Fatal(err)
	}
	p := lib.List()[0]
	if p.Classification == nil || p.Classification.Kind != "fiction" || len(p.Conflicts()) != 2 || p.Series[0].Position != 8 || p.ShelfSeries()[0].Position != 2.5 {
		t.Fatalf("metadata %+v", p)
	}
	p.Classification.Genres[0] = "changed"
	again, _ := lib.Get(p.ID)
	if again.Classification.Genres[0] != "fantasy" {
		t.Fatal("mutable classification")
	}
	if err := lib.Close(); err != nil {
		t.Fatal(err)
	}
	clean, err := Open(dir, WithCacheDir(base))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = clean.Close() }()
	raw := clean.List()[0]
	if clean.SourceOpens() != 0 || raw.Classification != nil || raw.ID != p.ID || strings.Contains(raw.Search.Text, "fantasy") || raw.Series[0].Position != 8 {
		t.Fatal("CSV leaked into cache")
	}
}

func TestBlankClassificationPreservesEPUB(t *testing.T) {
	table, err := bookagent.Parse([]byte(csvHeader + "book.epub,,,,,,,,,,,,\n"))
	if err != nil {
		t.Fatal(err)
	}
	c := table.Rows["book.epub"]
	p := Publication{Series: []epub.Series{{Name: "Orbit", Position: 8, HasPosition: true}}, Classification: &c}
	if p.ShelfSeries()[0].Position != 8 || len(p.Conflicts()) > 0 {
		t.Fatal("empty cells replaced EPUB data")
	}
}

func TestOverlayDigestTracksMatchedProjection(t *testing.T) {
	dir := t.TempDir()
	cfg, csv := filepath.Join(dir, "config.json"), filepath.Join(dir, "table.csv")
	putFile(t, cfg, `{"libraryCSV":"table.csv"}`)
	matched := "book.epub,fiction,fantasy; mystery,novel,54000,novel,180,212,1998,Orbit,2.5,OL1W,curated\n"
	unmatched := "unmatched.epub,fiction,horror,novel,1000,novel,10,12,2000,Other,1,OL2W,curated\n"
	putFile(t, csv, csvHeader+matched+unmatched)
	scan := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	base := &Library{
		books: []entry{
			{pub: Publication{ID: "edition-book", Filename: "book.epub", Title: "Book"}},
			{pub: Publication{ID: "edition-other", Filename: "other.epub", Title: "Other"}},
		},
		byID:           map[string]int{"edition-book": 0, "edition-other": 1},
		catalogUpdated: scan,
		config:         openConfig{now: func() time.Time { return scan }},
	}
	s := classifications{configFile: cfg}
	if !s.poll(true, io.Discard) || s.table == nil {
		t.Fatal("initial classification load failed")
	}
	first := s.apply(base, nil, io.Discard)
	firstDigest := first.ClassificationDigest()
	if firstDigest == ([32]byte{}) {
		t.Fatal("matched classification produced an empty digest")
	}
	rawDigest := s.table.Digest

	// Reorder rows, change CSV quoting and surrounding whitespace, and edit an
	// unmatched filename without changing the visible matched projection.
	formatted := `"book.epub"," fiction "," fantasy;  mystery "," novel "," 54000 "," novel "," 180 "," 212 "," 1998 "," Orbit "," 2.5 "," OL1W "," curated "` + "\n"
	changedUnmatched := "unmatched-renamed.epub,horror,horror,novel,2000,novel,20,22,2001,Other,3,OL2W,other\n"
	replaceFile(t, csv, csvHeader+changedUnmatched+formatted)
	if s.poll(false, io.Discard) {
		t.Fatal("unconfirmed raw edit became visible")
	}
	if !s.poll(false, io.Discard) {
		t.Fatal("raw edit was not reloaded")
	}
	if s.table == nil || s.table.Digest == rawDigest {
		t.Fatal("raw table digest did not change")
	}
	second := s.apply(base, first, io.Discard)
	if second.ClassificationDigest() != firstDigest {
		t.Fatalf("projection digest changed: %x -> %x", firstDigest, second.ClassificationDigest())
	}
	if !second.catalogUpdated.Equal(first.catalogUpdated) {
		t.Fatalf("catalog timestamp changed: %v -> %v", first.catalogUpdated, second.catalogUpdated)
	}
	firstBooks, secondBooks := first.List(), second.List()
	for i := range firstBooks {
		if !firstBooks[i].Updated.Equal(secondBooks[i].Updated) {
			t.Fatalf("book %d timestamp changed: %v -> %v", i, firstBooks[i].Updated, secondBooks[i].Updated)
		}
	}
	if secondBooks[1].Classification != nil {
		t.Fatal("unmatched book received classification")
	}
	if secondBooks[0].Classification == nil || secondBooks[0].Classification.SeriesIndex != "2.5" {
		t.Fatalf("matched classification changed: %+v", secondBooks[0].Classification)
	}
}

func TestOverlayTimestampsFollowScanClock(t *testing.T) {
	dir := t.TempDir()
	cfg, csv := filepath.Join(dir, "config.json"), filepath.Join(dir, "table.csv")
	putFile(t, cfg, `{"libraryCSV":"table.csv"}`)
	putFile(t, csv, csvHeader+csvRow)
	scan := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	future := time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC)
	stale := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	now := scan
	base := &Library{
		books:          []entry{{pub: Publication{Filename: "book.epub", ID: "edition"}}},
		byID:           map[string]int{"edition": 0},
		catalogUpdated: scan,
		config:         openConfig{now: func() time.Time { return now }},
	}
	setMtime := func(when time.Time) {
		t.Helper()
		if err := os.Chtimes(csv, when, when); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name string, got *Library, want time.Time) {
		t.Helper()
		if !got.catalogUpdated.Equal(want) {
			t.Fatalf("%s: CatalogUpdated = %v, want %v", name, got.catalogUpdated, want)
		}
		if !got.books[0].pub.Updated.Equal(want) {
			t.Fatalf("%s: book Updated = %v, want %v", name, got.books[0].pub.Updated, want)
		}
	}

	setMtime(future)
	s := classifications{configFile: cfg}
	if !s.poll(true, io.Discard) {
		t.Fatal("initial overlay load failed")
	}
	view := s.apply(base, nil, io.Discard)
	check("future mtime", view, scan)

	staleSource := classifications{configFile: cfg}
	setMtime(stale)
	if !staleSource.poll(true, io.Discard) {
		t.Fatal("stale overlay load failed")
	}
	check("stale mtime", staleSource.apply(base, nil, io.Discard), scan)

	// Touching the CSV without changing the visible table must preserve both
	// timestamps even when the scan clock has moved forward.
	now = scan.Add(time.Hour)
	setMtime(future)
	if s.poll(false, io.Discard) {
		t.Fatal("mtime-only touch reported an overlay change")
	}
	check("mtime-only touch", s.apply(base, view, io.Discard), scan)

	edit := func(name string, clock time.Time, row string, mtime time.Time) *Library {
		t.Helper()
		now = clock
		replaceFile(t, csv, csvHeader+row)
		setMtime(mtime)
		if s.poll(false, io.Discard) {
			t.Fatalf("%s: overlay change accepted before confirmation", name)
		}
		if !s.poll(false, io.Discard) {
			t.Fatalf("%s: overlay change was not confirmed", name)
		}
		view = s.apply(base, view, io.Discard)
		return view
	}

	first := strings.Replace(csvRow, "fantasy", "horror", 1)
	check("stale mtime edit", edit("stale mtime edit", scan.Add(2*time.Hour), first, stale), scan.Add(2*time.Hour))

	second := strings.Replace(first, "horror", "mystery", 1)
	check("future mtime edit", edit("future mtime edit", scan.Add(2*time.Hour), second, future), scan.Add(2*time.Hour).Add(time.Nanosecond))

	third := strings.Replace(second, "mystery", "western", 1)
	check("rolled-back clock edit", edit("rolled-back clock edit", scan, third, stale), scan.Add(2*time.Hour).Add(2*time.Nanosecond))
}

func TestLiveOverlayTimestampsUseScanClock(t *testing.T) {
	dir, cache, state := t.TempDir(), t.TempDir(), t.TempDir()
	writeInternalBook(t, dir, "book.epub", internalRichBook())
	cfg, csv := filepath.Join(state, "config.json"), filepath.Join(state, "table.csv")
	putFile(t, cfg, `{"libraryCSV":"table.csv"}`)
	putFile(t, csv, csvHeader+csvRow)
	future := time.Date(2035, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(csv, future, future); err != nil {
		t.Fatal(err)
	}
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

	initial := waitFor("initial classification", func(l *Library) bool { return l.Classified() })
	if !initial.CatalogUpdated().Equal(t0) || !initial.List()[0].Updated.Equal(t0) {
		t.Fatalf("initial overlay timestamps = %v / %v, want %v", initial.CatalogUpdated(), initial.List()[0].Updated, t0)
	}

	nanos.Store(t0.Add(time.Hour).UnixNano())
	futureTouch := time.Date(2036, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(csv, futureTouch, futureTouch); err != nil {
		t.Fatal(err)
	}
	seen := map[*Library]bool{}
	deadline := time.Now().Add(5 * time.Second)
	for len(seen) < 3 && time.Now().Before(deadline) {
		if l := live.Current(); l != nil {
			seen[l] = true
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(seen) < 3 {
		t.Fatal("scans did not continue after touching the CSV")
	}
	touched := live.Current()
	if !touched.CatalogUpdated().Equal(t0) || !touched.List()[0].Updated.Equal(t0) {
		t.Fatalf("touch changed timestamps to %v / %v", touched.CatalogUpdated(), touched.List()[0].Updated)
	}

	t1 := t0.Add(2 * time.Hour)
	nanos.Store(t1.UnixNano())
	replaceFile(t, csv, csvHeader+strings.Replace(csvRow, "fantasy", "horror", 1))
	edited := waitFor("classification edit", func(l *Library) bool {
		books := l.List()
		return len(books) == 1 && books[0].Classification != nil && books[0].Classification.Genres[0] == "horror"
	})
	if !edited.CatalogUpdated().Equal(t1) || !edited.List()[0].Updated.Equal(t1) {
		t.Fatalf("edited overlay timestamps = %v / %v, want %v", edited.CatalogUpdated(), edited.List()[0].Updated, t1)
	}
}
