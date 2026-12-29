package bookagent

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestShortlistExtensionIsCaseInsensitive(t *testing.T) {
	for _, filename := range []string{"Book.epub", "Book.EPUB", "Book.ePub", "Book.EpUb"} {
		var r Records
		if err := r.Parse("shortlist", []byte("filename,note\n"+filename+",note\n")); err != nil {
			t.Fatalf("Parse rejected %q: %v", filename, err)
		}
		if !r.Shortlist[filename] {
			t.Fatalf("shortlist missing exact filename %q: %v", filename, r.Shortlist)
		}
		for existing := range r.Shortlist {
			if existing != filename {
				t.Fatalf("shortlist changed filename %q to %q", filename, existing)
			}
		}
	}
	var r Records
	if err := r.Parse("shortlist", []byte("filename,note\nBook.EPUB,upper\n")); err != nil {
		t.Fatal(err)
	}
	if !r.Shortlist["Book.EPUB"] || r.Shortlist["Book.epub"] || r.Shortlist["book.EPUB"] {
		t.Fatalf("shortlist lookup is not exact and case-sensitive: %v", r.Shortlist)
	}
}

func TestShortlistRejectsInvalidNames(t *testing.T) {
	for _, filename := range []string{"", "Book", "Book.txt", "Book.epub.txt", "Book.", "dir/Book.EPUB", "dir\\Book.EPUB"} {
		var r Records
		data := "filename,note\n" + filename + ",note\n"
		if err := r.Parse("shortlist", []byte(data)); err == nil {
			t.Fatalf("Parse accepted invalid shortlist filename %q", filename)
		}
		if r.Shortlist != nil {
			t.Fatalf("failed parse retained shortlist for %q", filename)
		}
	}
}

func TestReadingDatesRejectYearZero(t *testing.T) {
	for kind, data := range map[string]string{
		"history":   "title,author,publication_year,isbn,date_read\nT,A,,,1/1/0000\n",
		"set-aside": "title,author,isbn,date_stopped,reason\nT,A,,1/1/0000,reason\n",
		"ratings":   "title,author,rating,rated_on\nT,A,4,1/1/0000\n",
	} {
		var r Records
		if err := r.Parse(kind, []byte(data)); err == nil {
			t.Fatalf("%s accepted year 0000", kind)
		}
		if len(r.History) != 0 || len(r.Stopped) != 0 || len(r.Ratings) != 0 {
			t.Fatalf("%s retained partial records after year 0000: %+v", kind, r)
		}
	}
}

func TestReadingEventLimit(t *testing.T) {
	formats := map[string]struct{ header, row string }{
		"history":   {"title,author,publication_year,isbn,date_read\n", "T%d,A,,,\n"},
		"set-aside": {"title,author,isbn,date_stopped,reason\n", "T%d,A,,,\n"},
		"ratings":   {"title,author,rating,rated_on\n", "T%d,A,4,\n"},
		"shortlist": {"filename,note\n", "Book%d.epub,note\n"},
	}
	build := func(header, row string, count int) []byte {
		var b strings.Builder
		b.WriteString(header)
		for i := 0; i < count; i++ {
			fmt.Fprintf(&b, row, i)
		}
		return []byte(b.String())
	}
	for kind, format := range formats {
		t.Run(kind, func(t *testing.T) {
			var records Records
			if err := records.Parse(kind, build(format.header, format.row, maxReadingEvents)); err != nil {
				t.Fatalf("at limit: %v", err)
			}
			if kind == "shortlist" && len(records.Shortlist) != maxReadingEvents {
				t.Fatalf("shortlist entries = %d, want %d", len(records.Shortlist), maxReadingEvents)
			}
			if err := records.Parse(kind, build(format.header, format.row, maxReadingEvents+1)); err == nil {
				t.Fatalf("accepted %d rows", maxReadingEvents+1)
			}
		})
	}
}

func TestEventIndexCandidatesMatchBruteForce(t *testing.T) {
	const sharedISBN = "9780441172719"
	aliases, err := ParseAliases([]byte(`[
		{"evidence":"Reviewed","reviewed_on":"2026-12-24",
		 "left":{"title":"Old Title","author":"Old Author"},
		 "right":{"title":"New Title","author":"New Author"}}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	events := []Event{
		{Work: NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, nil)},
		{Work: NewIdentity([]string{"The Hobbit: A Novel"}, []string{"J.R.R. Tolkien"}, nil)},
		{Work: NewIdentity([]string{"Different"}, []string{"Someone"}, []string{sharedISBN})},
		{Work: NewIdentity([]string{"Dune"}, []string{"Brian Herbert"}, []string{sharedISBN})},
		{Work: NewIdentity([]string{"Old Title"}, []string{"Old Author"}, nil)},
		{Work: NewIdentity([]string{"New Title"}, []string{"New Author"}, nil)},
		{Work: NewIdentity([]string{"Emma"}, []string{"Jane Austen"}, nil)},
		{Work: NewIdentity([]string{"Dune"}, nil, nil)},
		{Work: NewIdentity(nil, nil, []string{"9780306406158"})},
	}
	index := NewEventIndex(events)
	works := []Identity{
		NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, nil),
		NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, []string{sharedISBN}),
		NewIdentity([]string{"New Title"}, []string{"New Author"}, nil),
		NewIdentity([]string{"Dune", "The Hobbit: A Novel"}, []string{"Frank Herbert", "Jane Austen"}, nil),
		NewIdentity([]string{"Old Title"}, []string{"Nobody", "Old Author", "Another"}, nil),
		NewIdentity([]string{"Unrelated", "New Title", "Another"}, []string{"New Author"}, nil),
		Identity{},
	}
	for wi, work := range works {
		candidates := index.Candidates(work, aliases)
		found := make(map[int]bool, len(candidates))
		for i, position := range candidates {
			if position < 0 || position >= len(events) || (i > 0 && position <= candidates[i-1]) {
				t.Fatalf("work %d candidates are unsorted or invalid: %v", wi, candidates)
			}
			found[position] = true
			if Match(work, events[position].Work, aliases) == None {
				t.Errorf("work %d candidate %d does not match", wi, position)
			}
		}
		for ei, event := range events {
			matched := Match(work, event.Work, aliases) != None
			if matched != found[ei] {
				t.Errorf("work %d event %d: brute force match=%v, indexed candidate=%v", wi, ei, matched, found[ei])
			}
		}
	}
}

func TestEventIndexCandidatesFastPaths(t *testing.T) {
	const sharedISBN = "9780441172719"
	single := NewEventIndex([]Event{
		{Work: NewIdentity(nil, nil, []string{sharedISBN})},
		{Work: NewIdentity(nil, nil, []string{sharedISBN})},
	})
	work := NewIdentity(nil, nil, []string{sharedISBN})
	if got := single.Candidates(work, Aliases{}); !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("single-bucket candidates = %v, want [0 1]", got)
	}
	if got := NewEventIndex(nil).Candidates(work, Aliases{}); got != nil {
		t.Fatalf("empty-index candidates = %v, want nil", got)
	}
	if got := single.Candidates(Identity{}, Aliases{}); got != nil {
		t.Fatalf("empty-work candidates = %v, want nil", got)
	}

	deduped := NewEventIndex([]Event{
		{Work: NewIdentity([]string{"Dune"}, nil, nil)},
		{Work: NewIdentity([]string{"Dune"}, nil, nil)},
	})
	if got := deduped.Candidates(NewIdentity([]string{"Dune"}, nil, nil), Aliases{}); !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("deduplicated candidates = %v, want [0 1]", got)
	}

	aliases, err := ParseAliases([]byte(`[
		{"evidence":"Reviewed","reviewed_on":"2026-12-24",
		 "left":{"title":"Old Title","author":"Old Author"},
		 "right":{"title":"New Title","author":"New Author"}}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	aliasIndex := NewEventIndex([]Event{{Work: NewIdentity([]string{"Old Title"}, []string{"Old Author"}, nil)}})
	aliasWork := NewIdentity([]string{"New Title"}, []string{"New Author"}, nil)
	if got := aliasIndex.Candidates(aliasWork, aliases); !slices.Equal(got, []int{0}) {
		t.Fatalf("alias-only candidates = %v, want [0]", got)
	}
}

func TestRatingsRejectNormalizedDuplicates(t *testing.T) {
	const header = "title,author,rating,rated_on\n"
	for _, tc := range []struct {
		name string
		rows string
	}{
		{
			name: "case",
			rows: "Dune,Frank Herbert,4,1/1/2020\nDUNE,Frank Herbert,5,1/2/2020\n",
		},
		{
			name: "author name order",
			rows: "Dune,\"Herbert, Frank\",4,1/1/2020\nDune,\"Frank Herbert\",5,1/2/2020\n",
		},
		{
			name: "whitespace",
			rows: "\"Dune\",\"Frank Herbert\",4,1/1/2020\n\"  Dune  \",\"  Frank   Herbert  \",5,1/2/2020\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r Records
			if err := r.Parse("ratings", []byte(header+tc.rows)); err == nil {
				t.Fatal("Parse accepted normalized duplicate ratings")
			}
			if r.Ratings != nil {
				t.Fatalf("failed parse retained ratings: %+v", r.Ratings)
			}
		})
	}
}

func TestRatingsKeepDistinctWorks(t *testing.T) {
	data := "title,author,rating,rated_on\n" +
		"Dune,Frank Herbert,4,1/1/2020\n" +
		"Dune,Brian Herbert,5,1/2/2020\n" +
		"Emma,Jane Austen,3,1/3/2020\n"
	var r Records
	if err := r.Parse("ratings", []byte(data)); err != nil {
		t.Fatal(err)
	}
	if len(r.Ratings) != 3 || r.Ratings[0].Rating != 4 || r.Ratings[1].Rating != 5 || r.Ratings[2].Rating != 3 {
		t.Fatalf("ratings = %+v", r.Ratings)
	}
}

func TestReadingFormats(t *testing.T) {
	var r Records
	for kind, data := range map[string]string{
		"history":   "\ufefftitle,author,publication_year,isbn,date_read,,\nNorth,A,,,01/02/2020,,\nNorth,A,,,,,\n",
		"shortlist": "filename,note\n",
		"set-aside": "title,author,isbn,date_stopped,reason\nSouth,B,,2/3/2024,private\n",
		"ratings":   "title,author,rating,rated_on\nWest,C,4,12/31/2023\n",
	} {
		if err := r.Parse(kind, []byte(data)); err != nil {
			t.Fatal(kind, err)
		}
	}
	if len(r.History) != 2 || r.History[0].Date != "2020-01-02" || r.History[1].Date != "" || r.Stopped[0].Date != "2024-02-03" || r.Ratings[0].Rating != 4 || len(r.Shortlist) != 0 {
		t.Fatal("wrong records")
	}
	for kind, data := range map[string][]string{
		"history":   {"title,author,publication_year,isbn,date_read\nT,A,,,02/30/2023", "title,author,publication_year,isbn,date_read\nT,A,,", "title,author,publication_year,isbn,date_read,title"},
		"shortlist": {"filename,note\n../a.epub,x", "filename,note\na.epub,x\na.epub,y", "filename,note\nx.epub,\"partial"},
		"ratings":   {"title,author,rating,rated_on\nA,B,6,", "title,author,rating,rated_on\nA,B,4,\nA,B,1,"},
		"set-aside": {"title,reason\nA,x"},
	} {
		for _, bad := range data {
			if r.Parse(kind, []byte(bad)) == nil {
				t.Fatal(kind, bad)
			}
		}
	}
}
