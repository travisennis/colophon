package bookagent

import "testing"

func TestCatalogParity(t *testing.T) {
	aliases, err := ParseAliases([]byte(`[
 {"left":{"title":"North","author":"A"},"right":{"title":"South","author":"B"},"reviewed_on":"2024-01-01","evidence":"private"},
 {"left":{"title":"South","author":"B"},"right":{"title":"East","author":"C"},"reviewed_on":"2024-01-01","evidence":"private"}
 ]`))
	if err != nil {
		t.Fatal(err)
	}
	record := func(title, author, id string) Identity {
		return NewIdentity([]string{title}, []string{author}, []string{id})
	}
	for _, tc := range []struct {
		name string
		a, b Identity
		want Strength
	}{
		{"series", record("North (Orbit #2)", "Marin, Zoë", ""), record("North: A Novel", "Zoe Marin", ""), Confirmed},
		{"title variant", record("The North_Trial", "A", ""), record("North; an essay", "A", ""), Confirmed},
		{"different creator", record("North", "A", ""), record("North", "B", ""), Possible},
		{"reviewed", record("North", "A", ""), record("South", "B", ""), Confirmed},
		{"no transitive match", record("North", "A", ""), record("East", "C", ""), None},
		{"isbn conflict over reviewed pair", record("North", "A", "0-306-40615-2"), record("South", "B", "urn:isbn:9780306406157"), Possible},
		{"isbn only", record("", "", "0-306-40615-2"), record("South", "B", "urn:isbn:9780306406157"), Confirmed},
		{"invalid isbn", record("", "", "9780306406151"), record("South", "B", "9780306406151"), None},
		{"unicode", record("Ｓｔｒａße", "Zoë", ""), record("Strasse", "Zoe", ""), Confirmed},
		{"non Latin", record("한국", "作者", ""), record("한국", "作者", ""), Confirmed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if Match(tc.a, tc.b, aliases) != tc.want || Match(tc.b, tc.a, aliases) != tc.want {
				t.Fatal("asymmetric or incorrect match")
			}
		})
	}
}
