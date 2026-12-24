package library

import (
	"strings"
	"unicode"
)

// SearchInputs holds normalized, case-folded, accent-insensitive values for
// one edition. No search endpoint consumes these yet; they are the stable
// inputs later slices will query.
type SearchInputs struct {
	Titles      []string
	People      []string
	Series      []string
	Identifiers []string
	Subjects    []string
	Filename    string
	Text        string
}

// NormalizeText folds text for substring matching: case is lowered, common
// Latin accents and ligatures are folded to ASCII, combining marks are
// dropped, and runs of whitespace collapse to one space.
func NormalizeText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	pendingSpace := false
	for _, r := range s {
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if unicode.IsSpace(r) {
			if b.Len() > 0 {
				pendingSpace = true
			}
			continue
		}
		folded := foldRune(r)
		if folded == "" {
			continue
		}
		if pendingSpace && b.Len() > 0 {
			b.WriteByte(' ')
		}
		pendingSpace = false
		b.WriteString(folded)
	}
	return b.String()
}

func foldRune(r rune) string {
	if folded, ok := accentFold[r]; ok {
		return folded
	}
	return string(unicode.ToLower(r))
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

var accentFold = func() map[rune]string {
	folds := make(map[rune]string, 320)
	add := func(folded, runes string) {
		for _, r := range runes {
			folds[r] = folded
		}
	}
	add("a", "ÀÁÂÃÄÅàáâãäåĀāĂăĄąǍǎǞǟǠǡǺǻȀȁȂȃ")
	add("ae", "ÆæǢǣǼǽ")
	add("b", "ƁƀƂƃ")
	add("c", "ÇçĆćĈĉĊċČčƇƈ")
	add("d", "ÐðĎďĐđƉƊƋƌ")
	add("dz", "Ǳǲǳ")
	add("e", "ÈÉÊËèéêëĒēĔĕĖėĘęĚěƎƏƐǝȄȅȆȇ")
	add("f", "Ƒƒ")
	add("g", "ĜĝĞğĠġĢģƓƔǤǥǦǧǴǵ")
	add("h", "ĤĥĦħǶ")
	add("i", "ÌÍÎÏìíîïĨĩĪīĬĭĮįİıƖƗǏǐȈȉȊȋ")
	add("ij", "Ĳĳ")
	add("j", "Ĵĵǰ")
	add("k", "ĶķĸƘƙǨǩ")
	add("l", "ĹĺĻļĽľĿŀŁłƚƛ")
	add("m", "Ɯ")
	add("n", "ÑñŃńŅņŇňŉŊŋƝƞǸǹ")
	add("o", "ÒÓÔÕÖØòóôõöøŌōŎŏŐőƠơƟƢƣǑǒǪǫǬǭǾǿȌȍȎȏ")
	add("oe", "Œœ")
	add("p", "Ƥƥ")
	add("r", "ŔŕŖŗŘřƦȐȑȒȓ")
	add("s", "ŚśŜŝŞşŠšſƧƨƩƪȘș")
	add("t", "ŢţŤťŦŧƫƬƭƮȚț")
	add("th", "Þþ")
	add("u", "ÙÚÛÜùúûüŨũŪūŬŭŮůŰűŲųƯưƱǓǔǕǖǗǘǙǚǛǜȔȕȖȗ")
	add("v", "Ʋ")
	add("w", "ŴŵǷ")
	add("y", "ÝýÿŶŷŸƳƴ")
	add("z", "ŹźŻżŽžƵƶƷƸƹƺǮǯ")
	add("ss", "ß")
	return folds
}()
