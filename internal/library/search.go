package library

import (
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var textFold = cases.Fold()

// SearchInputs holds normalized, case-folded, accent-insensitive values for
// one edition, shared by catalog search and filtering.
type SearchInputs struct {
	Titles      []string
	People      []string
	Series      []string
	Identifiers []string
	Subjects    []string
	Filename    string
	Text        string
}

// NormalizeText folds text for substring matching and sort keys: NFKD
// compatibility normalization and full Unicode case folding are followed by
// stripping combining marks and collapsing whitespace. The transliteration
// table restores extended Latin letters that NFKD does not fold to ASCII.
func NormalizeText(s string) string {
	if s == "" {
		return ""
	}
	s = compatibilityFold.Replace(s)
	folded := norm.NFKD.String(textFold.String(s))
	var b strings.Builder
	b.Grow(len(folded))
	pendingSpace := false
	for _, r := range folded {
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if unicode.IsSpace(r) {
			if b.Len() > 0 {
				pendingSpace = true
			}
			continue
		}
		if pendingSpace && b.Len() > 0 {
			b.WriteByte(' ')
		}
		pendingSpace = false
		if replacement, ok := transliterations[r]; ok {
			b.WriteString(replacement)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// canonicalName canonicalizes and fully case-folds a name while preserving
// accents and collapsing runs of whitespace.
func canonicalName(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return norm.NFC.String(textFold.String(norm.NFC.String(s)))
}

func compactIdentifier(s string) string {
	normalized := NormalizeText(s)
	var b strings.Builder
	b.Grow(len(normalized))
	for _, r := range normalized {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func buildSearchInputs(pub *Publication) SearchInputs {
	var out SearchInputs
	add := func(dst *[]string, raw string) {
		text := NormalizeText(raw)
		if text == "" {
			return
		}
		for _, existing := range *dst {
			if existing == text {
				return
			}
		}
		*dst = append(*dst, text)
	}

	add(&out.Titles, pub.Title)
	for _, title := range pub.Titles {
		add(&out.Titles, title.Text)
		add(&out.Titles, title.FileAs)
		for _, alternate := range title.AlternateScripts {
			add(&out.Titles, alternate.Text)
		}
	}
	for _, creator := range pub.Creators {
		add(&out.People, creator)
	}
	for _, contributor := range pub.Contributors {
		add(&out.People, contributor)
	}
	for _, person := range pub.People {
		add(&out.People, person.Name)
		add(&out.People, person.FileAs)
		for _, alternate := range person.AlternateNames {
			add(&out.People, alternate.Text)
		}
	}
	for _, membership := range pub.Series {
		add(&out.Series, membership.Name)
	}
	for _, identifier := range pub.Identifiers {
		add(&out.Identifiers, identifier.Value)
		if compact := compactIdentifier(identifier.Value); compact != "" {
			add(&out.Identifiers, compact)
		}
	}
	for _, subject := range pub.Subjects {
		add(&out.Subjects, subject)
	}
	out.Filename = NormalizeText(pub.Filename)

	var parts []string
	seen := make(map[string]bool)
	appendValues := func(values ...string) {
		for _, value := range values {
			if value == "" || seen[value] {
				continue
			}
			seen[value] = true
			parts = append(parts, value)
		}
	}
	appendValues(out.Titles...)
	appendValues(out.People...)
	appendValues(out.Series...)
	appendValues(out.Identifiers...)
	appendValues(out.Subjects...)
	appendValues(out.Filename)
	out.Text = strings.Join(parts, "\n")
	return out
}

// compatibilityFold preserves historical accentFold mappings for characters
// whose NFKD compatibility decomposition differs: ŉ decomposes to ʼn and
// Ŀ/ŀ decompose to l·, while accentFold folded each to a single ASCII letter.
var compatibilityFold = strings.NewReplacer("ŉ", "n", "Ŀ", "l", "ŀ", "l")

// transliterations covers extended Latin letters that NFKD does not decompose
// to ASCII. Keys are full case-folded lowercase forms; NFKD and case folding
// already handle accented letters, ligatures with compatibility mappings,
// sharp-s, final sigma, and long s.
var transliterations = map[rune]string{
	'æ': "ae",
	'œ': "oe",
	'ɓ': "b", 'ƀ': "b", 'ƃ': "b",
	'ƈ': "c",
	'ɖ': "d", 'ɗ': "d", 'ƌ': "d", 'đ': "d", 'ð': "d",
	'ə': "e", 'ɛ': "e", 'ǝ': "e",
	'ƒ': "f",
	'ɠ': "g", 'ɣ': "g", 'ǥ': "g",
	'ƕ': "h", 'ħ': "h",
	'ɩ': "i", 'ɨ': "i", 'ı': "i",
	'ƙ': "k", 'ĸ': "k",
	'ƚ': "l", 'ƛ': "l", 'ł': "l",
	'ɯ': "m",
	'ɲ': "n", 'ƞ': "n", 'ŋ': "n",
	'ɵ': "o", 'ƣ': "o", 'ø': "o",
	'ƥ': "p",
	'ʀ': "r",
	'ƨ': "s", 'ʃ': "s", 'ƪ': "s",
	'ƫ': "t", 'ƭ': "t", 'ʈ': "t", 'ŧ': "t",
	'þ': "th",
	'ʊ': "u",
	'ʋ': "v",
	'ƿ': "w",
	'ƴ': "y",
	'ƶ': "z", 'ʒ': "z", 'ƹ': "z", 'ƺ': "z",
}
