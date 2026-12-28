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
// stripping combining marks and collapsing whitespace. A small transliteration
// set handles Latin letters that NFKD does not decompose.
func NormalizeText(s string) string {
	if s == "" {
		return ""
	}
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

// transliterations covers common Latin letters that NFKD does not
// decompose. Full case folding already maps sharp-s and final sigma.
var transliterations = map[rune]string{
	'æ': "ae", 'ǣ': "ae", 'ǽ': "ae",
	'œ': "oe",
	'ø': "o", 'ǿ': "o",
	'ł': "l",
	'đ': "d", 'ð': "d",
	'ħ': "h",
	'ı': "i",
	'ĸ': "k",
	'ŋ': "n",
	'ŧ': "t",
	'þ': "th",
	'ə': "e", 'ɛ': "e", 'ǝ': "e",
}
