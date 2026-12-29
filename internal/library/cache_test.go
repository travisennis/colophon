package library_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub"
	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/library"
)

type testClock struct {
	t time.Time
}

func (c *testClock) now() time.Time  { return c.t }
func (c *testClock) set(t time.Time) { c.t = t }

func openCached(t *testing.T, dir, cacheBase string, clock *testClock, opts ...library.Option) *library.Library {
	t.Helper()
	options := []library.Option{library.WithCacheDir(cacheBase)}
	if clock != nil {
		options = append(options, library.WithClock(clock.now))
	}
	options = append(options, opts...)
	lib, err := library.Open(dir, options...)
	if err != nil {
		t.Fatalf("open library: %v", err)
	}
	t.Cleanup(func() { _ = lib.Close() })
	return lib
}

func closeLib(t *testing.T, lib *library.Library) {
	t.Helper()
	if err := lib.Close(); err != nil {
		t.Fatal(err)
	}
}

func readSource(t *testing.T, lib *library.Library, id string) ([]byte, string) {
	t.Helper()
	src, err := lib.OpenSource(id)
	if err != nil {
		t.Fatalf("OpenSource(%q): %v", id, err)
	}
	defer func() { _ = src.Close() }()
	data, err := io.ReadAll(src.File)
	if err != nil {
		t.Fatal(err)
	}
	return data, src.ETag
}

func richBook() epubtest.Book {
	return epubtest.Book{
		Titles: []epubtest.TitleSpec{
			{
				Text:     "The Craft",
				Type:     "main",
				Language: "en",
				FileAs:   "Craft, The",
				AlternateScripts: []epubtest.LocalizedText{
					{Text: "L'Art", Language: "fr"},
				},
			},
			{Text: "A Study", Type: "subtitle"},
		},
		CreatorSpecs: []epubtest.PersonSpec{
			{
				Name: "Émile Zola", Role: "aut", FileAs: "Zola, Émile",
				AlternateScripts: []epubtest.LocalizedText{{Text: "埃米尔·左拉", Language: "zh"}},
			},
		},
		Contributors: []epubtest.PersonSpec{{Name: "Mira T.", Role: "trl"}},
		Identifiers: []epubtest.IdentifierSpec{
			{ID: "uid", Value: "urn:isbn:9780141439518", Scheme: "ISBN", Primary: true},
			{ID: "work-id", Value: "urn:work:craft-1", Scheme: "work"},
		},
		Dates: []epubtest.DateSpec{
			{Text: "1895", Event: "publication"},
			{Text: "2020-05-06T07:08:09Z", Event: "modification"},
		},
		Publishers:      []string{"Acme Press"},
		Languages:       []string{"en", "fr"},
		Rights:          []string{"Public Domain"},
		Subjects:        []string{"Classics", "Fiction"},
		Description:     "A <b>bold</b> &amp; classic tale.",
		Series:          []epubtest.SeriesSpec{{Name: "Saga", Type: "series", Position: "2.5"}, {Name: "Complete Works", Type: "set"}},
		Covers:          []epubtest.CoverSpec{{ID: "cover-img", Path: "images/cover.jpg", MediaType: "image/jpeg"}},
		PackageModified: "2020-01-02T03:04:05Z",
	}
}

func fallbackBook() epubtest.Book {
	return epubtest.Book{
		Creators: []string{"Anonymous"},
		Series:   []epubtest.SeriesSpec{{Name: "Saga", Type: "series", Position: "2.5"}, {Name: "Other", Position: "5", Calibre: true}},
	}
}

func normalizeCompareTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC()
}

func assertMetadataEqual(t *testing.T, got, want []library.Publication) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("publications = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(normalizedPublication(got[i]), normalizedPublication(want[i])) {
			t.Fatalf("publication %d differs\ngot:  %+v\nwant: %+v", i, got[i], want[i])
		}
	}
}

func normalizedPublication(p library.Publication) library.Publication {
	p.Added = time.Time{}
	p.Updated = time.Time{}
	p.Stale = false
	p.Modified = normalizeCompareTime(p.Modified)
	if p.HasPackageModifiedTime {
		p.PackageModifiedTime = normalizeCompareTime(p.PackageModifiedTime)
	} else {
		p.PackageModifiedTime = time.Time{}
	}
	p.Dates = append([]epub.Date(nil), p.Dates...)
	for i := range p.Dates {
		if p.Dates[i].HasInstant {
			p.Dates[i].Instant = normalizeCompareTime(p.Dates[i].Instant)
		} else {
			p.Dates[i].Instant = time.Time{}
		}
	}
	if p.PublicationDate != nil {
		copy := *p.PublicationDate
		if copy.HasInstant {
			copy.Instant = normalizeCompareTime(copy.Instant)
		} else {
			copy.Instant = time.Time{}
		}
		p.PublicationDate = &copy
	}
	return p
}

func TestWarmStartupOpensZeroUnchangedEPUBs(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t0 := time.Date(2024, 3, 4, 5, 6, 7, 0, time.UTC)
	clock := &testClock{t: t0}
	writeBook(t, dir, "a.epub", richBook())
	writeBook(t, dir, "b.epub", epubtest.Book{Title: "Beta", Creators: []string{"Grace Hopper"}})

	lib := openCached(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 2 {
		t.Fatalf("cold SourceOpens = %d, want 2", opens)
	}
	if !lib.CatalogUpdated().Equal(t0) {
		t.Fatalf("CatalogUpdated = %v, want %v", lib.CatalogUpdated(), t0)
	}
	first := lib.List()
	for _, book := range first {
		if !book.Added.Equal(t0) || !book.Updated.Equal(t0) {
			t.Fatalf("book %q added/updated = %v/%v, want %v", book.Filename, book.Added, book.Updated, t0)
		}
	}
	closeLib(t, lib)

	clock.set(t0.Add(time.Hour))
	warm := openCached(t, dir, cacheBase, clock)
	if opens := warm.SourceOpens(); opens != 0 {
		t.Fatalf("warm SourceOpens = %d, want 0", opens)
	}
	if !warm.CatalogUpdated().Equal(t0) {
		t.Fatalf("warm CatalogUpdated = %v, want %v", warm.CatalogUpdated(), t0)
	}
	assertMetadataEqual(t, warm.List(), first)
	for _, book := range warm.List() {
		if !book.Added.Equal(t0) || !book.Updated.Equal(t0) {
			t.Fatalf("warm book %q added/updated = %v/%v, want %v", book.Filename, book.Added, book.Updated, t0)
		}
	}
}

func TestOneFileReplacementAndChangedPrimaryID(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t1 := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := &testClock{t: t1}
	writeBook(t, dir, "book.epub", epubtest.Book{
		Title: "Original", Creators: []string{"Ada Lovelace"},
		Identifier: "urn:isbn:111", Subjects: []string{"Old Subject"},
	})
	lib := openCached(t, dir, cacheBase, clock)
	old := lib.List()[0]
	closeLib(t, lib)

	t2 := t1.Add(100 * time.Millisecond)
	clock.set(t2)
	newBytes := writeBook(t, dir, "book.epub", epubtest.Book{
		Title: "Replacement", Creators: []string{"Grace Hopper"},
		Identifier: "urn:isbn:222", Subjects: []string{"New Subject"},
	})
	lib = openCached(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 1 {
		t.Fatalf("replacement SourceOpens = %d, want 1", opens)
	}
	if !lib.CatalogUpdated().Equal(t2) {
		t.Fatalf("CatalogUpdated = %v, want %v", lib.CatalogUpdated(), t2)
	}
	if _, ok := lib.Get(old.ID); ok {
		t.Fatalf("old ID %q still resolves after replacement", old.ID)
	}
	replacement := lib.List()[0]
	if replacement.ID == old.ID {
		t.Fatalf("replacement kept old ID %q", old.ID)
	}
	if replacement.Title != "Replacement" || replacement.PrimaryIdentifier != "urn:isbn:222" ||
		!containsString(replacement.Subjects, "New Subject") || !containsString(replacement.Search.Subjects, "new subject") {
		t.Fatalf("replacement metadata = %+v", replacement)
	}
	if !replacement.Added.Equal(t2) || !replacement.Updated.Equal(t2) {
		t.Fatalf("replacement added/updated = %v/%v", replacement.Added, replacement.Updated)
	}
	got, _ := readSource(t, lib, replacement.ID)
	if string(got) != string(newBytes) {
		t.Fatal("download did not return replacement bytes")
	}
	closeLib(t, lib)

	// A second warm start keeps the replacement identity without opening.
	t3 := t2.Add(100 * time.Millisecond)
	clock.set(t3)
	warm := openCached(t, dir, cacheBase, clock)
	if opens := warm.SourceOpens(); opens != 0 {
		t.Fatalf("warm after replacement SourceOpens = %d, want 0", opens)
	}
	if got := warm.List()[0].ID; got != replacement.ID {
		t.Fatalf("replacement ID changed across warm start: %q -> %q", replacement.ID, got)
	}
}

func TestMatchingPrimaryIdentifierPreservesID(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t1 := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)
	clock := &testClock{t: t1}
	writeBook(t, dir, "book.epub", epubtest.Book{
		Title: "First Edition", Creators: []string{"Writer"}, Identifier: "urn:isbn:same",
	})
	lib := openCached(t, dir, cacheBase, clock)
	first := lib.List()[0]
	closeLib(t, lib)

	t2 := t1.Add(250 * time.Millisecond)
	clock.set(t2)
	newBytes := writeBook(t, dir, "book.epub", epubtest.Book{
		Title: "Corrected Edition", Creators: []string{"Writer", "Editor"}, Identifier: "urn:isbn:same",
		Subjects: []string{"Revised"},
	})
	lib = openCached(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 1 {
		t.Fatalf("SourceOpens = %d, want 1", opens)
	}
	updated := lib.List()[0]
	if updated.ID != first.ID {
		t.Fatalf("matching primary identifier changed ID: %q -> %q", first.ID, updated.ID)
	}
	if updated.Title != "Corrected Edition" || len(updated.Creators) != 2 {
		t.Fatalf("replacement metadata = %+v", updated)
	}
	if !updated.Added.Equal(t1) || !updated.Updated.Equal(t2) {
		t.Fatalf("added/updated = %v/%v, want %v/%v", updated.Added, updated.Updated, t1, t2)
	}
	if !lib.CatalogUpdated().Equal(t2) {
		t.Fatalf("CatalogUpdated = %v, want %v", lib.CatalogUpdated(), t2)
	}
	got, _ := readSource(t, lib, updated.ID)
	if string(got) != string(newBytes) {
		t.Fatal("same ID did not serve corrected bytes")
	}
}

func TestUnambiguousRenamePreservesID(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t1 := time.Date(2024, 4, 1, 0, 0, 0, 0, time.UTC)
	clock := &testClock{t: t1}
	data := writeBook(t, dir, "old-name.epub", richBook())
	lib := openCached(t, dir, cacheBase, clock)
	before := lib.List()[0]
	_, etagBefore := readSource(t, lib, before.ID)
	closeLib(t, lib)

	if err := os.Rename(filepath.Join(dir, "old-name.epub"), filepath.Join(dir, "new-name.epub")); err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(300 * time.Millisecond)
	clock.set(t2)
	lib = openCached(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 1 {
		t.Fatalf("rename SourceOpens = %d, want 1", opens)
	}
	after := lib.List()[0]
	if after.ID != before.ID {
		t.Fatalf("rename changed ID: %q -> %q", before.ID, after.ID)
	}
	if after.Filename != "new-name.epub" {
		t.Fatalf("filename = %q", after.Filename)
	}
	if !after.Added.Equal(t1) || !after.Updated.Equal(t2) {
		t.Fatalf("added/updated = %v/%v, want %v/%v", after.Added, after.Updated, t1, t2)
	}
	if !lib.CatalogUpdated().Equal(t2) {
		t.Fatalf("CatalogUpdated = %v, want %v", lib.CatalogUpdated(), t2)
	}
	got, etagAfter := readSource(t, lib, after.ID)
	if string(got) != string(data) || etagAfter != etagBefore {
		t.Fatal("rename changed downloaded bytes or ETag")
	}
	closeLib(t, lib)

	t3 := t2.Add(100 * time.Millisecond)
	clock.set(t3)
	warm := openCached(t, dir, cacheBase, clock)
	if opens := warm.SourceOpens(); opens != 0 {
		t.Fatalf("warm after rename SourceOpens = %d, want 0", opens)
	}
	if got := warm.List()[0]; got.ID != before.ID || !got.Updated.Equal(t2) {
		t.Fatalf("warm after rename = %+v", got)
	}
}

func TestDeletionRemovesEditionsWithoutOpeningSources(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t1 := time.Date(2024, 5, 1, 0, 0, 0, 0, time.UTC)
	clock := &testClock{t: t1}
	writeBook(t, dir, "one.epub", epubtest.Book{Title: "One"})
	writeBook(t, dir, "two.epub", epubtest.Book{Title: "Two"})
	lib := openCached(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 2 {
		t.Fatalf("cold opens = %d, want 2", opens)
	}
	closeLib(t, lib)

	t2 := t1.Add(100 * time.Millisecond)
	clock.set(t2)
	if err := os.Remove(filepath.Join(dir, "one.epub")); err != nil {
		t.Fatal(err)
	}
	lib = openCached(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 0 {
		t.Fatalf("deletion opens = %d, want 0", opens)
	}
	if books := lib.List(); len(books) != 1 || books[0].Title != "Two" {
		t.Fatalf("books after delete = %+v", books)
	}
	if !lib.CatalogUpdated().Equal(t2) {
		t.Fatalf("CatalogUpdated = %v, want %v", lib.CatalogUpdated(), t2)
	}
	closeLib(t, lib)

	t3 := t2.Add(100 * time.Millisecond)
	clock.set(t3)
	if err := os.Remove(filepath.Join(dir, "two.epub")); err != nil {
		t.Fatal(err)
	}
	lib = openCached(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 0 {
		t.Fatalf("last deletion opens = %d, want 0", opens)
	}
	if books := lib.List(); len(books) != 0 {
		t.Fatalf("books after last delete = %+v", books)
	}
	if !lib.CatalogUpdated().Equal(t3) {
		t.Fatalf("CatalogUpdated = %v, want %v", lib.CatalogUpdated(), t3)
	}
	closeLib(t, lib)

	t4 := t3.Add(100 * time.Millisecond)
	clock.set(t4)
	empty := openCached(t, dir, cacheBase, clock)
	if opens := empty.SourceOpens(); opens != 0 {
		t.Fatalf("warm empty opens = %d, want 0", opens)
	}
	if !empty.CatalogUpdated().Equal(t3) {
		t.Fatalf("warm empty CatalogUpdated = %v, want %v", empty.CatalogUpdated(), t3)
	}
}

func TestDuplicateCopiesStableIdentityAcrossRestarts(t *testing.T) {
	data, err := epubtest.Build(epubtest.Book{Title: "Same Book", CreatorSpecs: nil})
	if err != nil {
		t.Fatal(err)
	}
	t.Run("copy appears and is removed", func(t *testing.T) {
		dir := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		t1 := time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC)
		clock := &testClock{t: t1}
		if err := os.WriteFile(filepath.Join(dir, "z-original.epub"), data, 0600); err != nil {
			t.Fatal(err)
		}
		lib := openCached(t, dir, cacheBase, clock)
		if opens := lib.SourceOpens(); opens != 1 {
			t.Fatalf("cold opens = %d, want 1", opens)
		}
		original := lib.List()[0]
		closeLib(t, lib)

		t2 := t1.Add(100 * time.Millisecond)
		clock.set(t2)
		if err := os.WriteFile(filepath.Join(dir, "a-copy.epub"), data, 0600); err != nil {
			t.Fatal(err)
		}
		lib = openCached(t, dir, cacheBase, clock)
		if opens := lib.SourceOpens(); opens != 1 {
			t.Fatalf("copy add opens = %d, want 1", opens)
		}
		books := lib.List()
		if len(books) != 2 {
			t.Fatalf("books = %d, want 2", len(books))
		}
		if books[0].ID == books[1].ID {
			t.Fatalf("duplicate IDs: %q", books[0].ID)
		}
		byName := map[string]library.Publication{}
		for _, book := range books {
			byName[book.Filename] = book
		}
		if byName["z-original.epub"].ID != original.ID {
			t.Fatalf("original ID changed when copy appeared: %q -> %q", original.ID, byName["z-original.epub"].ID)
		}
		copyBook := byName["a-copy.epub"]
		if copyBook.ID == original.ID || copyBook.ID == "" {
			t.Fatalf("copy ID = %q, original = %q", copyBook.ID, original.ID)
		}
		for _, book := range books {
			got, _ := readSource(t, lib, book.ID)
			if string(got) != string(data) {
				t.Fatalf("download mismatch for %q", book.ID)
			}
		}
		closeLib(t, lib)

		t3 := t2.Add(100 * time.Millisecond)
		clock.set(t3)
		if err := os.Remove(filepath.Join(dir, "a-copy.epub")); err != nil {
			t.Fatal(err)
		}
		lib = openCached(t, dir, cacheBase, clock)
		if opens := lib.SourceOpens(); opens != 0 {
			t.Fatalf("copy removal opens = %d, want 0", opens)
		}
		remaining := lib.List()
		if len(remaining) != 1 || remaining[0].ID != original.ID || remaining[0].Filename != "z-original.epub" {
			t.Fatalf("remaining after copy removal = %+v", remaining)
		}
		got, _ := readSource(t, lib, original.ID)
		if string(got) != string(data) {
			t.Fatal("original download failed after copy removal")
		}
	})

	t.Run("original is removed while copy survives", func(t *testing.T) {
		dir := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "cache")
		t1 := time.Date(2024, 6, 2, 0, 0, 0, 0, time.UTC)
		clock := &testClock{t: t1}
		if err := os.WriteFile(filepath.Join(dir, "z-original.epub"), data, 0600); err != nil {
			t.Fatal(err)
		}
		lib := openCached(t, dir, cacheBase, clock)
		original := lib.List()[0]
		closeLib(t, lib)

		t2 := t1.Add(100 * time.Millisecond)
		clock.set(t2)
		if err := os.WriteFile(filepath.Join(dir, "a-copy.epub"), data, 0600); err != nil {
			t.Fatal(err)
		}
		lib = openCached(t, dir, cacheBase, clock)
		var copyBook library.Publication
		for _, book := range lib.List() {
			if book.Filename == "a-copy.epub" {
				copyBook = book
			}
		}
		if copyBook.ID == "" || copyBook.ID == original.ID {
			t.Fatalf("copy book = %+v, original = %+v", copyBook, original)
		}
		closeLib(t, lib)

		t3 := t2.Add(100 * time.Millisecond)
		clock.set(t3)
		if err := os.Remove(filepath.Join(dir, "z-original.epub")); err != nil {
			t.Fatal(err)
		}
		lib = openCached(t, dir, cacheBase, clock)
		if opens := lib.SourceOpens(); opens != 0 {
			t.Fatalf("original removal opens = %d, want 0", opens)
		}
		remaining := lib.List()
		if len(remaining) != 1 || remaining[0].ID != copyBook.ID || remaining[0].Filename != "a-copy.epub" {
			t.Fatalf("surviving copy = %+v, want ID %q", remaining, copyBook.ID)
		}
		if _, ok := lib.Get(original.ID); ok {
			t.Fatalf("removed original ID %q still resolves", original.ID)
		}
		got, _ := readSource(t, lib, copyBook.ID)
		if string(got) != string(data) {
			t.Fatal("surviving copy download failed")
		}
	})
}

func TestCorruptCacheRecoversAndPreservesMetadata(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t1 := time.Date(2024, 7, 1, 0, 0, 0, 0, time.UTC)
	clock := &testClock{t: t1}
	writeBook(t, dir, "craft.epub", richBook())
	lib := openCached(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 1 {
		t.Fatalf("cold opens = %d, want 1", opens)
	}
	before := lib.List()
	beforeWarnings := lib.Warnings()
	closeLib(t, lib)

	cacheDir, err := library.CacheDir(dir, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "catalog.sqlite"), []byte("definitely not a sqlite database"), 0600); err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(100 * time.Millisecond)
	clock.set(t2)
	recovered := openCached(t, dir, cacheBase, clock)
	if opens := recovered.SourceOpens(); opens != 1 {
		t.Fatalf("corrupt recovery opens = %d, want 1", opens)
	}
	if !recovered.CatalogUpdated().Equal(t2) {
		t.Fatalf("CatalogUpdated = %v, want %v", recovered.CatalogUpdated(), t2)
	}
	after := recovered.List()
	assertMetadataEqual(t, after, before)
	if len(after) != 1 || !after[0].Added.Equal(t2) || !after[0].Updated.Equal(t2) {
		t.Fatalf("rebuilt timestamps = %+v", after)
	}
	if !reflect.DeepEqual(recovered.Warnings(), beforeWarnings) {
		t.Fatalf("warnings changed after recovery: %+v -> %+v", beforeWarnings, recovered.Warnings())
	}
	closeLib(t, recovered)

	t3 := t2.Add(100 * time.Millisecond)
	clock.set(t3)
	warm := openCached(t, dir, cacheBase, clock)
	if opens := warm.SourceOpens(); opens != 0 {
		t.Fatalf("warm after recovery opens = %d, want 0", opens)
	}
	if !warm.CatalogUpdated().Equal(t2) {
		t.Fatalf("warm CatalogUpdated = %v, want %v", warm.CatalogUpdated(), t2)
	}
}

func TestCacheLossRebuildsIdenticalBibliographicData(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t1 := time.Date(2024, 8, 1, 0, 0, 0, 0, time.UTC)
	clock := &testClock{t: t1}
	writeBook(t, dir, "craft.epub", richBook())
	writeBook(t, dir, "Odd Name.epub", fallbackBook())
	lib := openCached(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 2 {
		t.Fatalf("cold opens = %d, want 2", opens)
	}
	before := lib.List()
	beforeWarnings := lib.Warnings()
	ids := map[string]string{}
	for _, book := range before {
		ids[book.Filename] = book.ID
	}
	closeLib(t, lib)

	cacheDir, err := library.CacheDir(dir, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(cacheDir); err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(time.Second)
	clock.set(t2)
	rebuilt := openCached(t, dir, cacheBase, clock)
	if opens := rebuilt.SourceOpens(); opens != 2 {
		t.Fatalf("cache loss opens = %d, want 2", opens)
	}
	after := rebuilt.List()
	assertMetadataEqual(t, after, before)
	for _, book := range after {
		if ids[book.Filename] != book.ID {
			t.Fatalf("clean rebuild changed deterministic ID for %q: %q -> %q", book.Filename, ids[book.Filename], book.ID)
		}
		if !book.Added.Equal(t2) || !book.Updated.Equal(t2) {
			t.Fatalf("rebuilt timestamps = %v/%v, want %v", book.Added, book.Updated, t2)
		}
	}
	if !rebuilt.CatalogUpdated().Equal(t2) {
		t.Fatalf("CatalogUpdated = %v, want %v", rebuilt.CatalogUpdated(), t2)
	}
	if !reflect.DeepEqual(rebuilt.Warnings(), beforeWarnings) {
		t.Fatalf("warnings changed after rebuild: %+v -> %+v", beforeWarnings, rebuilt.Warnings())
	}
}

func TestStaleChangedBookPreservesLastGoodAndSafeDownload(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t1 := time.Date(2024, 9, 1, 0, 0, 0, 0, time.UTC)
	clock := &testClock{t: t1}
	original := writeBook(t, dir, "book.epub", epubtest.Book{
		Title: "Last Good", Creators: []string{"Ada Lovelace"}, Identifier: "urn:isbn:good",
	})
	lib := openCached(t, dir, cacheBase, clock)
	before := lib.List()[0]
	closeLib(t, lib)

	if err := os.WriteFile(filepath.Join(dir, "book.epub"), []byte("corrupted book bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(100 * time.Millisecond)
	clock.set(t2)
	lib = openCached(t, dir, cacheBase, clock)
	if opens := lib.SourceOpens(); opens != 1 {
		t.Fatalf("failed re-read opens = %d, want 1", opens)
	}
	if !lib.CatalogUpdated().Equal(t1) {
		t.Fatalf("failed re-read advanced CatalogUpdated to %v", lib.CatalogUpdated())
	}
	preserved := lib.List()
	if len(preserved) != 1 || preserved[0].ID != before.ID || preserved[0].Title != "Last Good" || !preserved[0].Stale {
		t.Fatalf("preserved publication = %+v", preserved)
	}
	if warnings := lib.Warnings(); len(warnings) == 0 || warnings[0].Name != "book.epub" {
		t.Fatalf("missing failed-file warning: %+v", warnings)
	}
	if src, err := lib.OpenSource(before.ID); !errors.Is(err, library.ErrUnavailable) {
		if src != nil {
			_ = src.Close()
		}
		t.Fatalf("changed file download err = %v, want ErrUnavailable", err)
	}
	closeLib(t, lib)

	// Restoring the original bytes restores usability without changing the ID.
	if err := os.WriteFile(filepath.Join(dir, "book.epub"), original, 0600); err != nil {
		t.Fatal(err)
	}
	t3 := t2.Add(100 * time.Millisecond)
	clock.set(t3)
	repaired := openCached(t, dir, cacheBase, clock)
	if opens := repaired.SourceOpens(); opens != 1 {
		t.Fatalf("repair opens = %d, want 1", opens)
	}
	book := repaired.List()[0]
	if book.ID != before.ID || book.Stale {
		t.Fatalf("repaired book = %+v", book)
	}
	got, _ := readSource(t, repaired, book.ID)
	if string(got) != string(original) {
		t.Fatal("repaired download bytes differ")
	}
}

func TestCacheDirectoryLocationAndPermissions(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	writeBook(t, dir, "book.epub", epubtest.Book{Title: "Book"})
	lib := openCached(t, dir, cacheBase, nil)
	closeLib(t, lib)

	cacheDir, err := library.CacheDir(dir, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0700 {
		t.Fatalf("cache dir mode = %o, want 700", info.Mode().Perm())
	}
	for _, name := range []string{"catalog.sqlite", "lock"} {
		fileInfo, err := os.Stat(filepath.Join(cacheDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if fileInfo.Mode().Perm() != 0600 {
			t.Fatalf("%s mode = %o, want 600", name, fileInfo.Mode().Perm())
		}
	}
	resolvedBase, err := filepath.EvalSymlinks(cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(cacheDir, resolvedBase+string(filepath.Separator)) {
		t.Fatalf("cache dir %q is not under base %q", cacheDir, resolvedBase)
	}

	otherRoot := t.TempDir()
	otherDir, err := library.CacheDir(otherRoot, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	if otherDir == cacheDir {
		t.Fatal("different roots shared a cache directory")
	}

	nested := filepath.Join(dir, "nested-cache")
	if _, err := library.Open(dir, library.WithCacheDir(nested)); !errors.Is(err, library.ErrCacheInsideLibrary) {
		t.Fatalf("nested cache err = %v, want ErrCacheInsideLibrary", err)
	}
	if _, err := os.Stat(nested); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected nested cache left files behind: %v", err)
	}
	if _, err := library.CacheDir(dir, nested); !errors.Is(err, library.ErrCacheInsideLibrary) {
		t.Fatalf("CacheDir nested err = %v", err)
	}
}

func TestSecondWriterIsLockedOut(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	writeBook(t, dir, "book.epub", epubtest.Book{Title: "Book"})
	first, err := library.Open(dir, library.WithCacheDir(cacheBase))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.Open(dir, library.WithCacheDir(cacheBase)); !errors.Is(err, library.ErrCacheLocked) {
		t.Fatalf("second writer err = %v, want ErrCacheLocked", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := library.Open(dir, library.WithCacheDir(cacheBase))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Close() }()
}

func TestScopedCacheResetPreservesOtherRootsAndBase(t *testing.T) {
	base := filepath.Join(t.TempDir(), "cache")
	rootA := t.TempDir()
	rootB := t.TempDir()
	writeBook(t, rootA, "a.epub", epubtest.Book{Title: "Root A"})
	writeBook(t, rootB, "b.epub", epubtest.Book{Title: "Root B"})
	t1 := time.Date(2024, 10, 1, 0, 0, 0, 0, time.UTC)
	clock := &testClock{t: t1}

	libA := openCached(t, rootA, base, clock)
	closeLib(t, libA)
	libB := openCached(t, rootB, base, clock)
	bUpdated := libB.CatalogUpdated()
	closeLib(t, libB)

	keep := filepath.Join(base, "keep.txt")
	if err := os.WriteFile(keep, []byte("user data"), 0600); err != nil {
		t.Fatal(err)
	}
	dirA, err := library.CacheDir(rootA, base)
	if err != nil {
		t.Fatal(err)
	}
	userNote := filepath.Join(dirA, "user-note.txt")
	if err := os.WriteFile(userNote, []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	dirB, err := library.CacheDir(rootB, base)
	if err != nil {
		t.Fatal(err)
	}

	if err := library.ResetCache(rootA, base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("ResetCache removed cache base contents: %v", err)
	}
	if _, err := os.Stat(userNote); err != nil {
		t.Fatalf("ResetCache removed an unknown file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dirA, "catalog.sqlite")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ResetCache left database: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dirB, "catalog.sqlite")); err != nil {
		t.Fatalf("ResetCache removed another root's cache: %v", err)
	}

	// A reset while the root is open is refused by the writer lock.
	openA := openCached(t, rootA, base, clock)
	_ = openA
	if err := library.ResetCache(rootA, base); !errors.Is(err, library.ErrCacheLocked) {
		t.Fatalf("reset while open err = %v, want ErrCacheLocked", err)
	}
	closeLib(t, openA)

	// Reset never follows a symlink placed at a managed cache name.
	external := filepath.Join(t.TempDir(), "target.txt")
	if err := os.WriteFile(external, []byte("external target"), 0600); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dirA, "catalog.sqlite")
	if err := os.Remove(dbPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, dbPath); err != nil {
		t.Fatal(err)
	}
	if err := library.ResetCache(rootA, base); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dbPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("symlink was not removed: %v", err)
	}
	if data, err := os.ReadFile(external); err != nil || string(data) != "external target" {
		t.Fatalf("reset followed symlink: data=%q err=%v", data, err)
	}

	t2 := t1.Add(time.Second)
	clock.set(t2)
	rebuilt := openCached(t, rootA, base, clock)
	if opens := rebuilt.SourceOpens(); opens != 1 {
		t.Fatalf("rebuilt after reset opens = %d, want 1", opens)
	}
	if !rebuilt.CatalogUpdated().Equal(t2) {
		t.Fatalf("rebuilt CatalogUpdated = %v, want %v", rebuilt.CatalogUpdated(), t2)
	}
	closeLib(t, rebuilt)

	warmB := openCached(t, rootB, base, clock)
	if opens := warmB.SourceOpens(); opens != 0 {
		t.Fatalf("root B cache was disturbed: opens = %d", opens)
	}
	if !warmB.CatalogUpdated().Equal(bUpdated) {
		t.Fatalf("root B CatalogUpdated = %v, want %v", warmB.CatalogUpdated(), bUpdated)
	}
}

func TestResetCacheErrorsOmitPaths(t *testing.T) {
	assertPathFree := func(t *testing.T, err error, paths ...string) {
		t.Helper()
		for _, path := range paths {
			if path != "" && strings.Contains(err.Error(), path) {
				t.Fatalf("error leaked path %q: %v", path, err)
			}
		}
	}

	t.Run("missing cache directory", func(t *testing.T) {
		root := t.TempDir()
		cacheBase := filepath.Join(t.TempDir(), "missing-cache")
		if err := library.ResetCache(root, cacheBase); err != nil {
			t.Fatalf("ResetCache with missing cache directory = %v, want nil", err)
		}
	})

	t.Run("missing library root", func(t *testing.T) {
		parent := t.TempDir()
		root := filepath.Join(parent, "missing-library")
		cacheBase := filepath.Join(t.TempDir(), "cache")
		err := library.ResetCache(root, cacheBase)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("error = %v, want os.ErrNotExist", err)
		}
		assertPathFree(t, err, parent, root, cacheBase)
	})

	t.Run("library root is not a directory", func(t *testing.T) {
		parent := t.TempDir()
		root := filepath.Join(parent, "root-file")
		if err := os.WriteFile(root, []byte("not a directory"), 0600); err != nil {
			t.Fatal(err)
		}
		cacheBase := filepath.Join(t.TempDir(), "cache")
		err := library.ResetCache(root, cacheBase)
		if err == nil || err.Error() != "library root is not a directory" {
			t.Fatalf("error = %v, want path-free root error", err)
		}
		assertPathFree(t, err, parent, root, cacheBase)
	})

	t.Run("cache base is not a directory", func(t *testing.T) {
		root := t.TempDir()
		parent := t.TempDir()
		cacheBase := filepath.Join(parent, "cache-file")
		if err := os.WriteFile(cacheBase, []byte("not a directory"), 0600); err != nil {
			t.Fatal(err)
		}
		err := library.ResetCache(root, cacheBase)
		if !errors.Is(err, syscall.ENOTDIR) {
			t.Fatalf("error = %v, want syscall.ENOTDIR", err)
		}
		assertPathFree(t, err, root, parent, cacheBase)
	})

	t.Run("permission denied", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root bypasses file permissions")
		}
		root := t.TempDir()
		parent := t.TempDir()
		cacheBase := filepath.Join(parent, "cache")
		if err := os.Mkdir(cacheBase, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(cacheBase, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(cacheBase, 0700) })

		err := library.ResetCache(root, cacheBase)
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("error = %v, want os.ErrPermission", err)
		}
		assertPathFree(t, err, root, parent, cacheBase)
	})
}

func TestFailedScanKeepsCommittedTimestamp(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "library")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t1 := time.Date(2024, 11, 1, 0, 0, 0, 0, time.UTC)
	clock := &testClock{t: t1}
	writeBook(t, dir, "book.epub", epubtest.Book{Title: "Stable Book"})
	lib := openCached(t, dir, cacheBase, clock)
	stableID := lib.List()[0].ID
	closeLib(t, lib)

	// Root unavailable: Open fails and the committed generation is untouched.
	moved := filepath.Join(parent, "moved")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	clock.set(t1.Add(100 * time.Millisecond))
	if failed, err := library.Open(dir, library.WithCacheDir(cacheBase), library.WithClock(clock.now)); err == nil {
		_ = failed.Close()
		t.Fatal("Open succeeded with a missing library root")
	}
	if err := os.Rename(moved, dir); err != nil {
		t.Fatal(err)
	}
	clock.set(t1.Add(200 * time.Millisecond))
	restored := openCached(t, dir, cacheBase, clock)
	if opens := restored.SourceOpens(); opens != 0 {
		t.Fatalf("restored warm opens = %d, want 0", opens)
	}
	if !restored.CatalogUpdated().Equal(t1) {
		t.Fatalf("CatalogUpdated after missing-root failure = %v, want %v", restored.CatalogUpdated(), t1)
	}
	if _, ok := restored.Get(stableID); !ok {
		t.Fatalf("cached ID %q lost after failed scan", stableID)
	}
	closeLib(t, restored)

	// Replacing the same path with a new empty directory is suspicious: the
	// root identity changed and a previously populated catalog must not vanish.
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	clock.set(t1.Add(300 * time.Millisecond))
	if failed, err := library.Open(dir, library.WithCacheDir(cacheBase), library.WithClock(clock.now)); err == nil {
		_ = failed.Close()
		t.Fatal("Open accepted a replaced empty root without confirmation")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, dir); err != nil {
		t.Fatal(err)
	}
	clock.set(t1.Add(400 * time.Millisecond))
	final := openCached(t, dir, cacheBase, clock)
	if opens := final.SourceOpens(); opens != 0 {
		t.Fatalf("final warm opens = %d, want 0", opens)
	}
	if !final.CatalogUpdated().Equal(t1) {
		t.Fatalf("CatalogUpdated after suspicious empty root = %v, want %v", final.CatalogUpdated(), t1)
	}
	if _, ok := final.Get(stableID); !ok {
		t.Fatalf("cached ID %q lost after suspicious empty root", stableID)
	}
}
