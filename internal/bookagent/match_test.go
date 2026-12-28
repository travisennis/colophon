package bookagent

import (
	"fmt"
	"strings"
	"testing"
)

func TestNormalizedMirrorsNFKDAndCaseFolding(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"Café & Thé", "cafe the"},
		{"Brontë", "bronte"},
		{"Cafe\u0301", "cafe"},
		{"Straße", "strasse"},
		{"Σίσυφος", "σισυφοσ"},
		{"ΟΔΟΣ", "οδοσ"},
		{"İstanbul", "istanbul"},
		{"ＦＯＯ", "foo"},
		{"ﬁre", "fire"},
		{"𝑝𝑦𝑡ℎ𝑜𝑛", "python"},
		{"Ⅷ", "viii"},
		{"½", "1 2"},
		{"①", "1"},
		{"Æ", "æ"},
		{"  A--B  ", "a b"},
		{"x\u034fy", "x y"},
		{"가나다", "\u1100\u1161\u1102\u1161\u1103\u1161"},
		{"ﷺ", "صلى الله عليه وسلم"},
	} {
		if got := normalized(tc.input); got != tc.want {
			t.Errorf("normalized(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestTitleAndAuthorKeys(t *testing.T) {
	for _, tc := range []struct {
		value string
		title string
		loose string
	}{
		{"The Fellowship of the Ring (The Lord of the Rings #1)", "the fellowship of the ring", "fellowship of the ring"},
		{"Dune: A Novel", "dune", "dune"},
		{"Dune: A Novel: Special", "dune a novel special", "dune"},
		{"Title :  A NOVEL", "title", "title"},
		{"Book (Series #2, Vol 1)", "book", "book"},
		{"Book (Series # 2)", "book", "book"},
		{"Book (Series 2)", "book series 2", "book"},
		{"Dune (Illustrated)", "dune illustrated", "dune"},
		{"(Series #1) Dune", "dune", "dune"},
		{"The Hobbit", "the hobbit", "hobbit"},
		{"An Apple", "an apple", "apple"},
		{"A Book", "a book", "book"},
		{"Theatre", "theatre", "theatre"},
		{"A_Book: Sub", "a book sub", "a"},
		{"The_Book: Sub", "the book sub", "the"},
		{"Dune; Messiah", "dune messiah", "dune"},
		{"  The\tBook  ", "the book", "book"},
	} {
		if got := titleKey(tc.value); got != tc.title {
			t.Errorf("titleKey(%q) = %q, want %q", tc.value, got, tc.title)
		}
		if got := looseTitleKey(tc.value); got != tc.loose {
			t.Errorf("looseTitleKey(%q) = %q, want %q", tc.value, got, tc.loose)
		}
	}
	for _, tc := range []struct {
		value string
		want  string
	}{
		{"Austen, Jane", "jane austen"},
		{"Austen, Jane, Jr", "jane jr austen"},
		{"Jane Austen", "jane austen"},
		{"García Márquez, Gabriel", "gabriel garcia marquez"},
		{"Plato", "plato"},
		{" , ", ""},
	} {
		if got := authorKey(tc.value); got != tc.want {
			t.Errorf("authorKey(%q) = %q, want %q", tc.value, got, tc.want)
		}
	}
}

func TestISBNNormalization(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"978-0-306-40615-7", "9780306406157"},
		{"0306406152", "9780306406157"},
		{"0-8044-2957-X", "9780804429573"},
		{"080442957x", "9780804429573"},
		{"URN:ISBN:978-0-306-40615-7", "9780306406157"},
		{"  urn:isbn: 978 0 306 40615 7  ", "9780306406157"},
		{"urn:isbn:9780306406157", "9780306406157"},
		{"9780306406158", ""},
		{"978-0-306-40615", ""},
		{"0804429570", ""},
		{"9780306406157x", ""},
		{"X306406157", ""},
		{"978\t0306406157", ""},
		{"", ""},
		{"  ", ""},
	} {
		if got := isbn(tc.input); got != tc.want {
			t.Errorf("isbn(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestMatchStrengthMatrix(t *testing.T) {
	const editionID = "9780441172719"
	for _, tc := range []struct {
		name        string
		left, right Identity
		aliases     Aliases
		want        Strength
	}{
		{"zero identities", Identity{}, Identity{}, Aliases{}, None},
		{"shared valid isbn only", NewIdentity(nil, nil, []string{editionID}), NewIdentity(nil, nil, []string{"978-0-441-17271-9"}), Aliases{}, Confirmed},
		{"shared isbn with matching metadata", NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, []string{editionID}), NewIdentity([]string{"Dune"}, []string{"Herbert, Frank"}, []string{editionID}), Aliases{}, Confirmed},
		{"shared isbn with missing metadata", NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, []string{editionID}), NewIdentity(nil, nil, []string{editionID}), Aliases{}, Confirmed},
		{"shared isbn conflicting authors", NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, []string{editionID}), NewIdentity([]string{"Dune"}, []string{"Brian Herbert"}, []string{editionID}), Aliases{}, Possible},
		{"shared isbn conflicting titles", NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, []string{editionID}), NewIdentity([]string{"Dune Messiah"}, []string{"Frank Herbert"}, []string{editionID}), Aliases{}, Possible},
		{"shared isbn loose title variant", NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, []string{editionID}), NewIdentity([]string{"Dune (Illustrated)"}, []string{"Frank Herbert"}, []string{editionID}), Aliases{}, Confirmed},
		{"invalid isbn ignored", NewIdentity(nil, nil, []string{"9780306406158"}), NewIdentity(nil, nil, []string{"9780306406158"}), Aliases{}, None},
		{"exact title and author", NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, nil), NewIdentity([]string{"DUNE"}, []string{"Herbert, Frank"}, nil), Aliases{}, Confirmed},
		{"loose title variant and author", NewIdentity([]string{"The Hobbit: A Novel"}, []string{"J.R.R. Tolkien"}, nil), NewIdentity([]string{"Hobbit (Illustrated)"}, []string{"Tolkien, J.R.R."}, nil), Aliases{}, Confirmed},
		{"exact title only", NewIdentity([]string{"Dune"}, nil, nil), NewIdentity([]string{"Dune"}, nil, nil), Aliases{}, Possible},
		{"loose title only", NewIdentity([]string{"The Hobbit"}, nil, nil), NewIdentity([]string{"Hobbit (Illustrated)"}, nil, nil), Aliases{}, Possible},
		{"same title different authors", NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, nil), NewIdentity([]string{"Dune"}, []string{"Brian Herbert"}, nil), Aliases{}, Possible},
		{"author only", NewIdentity(nil, []string{"Frank Herbert"}, nil), NewIdentity(nil, []string{"Herbert, Frank"}, nil), Aliases{}, None},
		{"no evidence", NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, nil), NewIdentity([]string{"Emma"}, []string{"Jane Austen"}, nil), Aliases{}, None},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Match(tc.left, tc.right, tc.aliases); got != tc.want {
				t.Fatalf("Match() = %q, want %q", got, tc.want)
			}
			if got := Match(tc.right, tc.left, tc.aliases); got != tc.want {
				t.Fatalf("symmetric Match() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMatchReviewedAliases(t *testing.T) {
	data := []byte(`[
		{"evidence":"Publisher title history","reviewed_on":"2026-12-24",
		 "left":{"title":"The Hobbit","author":"Tolkien, J.R.R."},
		 "right":{"title":"There and Back Again","author":"J.R.R. Tolkien"}},
		{"evidence":"Duplicate entry in another order","reviewed_on":"20261224",
		 "left":{"title":"There and Back Again","author":"J.R.R. Tolkien"},
		 "right":{"title":"The Hobbit","author":"Tolkien, J.R.R."}},
		{"evidence":"Unrelated pair","reviewed_on":"2026-W52-4",
		 "left":{"title":"Emma","author":"Austen, Jane"},
		 "right":{"title":"Persuasion","author":"Jane Austen"}},
		{"evidence":"Transitive-looking pair","reviewed_on":"2026W52",
		 "left":{"title":"Persuasion","author":"Jane Austen"},
		 "right":{"title":"Northanger Abbey","author":"Jane Austen"}}
	]`)
	aliases, err := ParseAliases(data)
	if err != nil {
		t.Fatal(err)
	}
	if aliases.count != 3 {
		t.Fatalf("parsed %d aliases, want 3 unique pairs", aliases.count)
	}
	hobbit := NewIdentity([]string{"The Hobbit: A Novel"}, []string{"J.R.R. Tolkien"}, nil)
	backAgain := NewIdentity([]string{"There and Back Again"}, []string{"Tolkien, J.R.R."}, nil)
	emma := NewIdentity([]string{"Emma"}, []string{"Jane Austen"}, nil)
	persuasion := NewIdentity([]string{"Persuasion"}, []string{"Jane Austen"}, nil)
	northanger := NewIdentity([]string{"Northanger Abbey"}, []string{"Jane Austen"}, nil)

	for _, pair := range [][2]Identity{{hobbit, backAgain}, {backAgain, hobbit}} {
		if got := Match(pair[0], pair[1], aliases); got != Confirmed {
			t.Fatalf("alias match = %q, want %q", got, Confirmed)
		}
	}
	if got := Match(emma, persuasion, aliases); got != Confirmed {
		t.Fatalf("Emma/Persuasion alias = %q, want %q", got, Confirmed)
	}
	if got := Match(emma, northanger, aliases); got != None {
		t.Fatalf("transitive alias must not match: got %q", got)
	}
}

func TestReviewedAliasDoesNotOverrideISBNConflict(t *testing.T) {
	aliases, err := ParseAliases([]byte(`[
		{"evidence":"Reviewed","reviewed_on":"2026-12-24",
		 "left":{"title":"Alpha","author":"Author A"},
		 "right":{"title":"Beta","author":"Author B"}}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	const shared = "9780441172719"
	left := NewIdentity([]string{"Alpha"}, []string{"Author A"}, []string{shared})
	right := NewIdentity([]string{"Beta"}, []string{"Author B"}, []string{shared})
	if got := Match(left, right, aliases); got != Possible {
		t.Fatalf("ISBN metadata conflict = %q, want %q", got, Possible)
	}
}

func TestReviewedAliasIndexUsesAllEndpointKeys(t *testing.T) {
	aliases, err := ParseAliases([]byte(`[
		{"evidence":"Reviewed","reviewed_on":"2026-12-24",
		 "left":{"title":"Old","author":"Old Author"},
		 "right":{"title":"New","author":"New Author"}}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	moreTitles := NewIdentity([]string{"Unrelated", "Old", "Another"}, []string{"Old Author", "Other"}, nil)
	moreAuthors := NewIdentity([]string{"New"}, []string{"Nobody", "New Author", "Someone"}, nil)
	if Match(moreTitles, moreAuthors, aliases) != Confirmed || Match(moreAuthors, moreTitles, aliases) != Confirmed {
		t.Fatal("alias index did not match through every title and author key")
	}
	wrongAuthor := NewIdentity([]string{"Old"}, []string{"Wrong Author"}, nil)
	if got := Match(wrongAuthor, moreAuthors, aliases); got != None {
		t.Fatalf("wrong endpoint combination matched: %q", got)
	}
}

func TestParseAliasesRejectsOversizedList(t *testing.T) {
	build := func(count int) []byte {
		var b strings.Builder
		b.WriteByte('[')
		for i := 0; i < count; i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, `{"evidence":"Reviewed","reviewed_on":"2026-12-24","left":{"title":"Left %d","author":"Author"},"right":{"title":"Right %d","author":"Author"}}`, i, i)
		}
		b.WriteByte(']')
		return []byte(b.String())
	}
	aliases, err := ParseAliases(build(maxAliases))
	if err != nil || aliases.count != maxAliases {
		t.Fatalf("at limit: count=%d err=%v", aliases.count, err)
	}
	aliases, err = ParseAliases(build(maxAliases + 1))
	if err == nil || aliases.count != 0 || aliases.neighbors != nil {
		t.Fatalf("over limit: count=%d err=%v", aliases.count, err)
	}
	var records Records
	if err := records.Parse("aliases", build(maxAliases+1)); err != errReading {
		t.Fatalf("Records.Parse error = %v, want invalid reading data", err)
	}
}

func TestAliasesZeroValueIsUsable(t *testing.T) {
	left := NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, nil)
	right := NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, nil)
	aliases := Aliases{}
	if got := Match(left, right, aliases); got != Confirmed {
		t.Fatalf("Match with empty aliases = %q, want %q", got, Confirmed)
	}
	if aliases.count != 0 {
		t.Fatal("empty aliases have entries")
	}
	if got := Match(Identity{}, Identity{}, aliases); got != None {
		t.Fatalf("zero identities = %q, want %q", got, None)
	}
}

func TestParseAliasesValidation(t *testing.T) {
	aliases, err := ParseAliases([]byte(`[]`))
	if err != nil || aliases.count != 0 || aliases.neighbors == nil {
		t.Fatalf("empty alias list: aliases=%v err=%v", aliases, err)
	}

	validEndpoint := `"left":{"title":"Alpha","author":"Author A"},"right":{"title":"Beta","author":"Author B"}`
	for _, bad := range []string{
		``,
		`null`,
		`{}`,
		`"text"`,
		`[] trailing`,
		`[null]`,
		`[{}]`,
		`[{"evidence":"x","reviewed_on":"2026-12-24",` + validEndpoint + `},null]`,
		`[{"evidence":" ","reviewed_on":"2026-12-24",` + validEndpoint + `}]`,
		`[{"evidence":1,"reviewed_on":"2026-12-24",` + validEndpoint + `}]`,
		`[{"evidence":"x","reviewed_on":" ","left":{"title":"Alpha","author":"Author A"},"right":{"title":"Beta","author":"Author B"}}]`,
		`[{"evidence":"x","reviewed_on":"2026-02-30",` + validEndpoint + `}]`,
		`[{"evidence":"x","reviewed_on":"2026-13-01",` + validEndpoint + `}]`,
		`[{"evidence":"x","reviewed_on":"0000-01-01",` + validEndpoint + `}]`,
		`[{"evidence":"x","reviewed_on":"2026-2-4",` + validEndpoint + `}]`,
		`[{"evidence":"x","reviewed_on":"2026-12-24T00:00:00",` + validEndpoint + `}]`,
		`[{"evidence":"x","reviewed_on":"2026-12-24 ",` + validEndpoint + `}]`,
		`[{"evidence":"x","reviewed_on":"2026-W54-1",` + validEndpoint + `}]`,
		`[{"evidence":"x","reviewed_on":"2024-W53-7",` + validEndpoint + `}]`,
		`[{"evidence":"x","reviewed_on":"2026-W52-8",` + validEndpoint + `}]`,
		`[{"evidence":"x","reviewed_on":"2026-12-24","left":null,"right":{"title":"Beta","author":"Author B"}}]`,
		`[{"evidence":"x","reviewed_on":"2026-12-24","left":[],"right":{"title":"Beta","author":"Author B"}}]`,
		`[{"evidence":"x","reviewed_on":"2026-12-24","left":{"title":"Alpha"},"right":{"title":"Beta","author":"Author B"}}]`,
		`[{"evidence":"x","reviewed_on":"2026-12-24","left":{"title":"Alpha","author":" "},"right":{"title":"Beta","author":"Author B"}}]`,
		`[{"evidence":"x","reviewed_on":"2026-12-24","left":{"title":"!!!","author":"Author A"},"right":{"title":"Beta","author":"Author B"}}]`,
		`[{"evidence":"x","reviewed_on":"2026-12-24","left":{"title":"Alpha","author":"Author A"}}]`,
		`[{"evidence":"x","reviewed_on":"2026-12-24","left":{"title":"Alpha","author":"Author A"},"right":{"title":"Alpha: A Novel","author":"AUTHOR A"}}]`,
		`[{"evidence":"x","reviewed_on":"not-a-date",` + validEndpoint + `}]`,
		"[]\xff",
	} {
		aliases, err := ParseAliases([]byte(bad))
		if err == nil {
			t.Errorf("accepted malformed aliases %q", bad)
		}
		if aliases.count != 0 || aliases.neighbors != nil {
			t.Errorf("returned partial aliases for %q", bad)
		}
	}

	// Extra object fields are ignored, as in the reviewed source format.
	if aliases, err := ParseAliases([]byte(`[{"note":"extra","evidence":"Reviewed","reviewed_on":"2026-12-24",` + validEndpoint + `,"id":7}]`)); err != nil || aliases.count != 1 {
		t.Fatalf("valid alias with extra fields: aliases=%d err=%v", aliases.count, err)
	}
}

func TestParseAliasesRejectsWrongEndpointShape(t *testing.T) {
	for _, bad := range []string{
		strings.Replace(`[{"evidence":"x","reviewed_on":"2026-12-24","left":{"title":"Alpha","author":"Author A"},"right":{"title":"Beta","author":"Author B"}}]`, `"left":`, `"left":"Alpha",`, 1),
		strings.Replace(`[{"evidence":"x","reviewed_on":"2026-12-24","left":{"title":"Alpha","author":"Author A"},"right":{"title":"Beta","author":"Author B"}}]`, `"right":{"title":"Beta","author":"Author B"}`, `"right":[]`, 1),
	} {
		if aliases, err := ParseAliases([]byte(bad)); err == nil || aliases.count != 0 {
			t.Fatalf("accepted wrong endpoint shape %q", bad)
		}
	}
}
