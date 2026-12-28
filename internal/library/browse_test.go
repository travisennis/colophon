package library_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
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
		if want == 2 {
			if err != nil || filtered.Total != 1 || filtered.GroupName != "Café" || len(filtered.Books) != 1 || filtered.Books[0].Title != "Zulu" {
				t.Fatalf("matching filtered group %+v %v", filtered, err)
			}
		} else {
			if err != nil || filtered.Total != 0 || filtered.GroupName != "" || len(filtered.Books) != 0 {
				t.Fatalf("empty filtered group %+v %v", filtered, err)
			}
		}
	}
	if _, err := lib.Browse(library.Query{Shelf: library.Subjects, GroupID: "missing", Text: "Zulu", Page: 1, Limit: 10}); !errors.Is(err, library.ErrNotFound) {
		t.Fatalf("missing group with text query err = %v", err)
	}
}

func TestBrowseGroupsCanonicalizeNames(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "a.epub", epubtest.Book{Title: "Alpha", Subjects: []string{"Caf\u00e9"}})
	writeBook(t, dir, "b.epub", epubtest.Book{Title: "Beta", Subjects: []string{"Cafe\u0301"}})
	writeBook(t, dir, "c.epub", epubtest.Book{Title: "Gamma", Subjects: []string{"Cafe"}})
	lib := openLibrary(t, dir)
	accented := library.GroupID(library.Subjects, "Caf\u00e9")
	if accented != library.GroupID(library.Subjects, "Cafe\u0301") {
		t.Fatal("NFC and NFD names have different group IDs")
	}
	if accented != library.GroupID(library.Subjects, "  CAFE\u0301  ") {
		t.Fatal("case-folded NFD name has a different group ID")
	}
	unaccented := library.GroupID(library.Subjects, "Cafe")
	if accented == unaccented {
		t.Fatal("accented and unaccented names share a group ID")
	}

	page, err := lib.Browse(library.Query{Shelf: library.Subjects, Page: 1, Limit: 10})
	if err != nil || len(page.Groups) != 2 {
		t.Fatalf("groups = %+v, err = %v", page.Groups, err)
	}
	counts := map[string]int{}
	for _, g := range page.Groups {
		counts[g.ID] = g.Count
	}
	if counts[accented] != 2 || counts[unaccented] != 1 {
		t.Fatalf("group counts = %v, want accented=2 unaccented=1", counts)
	}

	filtered, err := lib.Browse(library.Query{Shelf: library.Subjects, GroupID: accented, Page: 1, Limit: 10})
	if err != nil || filtered.Total != 2 || len(filtered.Books) != 2 {
		t.Fatalf("filtered group = %+v, err = %v", filtered, err)
	}
	for _, book := range filtered.Books {
		if book.Title != "Alpha" && book.Title != "Beta" {
			t.Fatalf("unexpected accented group book %q", book.Title)
		}
	}
}

func TestYearGroupsSortNumerically(t *testing.T) {
	dir, cache, data := t.TempDir(), t.TempDir(), t.TempDir()
	for _, year := range []string{"890", "1000", "2000"} {
		writeBook(t, dir, "year-"+year+".epub", epubtest.Book{Title: "Year " + year})
	}
	table := "filename,kind,genre,form,word_count,length_class,pages_est,pages_print,first_publish_year,series,series_index,ol_work_key,source\n" +
		"year-890.epub,,,,,,,,890,,,,\n" +
		"year-1000.epub,,,,,,,,1000,,,,\n" +
		"year-2000.epub,,,,,,,,2000,,,,\n"
	if err := os.WriteFile(filepath.Join(data, "library.csv"), []byte(table), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(data, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"libraryCSV":"library.csv"}`), 0600); err != nil {
		t.Fatal(err)
	}
	lib := openLibraryWithCache(t, dir, cache, library.WithConfigFile(cfg))
	page, err := lib.Browse(library.Query{Shelf: library.Years, Page: 1, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(page.Groups))
	for i, group := range page.Groups {
		names[i] = group.Name
	}
	if want := []string{"890", "1000", "2000"}; !slices.Equal(names, want) {
		t.Fatalf("year groups = %q, want %q", names, want)
	}
	reversed, err := lib.Browse(library.Query{Shelf: library.Years, Page: 1, Limit: 10, Reverse: true})
	if err != nil {
		t.Fatal(err)
	}
	names = names[:0]
	for _, group := range reversed.Groups {
		names = append(names, group.Name)
	}
	if want := []string{"2000", "1000", "890"}; !slices.Equal(names, want) {
		t.Fatalf("reversed year groups = %q, want %q", names, want)
	}
}

func TestUnifiedSortKeys(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "title-p.epub", epubtest.Book{
		Title: "Ṕ", Creators: []string{"Q"}, Subjects: []string{"Ṕ"},
		Series: []epubtest.SeriesSpec{{Name: "Ṕ", Type: "series", Position: "1"}},
	})
	writeBook(t, dir, "title-q.epub", epubtest.Book{
		Title: "Q", Creators: []string{"Ṕ"}, Subjects: []string{"Q"},
		Series: []epubtest.SeriesSpec{{Name: "Q", Type: "series", Position: "1"}},
	})
	lib := openLibrary(t, dir)
	books := lib.List()
	if len(books) != 2 || books[0].Title != "Ṕ" || books[0].TitleSort != "p" || books[1].TitleSort != "q" {
		t.Fatalf("title sort = %+v", books)
	}

	byFilename := map[string]library.Publication{}
	for _, book := range books {
		byFilename[book.Filename] = book
	}
	if byFilename["title-p.epub"].TitleSort != "p" || byFilename["title-q.epub"].TitleSort != "q" {
		t.Fatalf("title sort keys = %q, %q", byFilename["title-p.epub"].TitleSort, byFilename["title-q.epub"].TitleSort)
	}

	byAuthor, err := lib.Browse(library.Query{Shelf: library.Books, Sort: "author", Page: 1, Limit: 10})
	if err != nil || len(byAuthor.Books) != 2 || byAuthor.Books[0].Filename != "title-q.epub" {
		t.Fatalf("author sort = %+v, err = %v", byAuthor.Books, err)
	}

	for _, shelf := range []library.Shelf{library.Authors, library.Subjects, library.Series} {
		page, err := lib.Browse(library.Query{Shelf: shelf, Page: 1, Limit: 10})
		if err != nil || len(page.Groups) != 2 || page.Groups[0].Name != "Ṕ" {
			t.Fatalf("%s group sort = %+v, err = %v", shelf, page.Groups, err)
		}
	}
}

func publishedTitles(t *testing.T, lib *library.Library, reverse bool) []string {
	t.Helper()
	page, err := lib.Browse(library.Query{Shelf: library.Books, Sort: "published", Page: 1, Limit: library.MaxLimit, Reverse: reverse})
	if err != nil {
		t.Fatalf("browse published reverse=%v: %v", reverse, err)
	}
	titles := make([]string, len(page.Books))
	for i, book := range page.Books {
		titles[i] = book.Title
	}
	return titles
}

func checkPublishedOrder(t *testing.T, lib *library.Library, forward []string) {
	t.Helper()
	if got := publishedTitles(t, lib, false); !slices.Equal(got, forward) {
		t.Fatalf("published order = %q, want %q", got, forward)
	}
	reverse := append([]string(nil), forward[:len(forward)-1]...)
	slices.Reverse(reverse)
	reverse = append(reverse, forward[len(forward)-1])
	if got := publishedTitles(t, lib, true); !slices.Equal(got, reverse) {
		t.Fatalf("reversed published order = %q, want %q", got, reverse)
	}
}

func TestPublishedSortOrdersChronologically(t *testing.T) {
	dir := t.TempDir()
	tests := []struct{ title, date string }{
		{"Year 2018", "2018"},
		{"Year 2019", "2019"},
		{"Month 2019", "2019-06"},
		{"Day 2019", "2019-06-15"},
		{"Day End", "2019-12-31"},
		{"Offset Plus14", "2020-01-01T00:00:00+14:00"},
		{"Late UTC", "2019-12-31T23:00:00Z"},
		{"Fraction Zero", "2020-01-01T00:00:00Z"},
		{"Fraction Low", "2020-01-01T00:00:00.05Z"},
		{"Fraction High", "2020-01-01T00:00:00.9Z"},
		{"Missing", ""},
	}
	want := make([]string, len(tests))
	for i, tc := range tests {
		want[i] = tc.title
		book := epubtest.Book{Title: tc.title}
		if tc.date != "" {
			book.Dates = []epubtest.DateSpec{{Text: tc.date}}
		}
		writeBook(t, dir, tc.title+".epub", book)
	}
	checkPublishedOrder(t, openLibrary(t, dir), want)
}

func TestPublishedSortInterleavesClassificationYears(t *testing.T) {
	dir, cache, data := t.TempDir(), t.TempDir(), t.TempDir()
	writeBook(t, dir, "class-0999.epub", epubtest.Book{Title: "Classified 0999", Dates: []epubtest.DateSpec{{Text: "2024"}}})
	writeBook(t, dir, "unclass-1000.epub", epubtest.Book{Title: "Unclassified 1000", Dates: []epubtest.DateSpec{{Text: "1000-05"}}})
	writeBook(t, dir, "class-2019.epub", epubtest.Book{Title: "Classified 2019", Dates: []epubtest.DateSpec{{Text: "2022-12-31"}}})
	writeBook(t, dir, "unclass-2020.epub", epubtest.Book{Title: "Unclassified 2020", Dates: []epubtest.DateSpec{{Text: "2020-06-15"}}})
	writeBook(t, dir, "class-2021.epub", epubtest.Book{Title: "Classified 2021", Dates: []epubtest.DateSpec{{Text: "2000-01-01"}}})
	writeBook(t, dir, "undated.epub", epubtest.Book{Title: "Undated"})
	cfg := filepath.Join(data, "config.json")
	if err := os.WriteFile(cfg, []byte(`{"libraryCSV":"library.csv"}`), 0600); err != nil {
		t.Fatal(err)
	}
	table := "filename,kind,genre,form,word_count,length_class,pages_est,pages_print,first_publish_year,series,series_index,ol_work_key,source\n" +
		"class-0999.epub,,,,,,,,999,,,,\n" +
		"class-2019.epub,,,,,,,,2019,,,,\n" +
		"class-2021.epub,,,,,,,,2021,,,,\n"
	if err := os.WriteFile(filepath.Join(data, "library.csv"), []byte(table), 0600); err != nil {
		t.Fatal(err)
	}
	lib := openLibraryWithCache(t, dir, cache, library.WithConfigFile(cfg))
	checkPublishedOrder(t, lib, []string{
		"Classified 0999",
		"Unclassified 1000",
		"Classified 2019",
		"Unclassified 2020",
		"Classified 2021",
		"Undated",
	})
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
