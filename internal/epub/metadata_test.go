package epub_test

import (
	"bytes"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub"
	"github.com/travisennis/colophon/internal/epub/epubtest"
)

func readBook(t *testing.T, book epubtest.Book) (epub.Publication, []string) {
	t.Helper()
	data, err := epubtest.Build(book)
	if err != nil {
		t.Fatal(err)
	}
	pub, warnings, err := epub.Read(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return pub, warnings
}

func TestEPUB3SplitTitlesAndRefinements(t *testing.T) {
	pub, warnings := readBook(t, epubtest.Book{
		Language: "en",
		Titles: []epubtest.TitleSpec{
			{
				ID:         "main-title",
				Text:       "Pride & Prejudice",
				Type:       "main",
				Language:   "en",
				FileAs:     "Pride and Prejudice",
				DisplaySeq: 1,
				AlternateScripts: []epubtest.LocalizedText{
					{Text: "傲慢与偏见", Language: "zh"},
				},
			},
			{
				ID:         "subtitle",
				Text:       "A Novel",
				Type:       "subtitle",
				Language:   "en",
				DisplaySeq: 2,
			},
			{
				ID:       "other-main",
				Text:     "Orgueil et Préjugés",
				Type:     "main",
				Language: "fr",
			},
		},
	})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if pub.Title != "Pride & Prejudice: A Novel" {
		t.Fatalf("display title = %q", pub.Title)
	}
	if strings.Contains(pub.Title, "Orgueil") {
		t.Fatalf("display title concatenated variants: %q", pub.Title)
	}
	if pub.TitleSort != "Pride and Prejudice" {
		t.Fatalf("title sort = %q", pub.TitleSort)
	}
	if len(pub.Titles) != 3 {
		t.Fatalf("titles = %+v", pub.Titles)
	}
	main := pub.Titles[0]
	if main.Type != "main" || main.Language != "en" || main.FileAs != "Pride and Prejudice" || main.DisplaySeq != 1 {
		t.Fatalf("main title = %+v", main)
	}
	if len(main.AlternateScripts) != 1 || main.AlternateScripts[0].Text != "傲慢与偏见" || main.AlternateScripts[0].Language != "zh" {
		t.Fatalf("alternate scripts = %+v", main.AlternateScripts)
	}
	if pub.Titles[1].Type != "subtitle" || pub.Titles[1].Text != "A Novel" || pub.Titles[1].DisplaySeq != 2 {
		t.Fatalf("subtitle = %+v", pub.Titles[1])
	}
}

func TestEPUB3PeopleRolesAndTranslator(t *testing.T) {
	pub, warnings := readBook(t, epubtest.Book{
		Title: "Translated Work",
		CreatorSpecs: []epubtest.PersonSpec{{
			ID:     "author",
			Name:   "Ada Lovelace",
			Role:   "aut",
			FileAs: "Lovelace, Ada",
			AlternateScripts: []epubtest.LocalizedText{
				{Text: "Ада Лавлейс", Language: "ru"},
			},
		}},
		Contributors: []epubtest.PersonSpec{
			{ID: "translator", Name: "Mira T.", Role: "trl", FileAs: "T., Mira"},
			{ID: "editor", Name: "Eve Editor", Role: "edt"},
		},
	})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(pub.Creators) != 1 || pub.Creators[0] != "Ada Lovelace" {
		t.Fatalf("creators = %v", pub.Creators)
	}
	if len(pub.Contributors) != 2 || pub.Contributors[0] != "Mira T." || pub.Contributors[1] != "Eve Editor" {
		t.Fatalf("contributors = %v", pub.Contributors)
	}
	if len(pub.People) != 3 {
		t.Fatalf("people = %+v", pub.People)
	}
	author := pub.People[0]
	if author.Kind != epub.PersonCreator || author.Role != "aut" || author.RoleScheme != "marc:relators" || author.FileAs != "Lovelace, Ada" {
		t.Fatalf("author = %+v", author)
	}
	if len(author.AlternateNames) != 1 || author.AlternateNames[0].Language != "ru" {
		t.Fatalf("author alternate names = %+v", author.AlternateNames)
	}
	translator := pub.People[1]
	if translator.Kind != epub.PersonContributor || translator.Role != "trl" || translator.RoleLabel() != "translator" || translator.FileAs != "T., Mira" {
		t.Fatalf("translator = %+v", translator)
	}
	if pub.People[2].Role != "edt" || pub.People[2].RoleLabel() != "editor" {
		t.Fatalf("editor = %+v", pub.People[2])
	}
	if pub.People[0].RoleLabel() != "author" {
		t.Fatalf("author role label = %q", pub.People[0].RoleLabel())
	}
}

func TestEPUB2LegacyMetadata(t *testing.T) {
	pub, warnings := readBook(t, epubtest.Book{
		Version: "2.0",
		Titles: []epubtest.TitleSpec{{
			Text:       "Legacy Book",
			Language:   "en",
			FileAs:     "Book, Legacy",
			DisplaySeq: 1,
		}},
		CreatorSpecs: []epubtest.PersonSpec{{Name: "Ada Lovelace", Role: "aut", FileAs: "Lovelace, Ada"}},
		Contributors: []epubtest.PersonSpec{{Name: "Mira T.", Role: "trl", FileAs: "T., Mira"}},
		Identifiers: []epubtest.IdentifierSpec{
			{ID: "bookid", Value: "978-0-14-143951-8", Scheme: "ISBN", Primary: true},
			{ID: "oclc", Value: "123456", Scheme: "OCLC"},
		},
		Publishers: []string{"Acme Press"},
		Languages:  []string{"en", "de"},
		Dates: []epubtest.DateSpec{{
			Text:  "1895",
			Event: "publication",
		}},
		Subjects: []string{"Classics"},
		Covers:   []epubtest.CoverSpec{{ID: "cover-img", Path: "images/cover.jpg", Method: "meta"}},
	})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if pub.PackageVersion != "2.0" {
		t.Fatalf("version = %q", pub.PackageVersion)
	}
	if pub.Title != "Legacy Book" || pub.TitleSort != "Book, Legacy" {
		t.Fatalf("title = %q sort = %q", pub.Title, pub.TitleSort)
	}
	if len(pub.Titles) != 1 || pub.Titles[0].FileAs != "Book, Legacy" || pub.Titles[0].Language != "en" {
		t.Fatalf("titles = %+v", pub.Titles)
	}
	if len(pub.People) != 2 {
		t.Fatalf("people = %+v", pub.People)
	}
	if pub.People[0].Role != "aut" || pub.People[0].FileAs != "Lovelace, Ada" || pub.People[0].Kind != epub.PersonCreator {
		t.Fatalf("creator = %+v", pub.People[0])
	}
	if pub.People[1].Role != "trl" || pub.People[1].FileAs != "T., Mira" || pub.People[1].Kind != epub.PersonContributor {
		t.Fatalf("contributor = %+v", pub.People[1])
	}
	if len(pub.Identifiers) != 2 {
		t.Fatalf("identifiers = %+v", pub.Identifiers)
	}
	if pub.Identifiers[0].Scheme != "ISBN" || !pub.Identifiers[0].Primary || pub.PrimaryIdentifier != "978-0-14-143951-8" {
		t.Fatalf("primary identifier = %+v / %q", pub.Identifiers[0], pub.PrimaryIdentifier)
	}
	if pub.Identifiers[1].Scheme != "OCLC" || pub.Identifiers[1].Primary {
		t.Fatalf("secondary identifier = %+v", pub.Identifiers[1])
	}
	if len(pub.Languages) != 2 || pub.Languages[0] != "en" || pub.Languages[1] != "de" || pub.Language != "en" {
		t.Fatalf("languages = %v / %q", pub.Languages, pub.Language)
	}
	if pub.Publisher != "Acme Press" || len(pub.Publishers) != 1 {
		t.Fatalf("publishers = %v / %q", pub.Publishers, pub.Publisher)
	}
	if len(pub.Subjects) != 1 || pub.Subjects[0] != "Classics" {
		t.Fatalf("subjects = %v", pub.Subjects)
	}
	if pub.PublicationDate == nil || pub.PublicationDate.Format() != "1895" || pub.PublicationDate.Precision != epub.DatePrecisionYear {
		t.Fatalf("publication date = %+v", pub.PublicationDate)
	}
	if pub.Cover == nil || pub.Cover.Source != "epub2-cover-id" || pub.Cover.Path != "OEBPS/images/cover.jpg" || pub.Cover.MediaType != "image/jpeg" {
		t.Fatalf("cover = %+v", pub.Cover)
	}
}

func TestLegacyMetadataWrappers(t *testing.T) {
	t.Run("EPUB 2 wrapper elements", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Version:                "2.0",
			LegacyMetadataWrappers: true,
			Title:                  "Wrapped Legacy Book",
			CreatorSpecs:           []epubtest.PersonSpec{{Name: "Ada Lovelace", Role: "aut", FileAs: "Lovelace, Ada"}},
			Identifiers:            []epubtest.IdentifierSpec{{ID: "bookid", Value: "978-0-14-143951-8", Scheme: "ISBN", Primary: true}},
			Publishers:             []string{"Acme Press"},
			Language:               "en",
			Series:                 []epubtest.SeriesSpec{{Name: "Legacy", Position: "2.5"}},
			Covers:                 []epubtest.CoverSpec{{ID: "cover-img", Path: "images/cover.jpg", Method: "meta"}},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if pub.Title != "Wrapped Legacy Book" {
			t.Fatalf("title = %q", pub.Title)
		}
		if len(pub.People) != 1 || pub.People[0].Name != "Ada Lovelace" || pub.People[0].Role != "aut" || pub.People[0].FileAs != "Lovelace, Ada" {
			t.Fatalf("people = %+v", pub.People)
		}
		if len(pub.Identifiers) != 1 || pub.Identifiers[0].Value != "978-0-14-143951-8" || pub.Identifiers[0].Scheme != "ISBN" || !pub.Identifiers[0].Primary {
			t.Fatalf("identifiers = %+v", pub.Identifiers)
		}
		if pub.Publisher != "Acme Press" || pub.Language != "en" {
			t.Fatalf("publisher = %q language = %q", pub.Publisher, pub.Language)
		}
		if len(pub.Series) != 1 || pub.Series[0].Name != "Legacy" || pub.Series[0].Position != 2.5 || !pub.Series[0].HasPosition {
			t.Fatalf("series = %+v", pub.Series)
		}
		if pub.Cover == nil || pub.Cover.Source != "epub2-cover-id" || pub.Cover.Path != "OEBPS/images/cover.jpg" {
			t.Fatalf("cover = %+v", pub.Cover)
		}
	})

	t.Run("EPUB 3 refinements target ids inside wrappers", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Version:                "3.0",
			LegacyMetadataWrappers: true,
			Language:               "en",
			Titles: []epubtest.TitleSpec{
				{ID: "main", Text: "Wrapped Main", Type: "main", Language: "en", FileAs: "Main, Wrapped", DisplaySeq: 1},
				{ID: "sub", Text: "Wrapped Subtitle", Type: "subtitle", Language: "en", DisplaySeq: 2},
			},
			CreatorSpecs: []epubtest.PersonSpec{{ID: "creator", Name: "Ada Lovelace", Role: "aut", FileAs: "Lovelace, Ada"}},
			Identifiers:  []epubtest.IdentifierSpec{{ID: "bookid", Value: "urn:isbn:9780000000000", Scheme: "ISBN", Primary: true}},
			Series:       []epubtest.SeriesSpec{{ID: "saga", Name: "Wrapped Saga", Type: "series", Position: "2.5"}},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if pub.Title != "Wrapped Main: Wrapped Subtitle" || pub.TitleSort != "Main, Wrapped" {
			t.Fatalf("title = %q sort = %q", pub.Title, pub.TitleSort)
		}
		if len(pub.Titles) != 2 || pub.Titles[0].Type != "main" || pub.Titles[0].DisplaySeq != 1 || pub.Titles[1].Type != "subtitle" || pub.Titles[1].DisplaySeq != 2 {
			t.Fatalf("titles = %+v", pub.Titles)
		}
		if len(pub.People) != 1 || pub.People[0].Role != "aut" || pub.People[0].FileAs != "Lovelace, Ada" {
			t.Fatalf("people = %+v", pub.People)
		}
		if len(pub.Identifiers) != 1 || pub.Identifiers[0].Scheme != "ISBN" || !pub.Identifiers[0].Primary {
			t.Fatalf("identifiers = %+v", pub.Identifiers)
		}
		if len(pub.Series) != 1 || pub.Series[0].Name != "Wrapped Saga" || pub.Series[0].Type != "series" || pub.Series[0].Position != 2.5 {
			t.Fatalf("series = %+v", pub.Series)
		}
	})
}

func TestLegacyMetadataWrapperRefinementLanguage(t *testing.T) {
	const opf = `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc-metadata xml:lang="ja"><dc:title id="main">Pride and Prejudice</dc:title><meta refines="#main" property="alternate-script">傲慢と偏見</meta><meta refines="#main" property="alternate-script" xml:lang="zh-Hant">傲慢與偏見</meta></dc-metadata><dc:identifier id="uid">urn:uuid:wrapper-refinement-lang</dc:identifier><dc:language>en</dc:language></metadata><manifest><item id="chapter" href="chapter.xhtml" media-type="application/xhtml+xml"/></manifest></package>`
	pub, warnings := readCoverOPF(t, opf)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(pub.Titles) != 1 {
		t.Fatalf("titles = %+v", pub.Titles)
	}
	title := pub.Titles[0]
	if title.Language != "ja" {
		t.Fatalf("title language = %q, want ja", title.Language)
	}
	want := []epub.LocalizedText{
		{Text: "傲慢と偏見", Language: "ja"},
		{Text: "傲慢與偏見", Language: "zh-Hant"},
	}
	if !slices.Equal(title.AlternateScripts, want) {
		t.Fatalf("alternate scripts = %+v, want %+v", title.AlternateScripts, want)
	}
}

func TestSubtitlePairingByDisplaySequence(t *testing.T) {
	t.Run("document order stops at the next main title", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Language: "en",
			Titles: []epubtest.TitleSpec{
				{ID: "book-a", Text: "Book A", Type: "main", Language: "en"},
				{ID: "sub-a", Text: "Sub A", Type: "subtitle", Language: "en"},
				{ID: "book-b", Text: "Book B", Type: "main", Language: "en"},
				{ID: "sub-b", Text: "Sub B", Type: "subtitle", Language: "en"},
			},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if pub.Title != "Book A: Sub A" {
			t.Fatalf("title = %q", pub.Title)
		}
		if strings.Contains(pub.Title, "Sub B") {
			t.Fatalf("title concatenated another main title's subtitle: %q", pub.Title)
		}
		if len(pub.Titles) != 4 || pub.Titles[1].Text != "Sub A" || pub.Titles[3].Text != "Sub B" {
			t.Fatalf("titles = %+v", pub.Titles)
		}
	})

	t.Run("explicit display sequence orders title pairs", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Language: "en",
			Titles: []epubtest.TitleSpec{
				{ID: "book-b", Text: "Book B", Type: "main", Language: "en", DisplaySeq: 3},
				{ID: "sub-b", Text: "Sub B", Type: "subtitle", Language: "en", DisplaySeq: 4},
				{ID: "book-a", Text: "Book A", Type: "main", Language: "en", DisplaySeq: 1},
				{ID: "sub-a", Text: "Sub A", Type: "subtitle", Language: "en", DisplaySeq: 2},
			},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if pub.Title != "Book A: Sub A" {
			t.Fatalf("title = %q", pub.Title)
		}
		if strings.Contains(pub.Title, "Sub B") {
			t.Fatalf("title concatenated another main title's subtitle: %q", pub.Title)
		}
	})

	t.Run("unsequenced main pairs with sequenced subtitle", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Language: "en",
			Titles: []epubtest.TitleSpec{
				{ID: "main", Text: "Main Title", Type: "main", Language: "en"},
				{ID: "sub", Text: "Subtitle", Type: "subtitle", Language: "en", DisplaySeq: 2},
			},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if pub.Title != "Main Title: Subtitle" {
			t.Fatalf("title = %q", pub.Title)
		}
	})

	t.Run("unsequenced subtitle stays with the first main title", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Language: "en",
			Titles: []epubtest.TitleSpec{
				{ID: "main-a", Text: "Main A", Type: "main", Language: "en", DisplaySeq: 1},
				{ID: "sub-a", Text: "Sub A", Type: "subtitle", Language: "en"},
				{ID: "main-b", Text: "Main B", Type: "main", Language: "en", DisplaySeq: 2},
			},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if pub.Title != "Main A: Sub A" {
			t.Fatalf("title = %q", pub.Title)
		}
		if strings.Contains(pub.Title, "Main B") {
			t.Fatalf("title concatenated another main title's subtitle: %q", pub.Title)
		}
	})

	t.Run("all unsequenced titles retain document order", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Language: "en",
			Titles: []epubtest.TitleSpec{
				{Text: "Book A", Type: "main", Language: "en"},
				{Text: "Sub A1", Type: "subtitle", Language: "en"},
				{Text: "Sub A2", Type: "subtitle", Language: "en"},
				{Text: "Book B", Type: "main", Language: "en"},
				{Text: "Sub B", Type: "subtitle", Language: "en"},
			},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if pub.Title != "Book A: Sub A1: Sub A2" {
			t.Fatalf("title = %q", pub.Title)
		}
	})

	t.Run("multiple subtitles stay with their main title", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Language: "en",
			Titles: []epubtest.TitleSpec{
				{Text: "Book A", Type: "main", Language: "en", DisplaySeq: 1},
				{Text: "Sub A1", Type: "subtitle", Language: "en", DisplaySeq: 2},
				{Text: "Sub A2", Type: "subtitle", Language: "en", DisplaySeq: 3},
				{Text: "Book B", Type: "main", Language: "en", DisplaySeq: 4},
				{Text: "Sub B", Type: "subtitle", Language: "en", DisplaySeq: 5},
			},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if pub.Title != "Book A: Sub A1: Sub A2" {
			t.Fatalf("title = %q", pub.Title)
		}
	})

	t.Run("duplicate subtitles keep first-seen order", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Language: "en",
			Titles: []epubtest.TitleSpec{
				{ID: "main", Text: "Book A", Type: "main", Language: "en", DisplaySeq: 1},
				{ID: "sub-1", Text: "Sub A1", Type: "subtitle", Language: "en", DisplaySeq: 2},
				{ID: "sub-2", Text: "Sub A2", Type: "subtitle", Language: "en", DisplaySeq: 3},
				{ID: "sub-1-dup", Text: "Sub A1", Type: "subtitle", Language: "en", DisplaySeq: 4},
			},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if pub.Title != "Book A: Sub A1: Sub A2" {
			t.Fatalf("title = %q", pub.Title)
		}
	})
}

func TestEPUB3MultipleIdentifiersAndWorkReference(t *testing.T) {
	pub, warnings := readBook(t, epubtest.Book{
		Title:    "Identifiers",
		UniqueID: "pub-id",
		Identifiers: []epubtest.IdentifierSpec{
			{ID: "pub-id", Value: "urn:uuid:0000-1111", Scheme: "uuid", Primary: true},
			{ID: "isbn", Value: "978-0-14-143951-8", Scheme: "15", SchemeSystem: "onix:codelist5"},
			{ID: "work", Value: "urn:work:abc", Work: true},
		},
	})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(pub.Identifiers) != 3 {
		t.Fatalf("identifiers = %+v", pub.Identifiers)
	}
	if !pub.Identifiers[0].Primary || pub.Identifiers[0].Scheme != "uuid" {
		t.Fatalf("primary = %+v", pub.Identifiers[0])
	}
	if pub.Identifiers[1].Primary || pub.Identifiers[1].Scheme != "15" || pub.Identifiers[1].SchemeSystem != "onix:codelist5" {
		t.Fatalf("isbn = %+v", pub.Identifiers[1])
	}
	if !pub.Identifiers[2].Work || pub.Identifiers[2].Primary {
		t.Fatalf("work = %+v", pub.Identifiers[2])
	}
	if pub.PrimaryIdentifier != "urn:uuid:0000-1111" {
		t.Fatalf("primary identifier = %q", pub.PrimaryIdentifier)
	}
	if len(pub.WorkReferences) != 1 || pub.WorkReferences[0] != "urn:work:abc" {
		t.Fatalf("work references = %v", pub.WorkReferences)
	}
}

func TestWorkReferencesDedupePreserveFirstSeenOrder(t *testing.T) {
	opf := `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Work Dedupe</dc:title><dc:identifier id="uid">urn:uuid:work-dedupe</dc:identifier><meta property="work">urn:work:alpha</meta><meta property="dcterms:isversionof">urn:work:beta</meta><meta property="schema:exampleofwork">urn:work:alpha</meta><meta property="work">urn:work:gamma</meta><dc:identifier id="work-b">urn:work:beta</dc:identifier><dc:identifier id="work-a">urn:work:alpha</dc:identifier><dc:identifier id="work-d">urn:work:delta</dc:identifier><dc:identifier id="work-g">urn:work:gamma</dc:identifier></metadata><manifest><item id="chapter" href="chapter.xhtml" media-type="application/xhtml+xml"/></manifest></package>`
	pub, warnings := readCoverOPF(t, opf)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	want := []string{"urn:work:alpha", "urn:work:beta", "urn:work:gamma", "urn:work:delta"}
	if !slices.Equal(pub.WorkReferences, want) {
		t.Fatalf("work references = %v, want %v", pub.WorkReferences, want)
	}
}

func workReferenceOPF(count int) string {
	var opf strings.Builder
	opf.WriteString(`<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Work Refs</dc:title><dc:identifier id="uid">urn:uuid:work-refs</dc:identifier>`)
	for i := 0; i < count; i++ {
		fmt.Fprintf(&opf, `<meta property="work">urn:work:%d</meta>`, i)
	}
	opf.WriteString(`</metadata><manifest><item id="chapter" href="chapter.xhtml" media-type="application/xhtml+xml"/></manifest></package>`)
	return opf.String()
}

func workReferenceEPUB(tb testing.TB, count int) []byte {
	tb.Helper()
	return makeZip(tb, []zipEntry{
		{name: "mimetype", body: "application/epub+zip"},
		{name: "META-INF/container.xml", body: coverTestContainer},
		{name: "OEBPS/content.opf", body: workReferenceOPF(count)},
	})
}

func TestWorkReferenceDedupeScalesWithLargeOPF(t *testing.T) {
	measure := func(count int) time.Duration {
		data := workReferenceEPUB(t, count)
		var best time.Duration
		for run := 0; run < 3; run++ {
			start := time.Now()
			pub, warnings, err := epub.Read(bytes.NewReader(data), int64(len(data)))
			elapsed := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
			if len(warnings) != 0 {
				t.Fatalf("warnings = %v", warnings)
			}
			if len(pub.WorkReferences) != count {
				t.Fatalf("work reference count = %d, want %d", len(pub.WorkReferences), count)
			}
			if run == 0 || elapsed < best {
				best = elapsed
			}
		}
		return best
	}

	const smallCount = 4000
	const largeCount = 32000
	small := measure(smallCount)
	large := measure(largeCount)
	// The input grows 8x; quadratic dedupe grows about 64x. Allow generous
	// linear overhead while still catching a return to quadratic scans.
	if large > 16*small+100*time.Millisecond {
		t.Fatalf("large OPF parse took %s vs %s for 1/8 metadata; expected near-linear scaling", large, small)
	}
}

func BenchmarkWorkReferenceDedupe(b *testing.B) {
	for _, count := range []int{2000, 8000, 16000} {
		b.Run(fmt.Sprintf("metas=%d", count), func(b *testing.B) {
			data := workReferenceEPUB(b, count)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				pub, warnings, err := epub.Read(bytes.NewReader(data), int64(len(data)))
				if err != nil {
					b.Fatal(err)
				}
				if len(warnings) != 0 {
					b.Fatalf("warnings = %v", warnings)
				}
				if len(pub.WorkReferences) != count {
					b.Fatalf("work reference count = %d, want %d", len(pub.WorkReferences), count)
				}
			}
		})
	}
}

func TestPublisherLanguagesAndDescriptionPlainText(t *testing.T) {
	pub, warnings := readBook(t, epubtest.Book{
		Title:       "Other",
		Publishers:  []string{"Acme Press", "Second Press"},
		Languages:   []string{"en", "fr"},
		Subjects:    []string{"Fantasy", "Classics"},
		Rights:      []string{"CC BY"},
		Description: `<p>Hello <b>world</b> &amp; <script>bad()</script>friends</p>`,
	})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if pub.Publisher != "Acme Press" || len(pub.Publishers) != 2 {
		t.Fatalf("publishers = %v / %q", pub.Publishers, pub.Publisher)
	}
	if len(pub.Languages) != 2 || pub.Languages[0] != "en" || pub.Languages[1] != "fr" || pub.Language != "en" {
		t.Fatalf("languages = %v / %q", pub.Languages, pub.Language)
	}
	if len(pub.Subjects) != 2 || len(pub.Rights) != 1 || pub.Rights[0] != "CC BY" {
		t.Fatalf("subjects/rights = %v / %v", pub.Subjects, pub.Rights)
	}
	if pub.Description != "Hello world & friends" {
		t.Fatalf("description = %q", pub.Description)
	}
	if strings.Contains(pub.Description, "<") || strings.Contains(pub.Description, "bad()") {
		t.Fatalf("description retained markup: %q", pub.Description)
	}
	if len(pub.Descriptions) != 1 || pub.Descriptions[0] != pub.Description {
		t.Fatalf("descriptions = %v", pub.Descriptions)
	}
}

func TestDatePrecisionAndOmnibus(t *testing.T) {
	tests := []struct {
		text      string
		format    string
		precision epub.DatePrecision
		year      int
		month     int
		day       int
		instant   bool
	}{
		{text: "1895", format: "1895", precision: epub.DatePrecisionYear, year: 1895},
		{text: "1895-03", format: "1895-03", precision: epub.DatePrecisionMonth, year: 1895, month: 3},
		{text: "1895-03-14", format: "1895-03-14", precision: epub.DatePrecisionDay, year: 1895, month: 3, day: 14},
		{text: "2020-05-06T07:08:09Z", format: "2020-05-06T07:08:09Z", precision: epub.DatePrecisionTimestamp, year: 2020, month: 5, day: 6, instant: true},
	}
	for _, tc := range tests {
		t.Run(tc.text, func(t *testing.T) {
			pub, warnings := readBook(t, epubtest.Book{
				Title: "Date",
				Dates: []epubtest.DateSpec{{Text: tc.text}},
			})
			if len(warnings) != 0 {
				t.Fatalf("warnings = %v", warnings)
			}
			if len(pub.Dates) != 1 {
				t.Fatalf("dates = %+v", pub.Dates)
			}
			date := pub.Dates[0]
			if date.Original != tc.text || date.Format() != tc.format {
				t.Fatalf("date = %+v", date)
			}
			if date.Precision != tc.precision || date.Year != tc.year || date.Month != tc.month || date.Day != tc.day {
				t.Fatalf("date components = %+v", date)
			}
			if date.HasInstant != tc.instant {
				t.Fatalf("has instant = %v, want %v", date.HasInstant, tc.instant)
			}
			if pub.PublicationDate == nil || pub.PublicationDate.Format() != tc.format {
				t.Fatalf("publication date = %+v", pub.PublicationDate)
			}
		})
	}

	t.Run("unrecognized date warns", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Title: "Bad Date",
			Dates: []epubtest.DateSpec{{Text: "circa 1895"}},
		})
		if len(warnings) != 1 || !strings.Contains(warnings[0], "date") {
			t.Fatalf("warnings = %v", warnings)
		}
		if len(pub.Dates) != 1 || pub.Dates[0].Original != "circa 1895" || pub.Dates[0].Precision != epub.DatePrecisionUnknown {
			t.Fatalf("dates = %+v", pub.Dates)
		}
		if pub.PublicationDate != nil {
			t.Fatalf("publication date = %+v, want nil", pub.PublicationDate)
		}
	})

	t.Run("omnibus keeps first publication and package modification separately", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Title: "The Complete Works Omnibus",
			Dates: []epubtest.DateSpec{
				{ID: "first-publication", Text: "1935", Event: "publication"},
				{ID: "edition-date", Text: "2010-06-01", Event: "modification"},
			},
			PackageModified: "2020-01-02T03:04:05Z",
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if len(pub.Dates) != 2 {
			t.Fatalf("dates = %+v", pub.Dates)
		}
		if pub.PublicationDate == nil || pub.PublicationDate.Format() != "1935" || pub.PublicationDate.Precision != epub.DatePrecisionYear {
			t.Fatalf("publication date = %+v", pub.PublicationDate)
		}
		if pub.PublicationDate.Format() == "1935-01-01" {
			t.Fatal("manufactured January 1")
		}
		if pub.PackageModified != "2020-01-02T03:04:05Z" || !pub.HasPackageModifiedTime {
			t.Fatalf("package modified = %q / %v", pub.PackageModified, pub.HasPackageModifiedTime)
		}
		wantModified := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
		if !pub.PackageModifiedTime.Equal(wantModified) {
			t.Fatalf("package modified time = %v", pub.PackageModifiedTime)
		}
	})

	t.Run("modification-only date is not publication", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Title: "Modified Only",
			Dates: []epubtest.DateSpec{{Text: "2010-06-01", Event: "modification"}},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if len(pub.Dates) != 1 || pub.Dates[0].Event != "modification" {
			t.Fatalf("dates = %+v", pub.Dates)
		}
		if pub.PublicationDate != nil {
			t.Fatalf("publication date = %+v, want nil", pub.PublicationDate)
		}
	})
}

func TestSeriesMembershipsPositionsAndConflicts(t *testing.T) {
	t.Run("multiple memberships with decimal and unnumbered positions", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Title: "Series Book",
			Series: []epubtest.SeriesSpec{
				{ID: "saga", Name: "Saga", Type: "series", Position: "2.5"},
				{ID: "set", Name: "Complete Works", Type: "set"},
				{ID: "ten", Name: "Ten", Type: "series", Position: "10"},
			},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if len(pub.Series) != 3 {
			t.Fatalf("series = %+v", pub.Series)
		}
		saga, set, ten := pub.Series[0], pub.Series[1], pub.Series[2]
		if saga.Name != "Saga" || saga.Type != "series" || saga.Source != "epub3" || !saga.HasPosition || saga.Position != 2.5 || saga.PositionRaw != "2.5" {
			t.Fatalf("saga = %+v", saga)
		}
		if set.Name != "Complete Works" || set.Type != "set" || set.HasPosition || set.PositionRaw != "" {
			t.Fatalf("set = %+v", set)
		}
		if !ten.HasPosition || ten.Position != 10 {
			t.Fatalf("ten = %+v", ten)
		}

		sorted := append([]epub.Series(nil), pub.Series...)
		sort.SliceStable(sorted, func(i, j int) bool {
			return epub.CompareSeriesPosition(sorted[i], sorted[j]) < 0
		})
		if sorted[0].Name != "Saga" || sorted[1].Name != "Ten" || sorted[2].Name != "Complete Works" {
			t.Fatalf("sorted series = %+v", sorted)
		}
	})

	t.Run("calibre fallback for EPUB 2", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Version: "2.0",
			Title:   "Legacy Series",
			Series:  []epubtest.SeriesSpec{{Name: "Legacy", Position: "3.5"}},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if len(pub.Series) != 1 || pub.Series[0].Source != "calibre" || pub.Series[0].Type != "series" ||
			pub.Series[0].Position != 3.5 || !pub.Series[0].HasPosition {
			t.Fatalf("series = %+v", pub.Series)
		}
	})

	t.Run("unnumbered calibre fallback stays blank", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Title:  "Unnumbered",
			Series: []epubtest.SeriesSpec{{Name: "No Number", Calibre: true}},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if len(pub.Series) != 1 || pub.Series[0].PositionRaw != "" || pub.Series[0].HasPosition {
			t.Fatalf("series = %+v", pub.Series)
		}
	})

	t.Run("conflicting series warns and keeps EPUB 3", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Title: "Conflict",
			Series: []epubtest.SeriesSpec{
				{ID: "epub3", Name: "Saga", Type: "series", Position: "2.5"},
				{Name: "Different Saga", Position: "5", Calibre: true},
			},
		})
		if len(warnings) != 1 || !strings.Contains(warnings[0], "conflicting series") {
			t.Fatalf("warnings = %v", warnings)
		}
		if len(pub.Series) != 1 || pub.Series[0].Source != "epub3" || pub.Series[0].Name != "Saga" || pub.Series[0].Position != 2.5 {
			t.Fatalf("series = %+v", pub.Series)
		}
	})

	t.Run("matching Calibre position fills an unnumbered EPUB 3 series", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Title: "Inherited Position",
			Series: []epubtest.SeriesSpec{
				{ID: "epub3", Name: "Saga", Type: "series"},
				{Name: "saga", Position: "4.5", Calibre: true},
			},
		})
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
		if len(pub.Series) != 1 {
			t.Fatalf("series = %+v", pub.Series)
		}
		series := pub.Series[0]
		if series.Source != "epub3" || series.Name != "Saga" || series.Type != "series" ||
			series.PositionRaw != "4.5" || series.Position != 4.5 || !series.HasPosition {
			t.Fatalf("series = %+v", series)
		}
	})

	t.Run("differently named Calibre position still warns for unnumbered EPUB 3", func(t *testing.T) {
		pub, warnings := readBook(t, epubtest.Book{
			Title: "Different Name",
			Series: []epubtest.SeriesSpec{
				{ID: "epub3", Name: "Saga", Type: "series"},
				{Name: "Other Saga", Position: "4.5", Calibre: true},
			},
		})
		if len(warnings) != 1 || !strings.Contains(warnings[0], "conflicting series") {
			t.Fatalf("warnings = %v", warnings)
		}
		if len(pub.Series) != 1 || pub.Series[0].Source != "epub3" || pub.Series[0].HasPosition {
			t.Fatalf("series = %+v", pub.Series)
		}
	})

	t.Run("conflicting position warns", func(t *testing.T) {
		_, warnings := readBook(t, epubtest.Book{
			Title: "Conflict Position",
			Series: []epubtest.SeriesSpec{
				{ID: "epub3", Name: "Saga", Type: "series", Position: "2.5"},
				{Name: "Saga", Position: "3", Calibre: true},
			},
		})
		if len(warnings) != 1 || !strings.Contains(warnings[0], "conflicting series") {
			t.Fatalf("warnings = %v", warnings)
		}
	})
}

func TestSeriesConflictWarningsAreGrouped(t *testing.T) {
	const membershipCount = 2000
	names := []string{"Saga", "saga", " SAGA "}
	types := []string{"series", "SERIES", ""}
	series := make([]epubtest.SeriesSpec, 0, membershipCount)
	for i := 0; i < membershipCount; i++ {
		position := "1"
		if i%2 == 1 {
			position = "2"
		}
		series = append(series, epubtest.SeriesSpec{
			Name:     names[i%len(names)],
			Type:     types[i%len(types)],
			Position: position,
		})
	}

	pub, warnings := readBook(t, epubtest.Book{
		Title:  "Grouped Conflicts",
		Series: series,
	})
	if len(warnings) != 1 || !strings.Contains(warnings[0], "conflicting series positions for \"Saga\"") {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(pub.Series) != membershipCount {
		t.Fatalf("series count = %d, want %d", len(pub.Series), membershipCount)
	}
}

func TestSeriesConflictGroupSeparatesTypes(t *testing.T) {
	pub, warnings := readBook(t, epubtest.Book{
		Title: "Separate Types",
		Series: []epubtest.SeriesSpec{
			{Name: "Saga", Type: "series", Position: "1"},
			{Name: "saga", Type: "set", Position: "2"},
		},
	})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(pub.Series) != 2 {
		t.Fatalf("series = %+v", pub.Series)
	}
}

func TestSeriesConflictGroupUsesUnicodeCaseFolding(t *testing.T) {
	_, warnings := readBook(t, epubtest.Book{
		Title: "Folded Series",
		Series: []epubtest.SeriesSpec{
			{Name: "Straße", Type: "series", Position: "1"},
			{Name: "STRASSE", Type: "SERIES", Position: "2"},
		},
	})
	if len(warnings) != 1 || !strings.Contains(warnings[0], "conflicting series positions") {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestSeriesConflictWarningsRespectPerBookCap(t *testing.T) {
	const groupCount = epub.MaxWarnings + 25
	series := make([]epubtest.SeriesSpec, 0, groupCount*2)
	for i := 0; i < groupCount; i++ {
		name := fmt.Sprintf("Series %03d", i)
		series = append(series,
			epubtest.SeriesSpec{Name: name, Type: "series", Position: "1"},
			epubtest.SeriesSpec{Name: name, Type: "series", Position: "2"},
		)
	}

	pub, warnings := readBook(t, epubtest.Book{
		Title:  "Capped Conflicts",
		Series: series,
	})
	if len(warnings) != epub.MaxWarnings {
		t.Fatalf("warnings = %d, want cap %d", len(warnings), epub.MaxWarnings)
	}
	for i, warning := range warnings[:len(warnings)-1] {
		if !strings.Contains(warning, "conflicting series positions") {
			t.Fatalf("warning %d = %q", i, warning)
		}
	}
	if !strings.Contains(warnings[len(warnings)-1], "omitted") {
		t.Fatalf("last warning = %q", warnings[len(warnings)-1])
	}
	if len(pub.Series) != groupCount*2 {
		t.Fatalf("series count = %d, want %d", len(pub.Series), groupCount*2)
	}
}

func TestCoverPrecedence(t *testing.T) {
	all := []epubtest.CoverSpec{
		{ID: "cover-image", Path: "images/cover-image.jpg", Method: "cover-image"},
		{ID: "meta-cover", Path: "images/meta-cover.jpg", Method: "meta"},
		{Path: "cover.xhtml", MediaType: "application/xhtml+xml", Method: "guide"},
	}
	assertSources := func(t *testing.T, covers []epub.Cover, want ...string) {
		t.Helper()
		if len(covers) != len(want) {
			t.Fatalf("covers = %+v, want sources %v", covers, want)
		}
		for i, source := range want {
			if covers[i].Source != source {
				t.Fatalf("cover candidate %d = %+v, want source %q", i, covers[i], source)
			}
		}
	}
	pub, warnings := readBook(t, epubtest.Book{Title: "Covers", Covers: all})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if pub.Cover == nil || pub.Cover.Source != "epub3-cover-image" || pub.Cover.Path != "OEBPS/images/cover-image.jpg" ||
		pub.Cover.MediaType != "image/jpeg" || pub.Cover.ID != "cover-image" {
		t.Fatalf("cover = %+v", pub.Cover)
	}
	assertSources(t, pub.CoverCandidates, "epub3-cover-image", "epub2-cover-id", "guide-cover")

	pub, warnings = readBook(t, epubtest.Book{Title: "Meta Cover", Covers: all[1:]})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if pub.Cover == nil || pub.Cover.Source != "epub2-cover-id" || pub.Cover.Path != "OEBPS/images/meta-cover.jpg" {
		t.Fatalf("meta cover = %+v", pub.Cover)
	}
	assertSources(t, pub.CoverCandidates, "epub2-cover-id", "guide-cover")

	pub, warnings = readBook(t, epubtest.Book{Title: "Guide Cover", Covers: all[2:]})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if pub.Cover == nil || pub.Cover.Source != "guide-cover" || pub.Cover.Path != "OEBPS/cover.xhtml" ||
		pub.Cover.MediaType != "application/xhtml+xml" {
		t.Fatalf("guide cover = %+v", pub.Cover)
	}
	assertSources(t, pub.CoverCandidates, "guide-cover")

	pub, warnings = readBook(t, epubtest.Book{Title: "No Cover"})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if pub.Cover != nil || len(pub.CoverCandidates) != 0 {
		t.Fatalf("cover = %+v, candidates = %+v, want both nil", pub.Cover, pub.CoverCandidates)
	}
}

func TestManifestPathsResolveRelativeToPackage(t *testing.T) {
	pub, warnings := readBook(t, epubtest.Book{
		PackagePath: "content/book.opf",
		Title:       "Nested Package",
		Covers: []epubtest.CoverSpec{{
			ID:     "cover",
			Path:   "../images/cover.jpg",
			Method: "cover-image",
		}},
	})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if pub.Cover == nil || pub.Cover.Path != "images/cover.jpg" || pub.Cover.Href != "../images/cover.jpg" {
		t.Fatalf("cover = %+v", pub.Cover)
	}
}

func TestUnsafeManifestCoverIsRejected(t *testing.T) {
	pub, warnings := readBook(t, epubtest.Book{
		Title: "Escape",
		Covers: []epubtest.CoverSpec{{
			ID:     "cover",
			Path:   "../../secret.jpg",
			Method: "cover-image",
		}},
	})
	if len(warnings) != 1 || !strings.Contains(warnings[0], "unsafe") {
		t.Fatalf("warnings = %v", warnings)
	}
	if pub.Cover != nil {
		t.Fatalf("cover = %+v, want nil", pub.Cover)
	}
}

func TestDecoyOPFAndMultipleRenditions(t *testing.T) {
	decoyOPF := `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Decoy Title</dc:title></metadata></package>`

	pub, warnings := readBook(t, epubtest.Book{
		Title:       "Real Title",
		PackagePath: "OEBPS/real.opf",
		ExtraFiles:  []epubtest.File{{Name: "OEBPS/decoy.opf", Body: decoyOPF}},
		ExtraRootfiles: []epubtest.Rootfile{
			{FullPath: "OEBPS/decoy.opf", MediaType: "image/jpeg"},
		},
	})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if pub.Title != "Real Title" {
		t.Fatalf("title = %q", pub.Title)
	}

	pub, warnings = readBook(t, epubtest.Book{
		Title:       "Primary Title",
		PackagePath: "OEBPS/primary.opf",
		ExtraFiles:  []epubtest.File{{Name: "OEBPS/alternate.opf", Body: decoyOPF}},
		ExtraRootfiles: []epubtest.Rootfile{
			{FullPath: "OEBPS/alternate.opf", MediaType: "application/oebps-package+xml"},
		},
	})
	if len(warnings) != 1 || !strings.Contains(warnings[0], "multiple") || !strings.Contains(warnings[0], "rendition") {
		t.Fatalf("warnings = %v", warnings)
	}
	if pub.Title != "Primary Title" {
		t.Fatalf("title = %q", pub.Title)
	}
}

func TestDanglingRefinementWarns(t *testing.T) {
	opf := `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Book</dc:title><meta refines="#missing" property="file-as">Book, The</meta></metadata></package>`
	container := `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`
	data := makeZip(t, []zipEntry{
		{name: "META-INF/container.xml", body: container},
		{name: "book.opf", body: opf},
	})
	pub, warnings, err := epub.Read(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if pub.Title != "Book" {
		t.Fatalf("title = %q", pub.Title)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "missing") {
		t.Fatalf("warnings = %v", warnings)
	}
}
