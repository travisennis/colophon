package library

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
)

func TestEstimateAdded(t *testing.T) {
	observed := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	birth, modified := observed.Add(-time.Hour), observed.Add(-24*time.Hour)
	future := observed.Add(time.Hour)
	farFuture := time.Date(2500, 2, 3, 4, 5, 6, 987654321, time.UTC)
	laterObserved := time.Date(2600, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ birth, modified, observed, want time.Time }{
		{birth, modified, observed, birth},
		{modified, birth, observed, modified},
		{observed, modified, observed, observed},
		{time.Time{}, modified, observed, modified},
		{future, modified, observed, modified},
		{time.Unix(0, 0), future, observed, observed},
		{time.Time{}, time.Time{}, observed, observed},
		{farFuture, time.Time{}, laterObserved, farFuture},
	} {
		if got := estimateAdded(tc.birth, tc.modified, tc.observed); !got.Equal(tc.want) {
			t.Errorf("birth %v, modified %v, observed %v: got %v, want %v", tc.birth, tc.modified, tc.observed, got, tc.want)
		}
	}
}

func TestLegacyBatchEvidence(t *testing.T) {
	first := time.Unix(100, 0).UTC()
	later := first.Add(time.Hour)
	for _, tc := range []struct {
		generation int64
		dates      []time.Time
		want       time.Time
	}{
		{1, nil, time.Time{}},
		{1, []time.Time{first}, first},
		{2, []time.Time{later, first}, first},
		{4, []time.Time{later, first, first}, first},
		{4, []time.Time{later, later, first}, time.Time{}},
		{2, []time.Time{later, later}, time.Time{}},
	} {
		var pubs []Publication
		for _, d := range tc.dates {
			pubs = append(pubs, Publication{Added: d})
		}
		if got := initialBatch(tc.generation, later, pubs); !got.Equal(tc.want) {
			t.Errorf("generation %d, dates %v: got %v, want %v", tc.generation, tc.dates, got, tc.want)
		}
	}
}

func TestFileDatesAndLegacyUpgrade(t *testing.T) {
	dir, base := t.TempDir(), t.TempDir()
	// Simulate the initial import long after the files were created.
	now := time.Now().UTC().Add(24 * time.Hour)
	first := now
	put := func(name, title string) {
		t.Helper()
		writeInternalBook(t, dir, name, epubtest.Book{Title: title, Identifier: "urn:test:" + name})
	}
	open := func() *Library {
		t.Helper()
		l, err := Open(dir, WithCacheDir(base), WithClock(func() time.Time { return now }))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return l
	}
	put("z.epub", "Zulu")
	put("a.epub", "Alpha")
	old := time.Unix(946684800, 0)
	for i, name := range []string{"z.epub", "a.epub"} {
		path := filepath.Join(dir, name)
		date := old.Add(-time.Duration(i) * 24 * time.Hour)
		if err := os.Chtimes(path, date, date); err != nil {
			t.Fatal(err)
		}
	}
	l := open()
	initial := l.List()
	for _, b := range initial {
		info, err := os.Stat(filepath.Join(dir, b.Filename))
		if err != nil {
			t.Fatal(err)
		}
		want := fileBirthTime(info)
		if want.IsZero() {
			want = info.ModTime()
		}
		if !b.Added.Equal(want) || !b.Updated.Equal(first) {
			t.Fatalf("initial dates %v %v, want %v %v", b.Added, b.Updated, want, first)
		}
	}
	checkRecent := func(l *Library, want string) {
		t.Helper()
		page, err := l.Browse(Query{Shelf: Recent, Page: 1, Limit: 1})
		if err != nil || len(page.Books) != 1 || page.Books[0].Title != want {
			t.Fatalf("recent: %v %v, want %s", page.Books, err, want)
		}
	}
	checkRecent(l, "Zulu")
	_ = l.Close()

	now = first.Add(time.Hour)
	put("later.epub", "Later")
	l = open()
	before := l.List()
	generation := l.Generation()
	for _, b := range before {
		if b.Title == "Later" && !b.Added.Equal(now) {
			t.Fatalf("later addition used file date %v", b.Added)
		}
	}
	_ = l.Close()
	// Recreate the legacy timestamp tie while retaining the later addition.
	db := openTestDB(t, dir, base)
	if _, err := db.Exec("UPDATE editions SET added_sec=?, added_nsec=? WHERE filename <> 'later.epub'", first.Unix(), first.Nanosecond()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM cache_meta WHERE meta_key='file_date_seeded'"); err != nil {
		t.Fatal(err)
	}
	// A failed commit must leave the original rows and migration eligibility intact.
	if _, err := db.Exec("CREATE TRIGGER reject_seed BEFORE INSERT ON cache_meta BEGIN SELECT RAISE(ABORT, 'reject seed'); END"); err != nil {
		t.Fatal(err)
	}
	if broken, err := Open(dir, WithCacheDir(base)); err == nil {
		_ = broken.Close()
		t.Fatal("expected migration to roll back")
	}
	if queryCount(t, db, "SELECT count(*) FROM editions WHERE added_sec=? AND added_nsec=?", first.Unix(), first.Nanosecond()) != 2 {
		t.Fatal("failed migration rewrote added dates")
	}
	if _, err := db.Exec("DROP TRIGGER reject_seed"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	now = now.Add(time.Hour)
	l = open()
	if l.SourceOpens() != 0 || l.Generation() <= generation || !l.CatalogUpdated().Equal(now) {
		t.Fatal("expected a metadata-only migration and refreshed catalog")
	}
	checkRecent(l, "Later")
	recovered := l.List()
	for i, b := range recovered {
		old := before[i]
		if b.ID != old.ID || !b.Added.Equal(old.Added) || !b.Updated.Equal(old.Updated) {
			t.Fatalf("%s: dates %v %v, want %v %v", b.Title, b.Added, b.Updated, old.Added, old.Updated)
		}
	}
	generation = l.Generation()
	_ = l.Close()
	now = now.Add(time.Hour)
	l = open()
	if l.SourceOpens() != 0 || l.Generation() != generation {
		t.Fatal("repeated migration")
	}
	_ = l.Close()

	if err := os.Rename(filepath.Join(dir, "z.epub"), filepath.Join(dir, "renamed.epub")); err != nil {
		t.Fatal(err)
	}
	put("a.epub", "Alpha revised")
	l = open()
	for i, b := range l.List() {
		if b.ID != before[i].ID || !b.Added.Equal(before[i].Added) {
			t.Fatalf("lost added date or identity for %s", b.Filename)
		}
	}
}
