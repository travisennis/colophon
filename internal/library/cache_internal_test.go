package library

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	_ "modernc.org/sqlite"
)

func internalRichBook() epubtest.Book {
	return epubtest.Book{
		Titles: []epubtest.TitleSpec{
			{
				Text:     "Normalized Craft",
				Type:     "main",
				Language: "en",
				FileAs:   "Craft, Normalized",
				AlternateScripts: []epubtest.LocalizedText{
					{Text: "Alternate Craft", Language: "fr"},
				},
			},
			{Text: "A Subtitle", Type: "subtitle"},
		},
		CreatorSpecs: []epubtest.PersonSpec{
			{
				Name: "Émile Zola", Role: "aut", FileAs: "Zola, Émile",
				AlternateScripts: []epubtest.LocalizedText{{Text: "Alternate Name", Language: "fr"}},
			},
		},
		Contributors: []epubtest.PersonSpec{{Name: "Mira T.", Role: "trl"}},
		Identifiers: []epubtest.IdentifierSpec{
			{ID: "uid", Value: "urn:isbn:9780141439518", Scheme: "ISBN", Primary: true},
			{ID: "work-id", Value: "urn:work:normalized-1", Scheme: "work"},
		},
		Dates: []epubtest.DateSpec{
			{Text: "1895", Event: "publication"},
			{Text: "2020-05-06T07:08:09Z", Event: "modification"},
		},
		Publishers:      []string{"Acme Press"},
		Languages:       []string{"en", "fr"},
		Rights:          []string{"Public Domain"},
		Subjects:        []string{"Classics", "Fiction"},
		Description:     "A <b>normalized</b> description.",
		Series:          []epubtest.SeriesSpec{{Name: "Saga", Type: "series", Position: "2.5"}, {Name: "Complete Works", Type: "set"}},
		Covers:          []epubtest.CoverSpec{{ID: "cover-img", Path: "images/cover.jpg", MediaType: "image/jpeg"}},
		PackageModified: "2020-01-02T03:04:05Z",
	}
}

func writeInternalBook(t *testing.T, dir, name string, book epubtest.Book) []byte {
	t.Helper()
	data, err := epubtest.Build(book)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	return data
}

func openTestDB(t *testing.T, dir, cacheBase string) *sql.DB {
	t.Helper()
	cacheDir, err := CacheDir(dir, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(cacheDir, cacheDatabaseName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func queryCount(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var count int
	if err := db.QueryRow(query, args...).Scan(&count); err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	return count
}

func queryTime(t *testing.T, db *sql.DB, query string, args ...any) time.Time {
	t.Helper()
	var sec, nsec int64
	if err := db.QueryRow(query, args...).Scan(&sec, &nsec); err != nil {
		t.Fatalf("query %q: %v", query, err)
	}
	return time.Unix(sec, nsec).UTC()
}

func TestCacheStoresNormalizedTablesAndTransactionalGenerations(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t1 := time.Date(2024, 12, 1, 0, 0, 0, 0, time.UTC)
	now := t1
	writeInternalBook(t, dir, "craft.epub", internalRichBook())

	lib, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	if opens := lib.SourceOpens(); opens != 1 {
		t.Fatalf("cold opens = %d, want 1", opens)
	}
	if err := lib.Close(); err != nil {
		t.Fatal(err)
	}

	db := openTestDB(t, dir, cacheBase)
	var userVersion int
	if err := db.QueryRow("PRAGMA user_version").Scan(&userVersion); err != nil {
		t.Fatal(err)
	}
	if userVersion != cacheSchemaVersion {
		t.Fatalf("user_version = %d, want %d", userVersion, cacheSchemaVersion)
	}
	for key, want := range map[string]string{
		"schema_version":    fmt.Sprint(cacheSchemaVersion),
		"extractor_version": fmt.Sprint(extractorVersion),
	} {
		var value string
		if err := db.QueryRow("SELECT meta_value FROM cache_meta WHERE meta_key = ?", key).Scan(&value); err != nil {
			t.Fatal(err)
		}
		if value != want {
			t.Fatalf("cache_meta %s = %q, want %q", key, value, want)
		}
	}

	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		t.Fatal(err)
	}
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables[name] = true
	}
	_ = rows.Close()
	for _, want := range []string{
		"cache_meta", "generations", "catalog_state", "editions", "sources",
		"titles", "title_alternate_scripts", "people", "person_alternate_names",
		"dates", "publication_dates", "identifiers", "series", "covers",
		"creators", "contributors", "work_references", "publishers", "languages",
		"rights", "subjects", "descriptions", "warnings", "search_lists",
	} {
		if !tables[want] {
			t.Errorf("missing normalized table %q", want)
		}
	}

	if got := queryCount(t, db, "SELECT count(*) FROM generations"); got != 1 {
		t.Fatalf("generations = %d, want 1", got)
	}
	if got := queryCount(t, db, "SELECT count(*) FROM catalog_state"); got != 1 {
		t.Fatalf("catalog_state rows = %d", got)
	}
	if got := queryTime(t, db, "SELECT catalog_updated_sec, catalog_updated_nsec FROM generations"); !got.Equal(t1) {
		t.Fatalf("catalog_updated = %v, want %v", got, t1)
	}
	for table, want := range map[string]int{
		"editions": 1, "sources": 1, "titles": 2, "title_alternate_scripts": 1,
		"people": 2, "person_alternate_names": 1, "dates": 2, "publication_dates": 1,
		"identifiers": 2, "series": 2, "covers": 1, "creators": 1, "contributors": 1,
		"publishers": 1, "languages": 2, "rights": 1, "subjects": 2, "descriptions": 1,
	} {
		if got := queryCount(t, db, "SELECT count(*) FROM "+table); got != want {
			t.Errorf("%s rows = %d, want %d", table, got, want)
		}
	}
	if got := queryCount(t, db, "SELECT count(*) FROM search_lists"); got == 0 {
		t.Fatal("search_lists has no normalized rows")
	}
	_ = db.Close()

	// An unchanged warm start must not write another generation.
	now = t1.Add(time.Hour)
	warm, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	if opens := warm.SourceOpens(); opens != 0 {
		t.Fatalf("warm opens = %d, want 0", opens)
	}
	_ = warm.Close()

	db = openTestDB(t, dir, cacheBase)
	if got := queryCount(t, db, "SELECT count(*) FROM generations"); got != 1 {
		t.Fatalf("unchanged warm start wrote generations = %d", got)
	}
	_ = db.Close()

	// Replacing the book commits generation 2 atomically and prunes generation 1.
	now = t1.Add(2 * time.Hour)
	writeInternalBook(t, dir, "craft.epub", epubtest.Book{Title: "Changed Craft", Creators: []string{"Writer"}})
	changed, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	if opens := changed.SourceOpens(); opens != 1 {
		t.Fatalf("replacement opens = %d, want 1", opens)
	}
	_ = changed.Close()

	db = openTestDB(t, dir, cacheBase)
	if got := queryCount(t, db, "SELECT count(*) FROM generations"); got != 1 {
		t.Fatalf("generations after replacement = %d, want 1", got)
	}
	var generation int64
	if err := db.QueryRow("SELECT generation FROM catalog_state WHERE singleton = 1").Scan(&generation); err != nil {
		t.Fatal(err)
	}
	if generation != 2 {
		t.Fatalf("current generation = %d, want 2", generation)
	}
	if got := queryTime(t, db, "SELECT catalog_updated_sec, catalog_updated_nsec FROM generations WHERE generation = ?", generation); !got.Equal(now) {
		t.Fatalf("replacement catalog_updated = %v, want %v", got, now)
	}
	for _, table := range []string{"editions", "sources", "titles", "people", "dates", "identifiers", "series", "covers", "creators", "subjects", "search_lists"} {
		if got := queryCount(t, db, "SELECT count(*) FROM "+table+" WHERE generation <> ?", generation); got != 0 {
			t.Errorf("%s retained %d rows from an old generation", table, got)
		}
	}
}

func TestCacheMissingManagedTableRebuilds(t *testing.T) {
	for _, table := range managedCacheTables {
		t.Run(table, func(t *testing.T) {
			dir := t.TempDir()
			cacheBase := filepath.Join(t.TempDir(), "cache")
			t1 := time.Date(2024, 12, 5, 0, 0, 0, 0, time.UTC)
			now := t1
			writeInternalBook(t, dir, "book.epub", epubtest.Book{Title: "Recovered"})

			first, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
			if err != nil {
				t.Fatal(err)
			}
			if err := first.Close(); err != nil {
				t.Fatal(err)
			}

			db := openTestDB(t, dir, cacheBase)
			if _, err := db.Exec(fmt.Sprintf("DROP TABLE %q", table)); err != nil {
				t.Fatalf("drop %s: %v", table, err)
			}
			var userVersion int
			if err := db.QueryRow("PRAGMA user_version").Scan(&userVersion); err != nil {
				t.Fatal(err)
			}
			if userVersion != cacheSchemaVersion {
				t.Fatalf("user_version after dropping %s = %d, want %d", table, userVersion, cacheSchemaVersion)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}

			now = t1.Add(100 * time.Millisecond)
			rebuilt, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
			if err != nil {
				t.Fatalf("open after dropping %s: %v", table, err)
			}
			if opens := rebuilt.SourceOpens(); opens != 1 {
				t.Fatalf("rebuilt source opens = %d, want 1", opens)
			}
			if !rebuilt.CatalogUpdated().Equal(now) {
				t.Fatalf("rebuilt CatalogUpdated = %v, want %v", rebuilt.CatalogUpdated(), now)
			}
			books := rebuilt.List()
			if len(books) != 1 || books[0].Title != "Recovered" || books[0].ID == "" {
				t.Fatalf("books after rebuild = %+v", books)
			}
			if src, err := rebuilt.OpenSource(books[0].ID); err != nil {
				t.Fatalf("OpenSource after rebuild: %v", err)
			} else if err := src.Close(); err != nil {
				t.Fatal(err)
			}
			if err := rebuilt.Close(); err != nil {
				t.Fatal(err)
			}

			warm, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
			if err != nil {
				t.Fatal(err)
			}
			if opens := warm.SourceOpens(); opens != 0 {
				t.Fatalf("warm source opens after rebuild = %d, want 0", opens)
			}
			if !warm.CatalogUpdated().Equal(now) {
				t.Fatalf("warm CatalogUpdated = %v, want %v", warm.CatalogUpdated(), now)
			}
			if err := warm.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCacheRejectsDuplicatePublicIDsBeforePublishing(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t1 := time.Date(2024, 12, 2, 0, 0, 0, 0, time.UTC)
	now := t1

	initial, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	if err := initial.Close(); err != nil {
		t.Fatal(err)
	}

	writeInternalBook(t, dir, "a.epub", epubtest.Book{Title: "A"})
	writeInternalBook(t, dir, "b.epub", epubtest.Book{Title: "B"})
	now = t1.Add(100 * time.Millisecond)
	_, err = Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }),
		withFreshEditionID(func([32]byte, string, map[string]bool) string {
			return "urn:colophon:edition:forced-duplicate"
		}))
	if err == nil {
		t.Fatal("Open succeeded with duplicate public IDs")
	}
	if !strings.Contains(err.Error(), "duplicate edition identifier") {
		t.Fatalf("duplicate error = %v", err)
	}

	db := openTestDB(t, dir, cacheBase)
	if got := queryCount(t, db, "SELECT count(*) FROM generations"); got != 1 {
		t.Fatalf("rejected generation count = %d, want 1", got)
	}
	if got := queryTime(t, db, "SELECT catalog_updated_sec, catalog_updated_nsec FROM generations"); !got.Equal(t1) {
		t.Fatalf("rejected generation advanced timestamp to %v, want %v", got, t1)
	}
	if got := queryCount(t, db, "SELECT count(*) FROM editions"); got != 0 {
		t.Fatalf("rejected generation published %d editions", got)
	}
	_ = db.Close()

	// Removing the new files leaves the previously committed empty catalog and
	// its timestamp intact even though the failed scan happened at a later time.
	if err := os.Remove(filepath.Join(dir, "a.epub")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "b.epub")); err != nil {
		t.Fatal(err)
	}
	now = t1.Add(200 * time.Millisecond)
	after, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = after.Close() }()
	if opens := after.SourceOpens(); opens != 0 {
		t.Fatalf("after failed scan opens = %d, want 0", opens)
	}
	if !after.CatalogUpdated().Equal(t1) {
		t.Fatalf("CatalogUpdated after failed scan = %v, want %v", after.CatalogUpdated(), t1)
	}
	if books := after.List(); len(books) != 0 {
		t.Fatalf("books after failed scan = %+v", books)
	}
}

func TestCacheVersionMismatchRebuilds(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t1 := time.Date(2024, 12, 3, 0, 0, 0, 0, time.UTC)
	now := t1
	writeInternalBook(t, dir, "book.epub", epubtest.Book{Title: "Versioned"})

	first, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	_ = first.Close()

	db := openTestDB(t, dir, cacheBase)
	if _, err := db.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	now = t1.Add(100 * time.Millisecond)
	second, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatalf("open after schema mismatch: %v", err)
	}
	if opens := second.SourceOpens(); opens != 1 {
		t.Fatalf("schema rebuild opens = %d, want 1", opens)
	}
	if !second.CatalogUpdated().Equal(now) {
		t.Fatalf("schema rebuild CatalogUpdated = %v, want %v", second.CatalogUpdated(), now)
	}
	if books := second.List(); len(books) != 1 || books[0].Title != "Versioned" {
		t.Fatalf("books after schema rebuild = %+v", books)
	}
	_ = second.Close()

	db = openTestDB(t, dir, cacheBase)
	var userVersion int
	if err := db.QueryRow("PRAGMA user_version").Scan(&userVersion); err != nil {
		t.Fatal(err)
	}
	if userVersion != cacheSchemaVersion {
		t.Fatalf("rebuilt user_version = %d", userVersion)
	}
	if _, err := db.Exec("UPDATE cache_meta SET meta_value = '999' WHERE meta_key = 'extractor_version'"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	now = t1.Add(200 * time.Millisecond)
	third, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatalf("open after extractor mismatch: %v", err)
	}
	if opens := third.SourceOpens(); opens != 1 {
		t.Fatalf("extractor rebuild opens = %d, want 1", opens)
	}
	if !third.CatalogUpdated().Equal(now) {
		t.Fatalf("extractor rebuild CatalogUpdated = %v, want %v", third.CatalogUpdated(), now)
	}
	_ = third.Close()

	db = openTestDB(t, dir, cacheBase)
	var extractor string
	if err := db.QueryRow("SELECT meta_value FROM cache_meta WHERE meta_key = 'extractor_version'").Scan(&extractor); err != nil {
		t.Fatal(err)
	}
	if extractor != fmt.Sprint(extractorVersion) {
		t.Fatalf("rebuilt extractor_version = %q", extractor)
	}
}

func TestGenerationCommitRollbackPreservesCurrent(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	t1 := time.Date(2024, 12, 4, 0, 0, 0, 0, time.UTC)
	now := t1
	initial, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	if err := initial.Close(); err != nil {
		t.Fatal(err)
	}

	paths, err := resolveCachePaths(dir, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	store, err := openCacheStore(paths.dir)
	if err != nil {
		t.Fatal(err)
	}
	t2 := t1.Add(time.Hour)
	makeEntry := func(name string) entry {
		pub := Publication{
			ID: "urn:colophon:edition:forced-rollback", Title: "Rollback", Filename: name,
			MediaType: EPUBMediaType, Modified: t2, Added: t2, Updated: t2,
		}
		return entry{
			pub:    pub,
			source: sourceRef{name: name, size: 1, modTime: t2, digest: [32]byte{1}},
		}
	}
	_, err = store.commitGeneration(generationData{
		catalogUpdated: t2,
		committed:      t2,
		rootIdentity:   fileIdentityValue{Device: 1, Inode: 1, Known: true},
		entries:        []entry{makeEntry("a.epub"), makeEntry("b.epub")},
	})
	if err == nil {
		t.Fatal("commit succeeded despite a duplicate primary key")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	db := openTestDB(t, dir, cacheBase)
	if got := queryCount(t, db, "SELECT count(*) FROM generations"); got != 1 {
		t.Fatalf("rolled-back transaction left %d generations", got)
	}
	if got := queryCount(t, db, "SELECT count(*) FROM editions"); got != 0 {
		t.Fatalf("rolled-back transaction left %d editions", got)
	}
	if got := queryTime(t, db, "SELECT catalog_updated_sec, catalog_updated_nsec FROM generations"); !got.Equal(t1) {
		t.Fatalf("rolled-back transaction changed timestamp to %v, want %v", got, t1)
	}
	_ = db.Close()

	now = t1.Add(2 * time.Hour)
	after, err := Open(dir, WithCacheDir(cacheBase), WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = after.Close() }()
	if !after.CatalogUpdated().Equal(t1) {
		t.Fatalf("CatalogUpdated after rollback = %v, want %v", after.CatalogUpdated(), t1)
	}
}

func TestSecNsecTimeRoundTrip(t *testing.T) {
	for _, want := range []time.Time{
		time.Time{},
		time.Date(1601, 1, 2, 3, 4, 5, 123456789, time.UTC),
		time.Date(2500, 2, 3, 4, 5, 6, 987654321, time.UTC),
		time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.FixedZone("offset", -5*60*60)),
	} {
		sec, nsec := timeToSecNsec(want)
		if got := secNsecToTime(sec, nsec); !got.Equal(want) {
			t.Fatalf("round trip for %v = %v", want, got)
		}
	}
}

func TestOutOfRangeTimestampsRoundTripThroughCache(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	paths, err := resolveCachePaths(dir, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	if err := prepareCacheDir(paths); err != nil {
		t.Fatal(err)
	}
	store, err := openCacheStore(paths.dir)
	if err != nil {
		t.Fatal(err)
	}
	low := time.Date(1601, 1, 2, 3, 4, 5, 123456789, time.UTC)
	high := time.Date(2500, 2, 3, 4, 5, 6, 987654321, time.UTC)
	pub := Publication{
		ID: "urn:colophon:edition:out-of-range", Filename: "book.epub", Title: "Out of Range",
		TitleSort: "out of range", MediaType: EPUBMediaType, Size: 42,
		Modified: low, Added: high, Updated: low,
	}
	src := sourceRef{
		name: "book.epub", identity: fileIdentityValue{Device: 1, Inode: 2, Known: true}, size: 42,
		modTime: low, changeTime: high, changeKnown: true, digest: [32]byte{7},
	}
	generation, err := store.commitGeneration(generationData{
		catalogUpdated: high, committed: low,
		rootIdentity: fileIdentityValue{Device: 3, Inode: 4, Known: true},
		entries:      []entry{{pub: pub, source: src}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = openCacheStore(paths.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	got, err := store.loadCurrent()
	if err != nil {
		t.Fatal(err)
	}
	if got.number != generation || !got.catalogUpdated.Equal(high) || !got.committed.Equal(low) {
		t.Fatalf("generation timestamps = %v/%v, want %v/%v", got.catalogUpdated, got.committed, high, low)
	}
	if len(got.editions) != 1 {
		t.Fatalf("editions = %d, want 1", len(got.editions))
	}
	ed := got.editions[0]
	if !ed.pub.Modified.Equal(low) || !ed.pub.Added.Equal(high) || !ed.pub.Updated.Equal(low) {
		t.Fatalf("edition timestamps = %v/%v/%v, want %v/%v/%v", ed.pub.Modified, ed.pub.Added, ed.pub.Updated, low, high, low)
	}
	if !ed.source.modTime.Equal(low) || !ed.source.changeTime.Equal(high) || !ed.source.changeKnown {
		t.Fatalf("source timestamps = %v/%v known=%v, want %v/%v known=true", ed.source.modTime, ed.source.changeTime, ed.source.changeKnown, low, high)
	}
}

func TestResolveCachePathsUsesResolvedRootKey(t *testing.T) {
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "root-link")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	cacheBase := filepath.Join(t.TempDir(), "cache")

	resolved, err := resolveCachePaths(root, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	viaAlias, err := resolveCachePaths(alias, cacheBase)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.root != viaAlias.root || resolved.dir != viaAlias.dir {
		t.Fatalf("alias paths = %+v, want %+v", viaAlias, resolved)
	}
	if want := filepath.Join(resolved.base, hashRoot(resolved.root)); resolved.dir != want {
		t.Fatalf("cache dir = %q, want hash of resolved root %q", resolved.dir, want)
	}
	if got, want := rootKey(alias), hashRoot(resolved.root); got != want {
		t.Fatalf("rootKey(alias) = %q, want %q", got, want)
	}
	if hashRoot(alias) == hashRoot(resolved.root) {
		t.Fatal("hashRoot unexpectedly resolved the alias path")
	}
}

func TestPathCaseResolutionErrorsOmitPaths(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses file permissions")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	child := filepath.Join(locked, "child")
	if err := os.Mkdir(locked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0111); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0700) })
	cacheBase := filepath.Join(t.TempDir(), "cache")

	for name, call := range map[string]func() error{
		"canonicalPathCase": func() error {
			_, err := canonicalPathCase(child)
			return err
		},
		"resolveExistingPath": func() error {
			_, err := resolveExistingPath(child)
			return err
		},
		"resolvePath": func() error {
			_, err := resolvePath(child)
			return err
		},
		"resolveCachePaths": func() error {
			_, err := resolveCachePaths(child, cacheBase)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := call()
			if !errors.Is(err, os.ErrPermission) {
				t.Fatalf("error = %v, want os.ErrPermission", err)
			}
			for _, leak := range []string{dir, locked, child, cacheBase} {
				if strings.Contains(err.Error(), leak) {
					t.Fatalf("error leaked path %q: %v", leak, err)
				}
			}
		})
	}
}

func TestPathComponentNotFoundErrorOmitsPaths(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(t.TempDir(), "other")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(other, "existing")
	if err := os.WriteFile(existing, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}

	_, err := actualPathComponent(dir, "missing-component", existing)
	if !errors.Is(err, errPathComponentNotFound) {
		t.Fatalf("error = %v, want errPathComponentNotFound", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("error = %v, want os.ErrNotExist", err)
	}
	for _, leak := range []string{dir, other, existing, "missing-component", "existing"} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("error leaked path %q: %v", leak, err)
		}
	}
}
