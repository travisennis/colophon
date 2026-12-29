package library_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/library"
)

func TestSearchInputsIncludeTitleVariantsRolesAndIdentifiers(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "unrelated-shelf-173.epub", epubtest.Book{
		Titles: []epubtest.TitleSpec{
			{
				Text:     "Pride & Prejudice",
				Type:     "main",
				Language: "en",
				FileAs:   "Pride and Prejudice",
				AlternateScripts: []epubtest.LocalizedText{
					{Text: "Cœur de Lion", Language: "fr"},
				},
			},
			{Text: "A Novel", Type: "subtitle"},
		},
		CreatorSpecs: []epubtest.PersonSpec{{Name: "Émile Zola", Role: "aut"}},
		Contributors: []epubtest.PersonSpec{{Name: "Mira T.", Role: "trl"}},
		Identifiers: []epubtest.IdentifierSpec{
			{ID: "uid", Value: "978-0-14-143951-8", Scheme: "ISBN", Primary: true},
		},
		Subjects: []string{"Classics"},
		Series:   []epubtest.SeriesSpec{{Name: "Saga", Type: "series", Position: "2.5"}},
	})
	lib := openLibrary(t, dir)
	books := lib.List()
	if len(books) != 1 {
		t.Fatalf("books = %d", len(books))
	}
	book := books[0]
	if len(book.Warnings) != 0 || len(lib.Warnings()) != 0 {
		t.Fatalf("warnings = %v / %v", book.Warnings, lib.Warnings())
	}
	if book.Title != "Pride & Prejudice: A Novel" || book.TitleFallback {
		t.Fatalf("display title = %q fallback = %v", book.Title, book.TitleFallback)
	}
	if book.TitleSort != "pride and prejudice" {
		t.Fatalf("title sort = %q", book.TitleSort)
	}
	if len(book.Creators) != 1 || book.Creators[0] != "Émile Zola" {
		t.Fatalf("creators = %v", book.Creators)
	}
	if len(book.Contributors) != 1 || book.Contributors[0] != "Mira T." {
		t.Fatalf("contributors = %v", book.Contributors)
	}
	if len(book.People) != 2 || book.People[1].Kind != "contributor" || book.People[1].Role != "trl" {
		t.Fatalf("people = %+v", book.People)
	}

	search := book.Search
	for _, want := range []string{"pride & prejudice", "a novel", "pride and prejudice", "coeur de lion"} {
		if !containsString(search.Titles, want) {
			t.Errorf("search titles %q missing %q", search.Titles, want)
		}
	}
	for _, want := range []string{"emile zola", "mira t."} {
		if !containsString(search.People, want) {
			t.Errorf("search people %q missing %q", search.People, want)
		}
	}
	if !containsString(search.Series, "saga") {
		t.Errorf("search series = %q", search.Series)
	}
	for _, want := range []string{"978-0-14-143951-8", "9780141439518"} {
		if !containsString(search.Identifiers, want) {
			t.Errorf("search identifiers %q missing %q", search.Identifiers, want)
		}
	}
	if !containsString(search.Subjects, "classics") {
		t.Errorf("search subjects = %q", search.Subjects)
	}
	if search.Filename != "unrelated-shelf-173.epub" {
		t.Errorf("search filename = %q", search.Filename)
	}
	for _, want := range []string{
		"pride & prejudice",
		"a novel",
		"emile zola",
		"mira t.",
		"saga",
		"9780141439518",
		"classics",
		"unrelated-shelf-173.epub",
	} {
		if !strings.Contains(search.Text, want) {
			t.Errorf("search text missing %q:\n%s", want, search.Text)
		}
	}

	// Returned publications are deep copies.
	book.Search.Titles[0] = "mutated"
	book.Titles[0].AlternateScripts[0].Text = "mutated"
	book.Search.Text = "mutated"
	again := lib.List()[0]
	if again.Search.Titles[0] == "mutated" || again.Titles[0].AlternateScripts[0].Text == "mutated" || again.Search.Text == "mutated" {
		t.Fatal("library snapshot was mutated through returned copy")
	}
}

func TestNormalizeText(t *testing.T) {
	tests := map[string]string{
		"Émile Zola":            "emile zola",
		"Brontë":                "bronte",
		"Müller":                "muller",
		"Æsop":                  "aesop",
		"Œuvre":                 "oeuvre",
		"Straße":                "strasse",
		"STRAẞE":                "strasse",
		"STRASSE":               "strasse",
		"Ångström":              "angstrom",
		"E\u0301":               "e",
		"Ṕ":                     "p",
		"P\u0301":               "p",
		"Café":                  "cafe",
		"Cafe\u0301":            "cafe",
		"Việt Nam":              "viet nam",
		"Vie\u0323\u0302t Nam":  "viet nam",
		"ΟΔΟΣ":                  "οδοσ",
		"οδος":                  "οδοσ",
		"ﬁre":                   "fire",
		"ＦＯＯ":                   "foo",
		"  Multiple   Spaces\n": "multiple spaces",
		"ſong":                  "song",
		"Ƿord":                  "word",
		"Ƶebra":                 "zebra",
		"Ɓook":                  "book",
		"Ƈat":                   "cat",
		"Ƙing":                  "king",
		"ŉ":                     "n",
		"Ŀ":                     "l",
		"Ǯ":                     "z",
		"ƕ":                     "h",
		"Pride & Prejudice":     "pride & prejudice",
	}
	for input, want := range tests {
		if got := library.NormalizeText(input); got != want {
			t.Errorf("NormalizeText(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNormalizeTextRestoresExtendedLatinFoldMappings(t *testing.T) {
	// Every entry from the v0.0.2 accentFold table must retain its folded
	// result alongside the newer NFKD path.
	legacy := map[string]string{
		"a":  "ÀÁÂÃÄÅàáâãäåĀāĂăĄąǍǎǞǟǠǡǺǻȀȁȂȃ",
		"ae": "ÆæǢǣǼǽ",
		"b":  "ƁƀƂƃ",
		"c":  "ÇçĆćĈĉĊċČčƇƈ",
		"d":  "ÐðĎďĐđƉƊƋƌ",
		"dz": "Ǳǲǳ",
		"e":  "ÈÉÊËèéêëĒēĔĕĖėĘęĚěƎƏƐǝȄȅȆȇ",
		"f":  "Ƒƒ",
		"g":  "ĜĝĞğĠġĢģƓƔǤǥǦǧǴǵ",
		"h":  "ĤĥĦħǶ",
		"i":  "ÌÍÎÏìíîïĨĩĪīĬĭĮįİıƖƗǏǐȈȉȊȋ",
		"ij": "Ĳĳ",
		"j":  "Ĵĵǰ",
		"k":  "ĶķĸƘƙǨǩ",
		"l":  "ĹĺĻļĽľĿŀŁłƚƛ",
		"m":  "Ɯ",
		"n":  "ÑñŃńŅņŇňŉŊŋƝƞǸǹ",
		"o":  "ÒÓÔÕÖØòóôõöøŌōŎŏŐőƠơƟƢƣǑǒǪǫǬǭǾǿȌȍȎȏ",
		"oe": "Œœ",
		"p":  "Ƥƥ",
		"r":  "ŔŕŖŗŘřƦȐȑȒȓ",
		"s":  "ŚśŜŝŞşŠšſƧƨƩƪȘș",
		"t":  "ŢţŤťŦŧƫƬƭƮȚț",
		"th": "Þþ",
		"u":  "ÙÚÛÜùúûüŨũŪūŬŭŮůŰűŲųƯưƱǓǔǕǖǗǘǙǚǛǜȔȕȖȗ",
		"v":  "Ʋ",
		"w":  "ŴŵǷ",
		"y":  "ÝýÿŶŷŸƳƴ",
		"z":  "ŹźŻżŽžƵƶƷƸƹƺǮǯ",
		"ss": "ß",
	}
	for want, runes := range legacy {
		for _, r := range runes {
			if got := library.NormalizeText(string(r)); got != want {
				t.Errorf("NormalizeText(%q [U+%04X]) = %q, want %q", r, r, got, want)
			}
		}
	}
}

func TestBrowseMatchesFoldedExtendedLatinTitles(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "1.epub", epubtest.Book{Title: "Ɓold Ƈat Ƙing ſong Ƿord Ƶebra"})
	lib := openLibrary(t, dir)
	books := lib.List()
	if len(books) != 1 {
		t.Fatalf("books = %d", len(books))
	}
	if got := books[0].Search.Titles; len(got) != 1 || got[0] != "bold cat king song word zebra" {
		t.Fatalf("search titles = %q", got)
	}
	for _, query := range []string{"bold", "cat", "king", "song", "word", "zebra", "c", "k", "s", "w", "z"} {
		page, err := lib.Browse(library.Query{Shelf: library.Books, Text: query, Page: 1, Limit: 10})
		if err != nil || page.Total != 1 || len(page.Books) != 1 {
			t.Errorf("Browse(Text=%q) = total %d, books %d, err %v", query, page.Total, len(page.Books), err)
		}
	}
}

func TestLibraryKeepsPackageAndFilesystemTimesSeparate(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "omnibus.epub", epubtest.Book{
		Title: "The Complete Works Omnibus",
		Dates: []epubtest.DateSpec{
			{Text: "1935", Event: "publication"},
			{Text: "2010-06-01", Event: "modification"},
		},
		PackageModified: "2020-01-02T03:04:05Z",
	})
	lib := openLibrary(t, dir)
	book := lib.List()[0]
	info, err := os.Stat(filepath.Join(dir, "omnibus.epub"))
	if err != nil {
		t.Fatal(err)
	}
	if !book.Modified.Equal(info.ModTime()) {
		t.Fatalf("modified = %v, want filesystem time %v", book.Modified, info.ModTime())
	}
	wantPackage := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if !book.HasPackageModifiedTime || !book.PackageModifiedTime.Equal(wantPackage) || book.PackageModified != "2020-01-02T03:04:05Z" {
		t.Fatalf("package modified = %q / %v", book.PackageModified, book.PackageModifiedTime)
	}
	if book.PublicationDate == nil || book.PublicationDate.Format() != "1935" {
		t.Fatalf("publication date = %+v", book.PublicationDate)
	}
	if book.Modified.Equal(book.PackageModifiedTime) {
		t.Fatal("filesystem modification and package modification were conflated")
	}
}

func TestCheckDiagnosticsDistinguishWarningsAndErrors(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "good.epub", epubtest.Book{Title: "Good Book"})
	writeBook(t, dir, "missing.epub", epubtest.Book{Creators: []string{"Anon"}})
	writeBook(t, dir, "conflict.epub", epubtest.Book{
		Title: "Conflict",
		Series: []epubtest.SeriesSpec{
			{ID: "epub3", Name: "Saga", Type: "series", Position: "2.5"},
			{Name: "Other", Position: "5", Calibre: true},
		},
	})
	if err := os.WriteFile(filepath.Join(dir, "broken.epub"), []byte("not an epub"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden.epub"), []byte("hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("notes"), 0600); err != nil {
		t.Fatal(err)
	}

	report, err := library.Check(dir)
	if err != nil {
		t.Fatal(err)
	}
	if report.Totals != (library.CheckTotals{Files: 4, Books: 3, Warnings: 2, Errors: 1}) {
		t.Fatalf("totals = %+v", report.Totals)
	}
	if len(report.Files) != 4 {
		t.Fatalf("files = %+v", report.Files)
	}
	byName := make(map[string]library.Diagnostic, len(report.Files))
	for _, file := range report.Files {
		byName[file.Name] = file
		if strings.Contains(file.Name, dir) || strings.Contains(file.Error, dir) {
			t.Fatalf("diagnostic leaks absolute path: %+v", file)
		}
		for _, warning := range file.Warnings {
			if strings.Contains(warning, dir) {
				t.Fatalf("warning leaks absolute path: %q", warning)
			}
		}
	}

	broken := byName["broken.epub"]
	if broken.Status != library.StatusError || !broken.Fatal || broken.Error == "" || len(broken.Warnings) != 0 {
		t.Fatalf("broken diagnostic = %+v", broken)
	}
	missing := byName["missing.epub"]
	if missing.Status != library.StatusWarning || missing.Fatal || missing.Error != "" ||
		len(missing.Warnings) != 1 || !strings.Contains(missing.Warnings[0], "title") {
		t.Fatalf("missing diagnostic = %+v", missing)
	}
	conflict := byName["conflict.epub"]
	if conflict.Status != library.StatusWarning || conflict.Fatal ||
		len(conflict.Warnings) != 1 || !strings.Contains(conflict.Warnings[0], "conflicting series") {
		t.Fatalf("conflict diagnostic = %+v", conflict)
	}
	good := byName["good.epub"]
	if good.Status != library.StatusOK || good.Fatal || good.Error != "" || len(good.Warnings) != 0 {
		t.Fatalf("good diagnostic = %+v", good)
	}
	if _, ok := byName[".hidden.epub"]; ok {
		t.Fatal("hidden file was checked")
	}

	// Warnings still leave the books usable; only the fatal file is skipped.
	lib := openLibrary(t, dir)
	if len(lib.List()) != 3 {
		t.Fatalf("usable books = %d", len(lib.List()))
	}
	if len(lib.Warnings()) != 3 {
		t.Fatalf("library warnings = %+v", lib.Warnings())
	}
}

func TestCheckEmptyDirectory(t *testing.T) {
	report, err := library.Check(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if report.Totals != (library.CheckTotals{}) {
		t.Fatalf("totals = %+v", report.Totals)
	}
	if report.Files == nil || len(report.Files) != 0 {
		t.Fatalf("files = %#v", report.Files)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
