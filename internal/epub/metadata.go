package epub

import (
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// LocalizedText is a text value associated with a language.
type LocalizedText struct {
	Text     string
	Language string
}

// Title is one dc:title record with its EPUB 3 refinements and legacy
// attributes preserved.
type Title struct {
	ID               string
	Text             string
	Type             string // main, subtitle, collection, edition, expanded, ...
	Language         string
	FileAs           string
	DisplaySeq       int
	AlternateScripts []LocalizedText
}

// Person kinds.
const (
	PersonCreator     = "creator"
	PersonContributor = "contributor"
)

// Person is one dc:creator or dc:contributor record. Kind keeps creators and
// contributors separate while Role preserves the declared relator.
type Person struct {
	ID             string
	Kind           string
	Name           string
	Role           string
	RoleScheme     string
	FileAs         string
	Language       string
	AlternateNames []LocalizedText
}

// RoleLabel returns a human-readable role label for display. Unknown roles
// retain their declared value.
func (p Person) RoleLabel() string {
	code := strings.ToLower(strings.TrimSpace(p.Role))
	if code == "" {
		if p.Kind == PersonCreator {
			return "author"
		}
		return "contributor"
	}
	switch code {
	case "aut", "author", "a01":
		return "author"
	case "trl", "translator", "b06":
		return "translator"
	case "edt", "editor", "b01":
		return "editor"
	case "ill", "illustrator", "a12":
		return "illustrator"
	case "cmp", "composer":
		return "composer"
	case "nrt", "narrator":
		return "narrator"
	case "aui":
		return "author of introduction"
	default:
		return strings.TrimSpace(p.Role)
	}
}

// DatePrecision records how much of a bibliographic date was declared.
type DatePrecision int

const (
	DatePrecisionUnknown DatePrecision = iota
	DatePrecisionYear
	DatePrecisionMonth
	DatePrecisionDay
	DatePrecisionTimestamp
)

// String returns the precision name used in diagnostics and tests.
func (p DatePrecision) String() string {
	switch p {
	case DatePrecisionYear:
		return "year"
	case DatePrecisionMonth:
		return "month"
	case DatePrecisionDay:
		return "day"
	case DatePrecisionTimestamp:
		return "timestamp"
	default:
		return "unknown"
	}
}

// Date preserves the original text and parsed precision of a dc:date value.
type Date struct {
	ID         string
	Original   string
	Year       int
	Month      int
	Day        int
	Precision  DatePrecision
	Event      string
	Instant    time.Time
	HasInstant bool
}

// Format returns the date at its declared precision without manufacturing
// missing components. Unknown values retain their original text.
func (d Date) Format() string {
	switch d.Precision {
	case DatePrecisionYear:
		return fmt.Sprintf("%04d", d.Year)
	case DatePrecisionMonth:
		return fmt.Sprintf("%04d-%02d", d.Year, d.Month)
	case DatePrecisionDay:
		return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day)
	case DatePrecisionTimestamp:
		if d.Original != "" {
			return d.Original
		}
		if d.HasInstant {
			return d.Instant.UTC().Format(time.RFC3339)
		}
		return ""
	default:
		return d.Original
	}
}

// Identifier is one dc:identifier record. Scheme retains opf:scheme or the
// identifier-type refinement value; SchemeSystem retains the refinement
// scheme attribute (for example onix:codelist5).
type Identifier struct {
	ID           string
	Value        string
	Scheme       string
	SchemeSystem string
	Primary      bool
	Work         bool
}

// Series is one collection membership. PositionRaw is preserved verbatim;
// Position is populated only for numeric decimal positions so sorting can be
// numeric while unnumbered memberships stay blank.
type Series struct {
	ID          string
	Name        string
	Type        string
	PositionRaw string
	Position    float64
	HasPosition bool
	Source      string // epub3 or calibre
}

// CompareSeriesPosition orders numeric positions ascending with unnumbered
// memberships last. Equal positions compare equal so callers can keep a
// stable order.
func CompareSeriesPosition(a, b Series) int {
	switch {
	case a.HasPosition && b.HasPosition:
		if a.Position < b.Position {
			return -1
		}
		if a.Position > b.Position {
			return 1
		}
		return 0
	case a.HasPosition:
		return -1
	case b.HasPosition:
		return 1
	default:
		return 0
	}
}

// Cover is a resolved cover reference. Path is relative to the archive root
// and has passed package-containment checks; no image bytes are read here.
type Cover struct {
	ID        string
	Path      string
	Href      string
	MediaType string
	Source    string // epub3-cover-image, epub2-cover-id, guide-cover
}

// Publication is the metadata resolved from an EPUB package document.
// Display values (Title, Creators, Contributors, Publisher, Language,
// Description, PublicationDate) are derived from the ordered source records
// and kept separately.
type Publication struct {
	Title           string
	Creators        []string
	Contributors    []string
	Publisher       string
	Language        string
	Description     string
	PublicationDate *Date

	Titles            []Title
	People            []Person
	Dates             []Date
	Identifiers       []Identifier
	PrimaryIdentifier string
	WorkReferences    []string
	Series            []Series
	Publishers        []string
	Languages         []string
	Rights            []string
	Subjects          []string
	Descriptions      []string
	Cover             *Cover

	TitleSort              string
	PackageVersion         string
	UniqueIdentifier       string
	PackageModified        string
	PackageModifiedTime    time.Time
	HasPackageModifiedTime bool
}

func parseDateValue(text string) (Date, bool) {
	original := strings.TrimSpace(text)
	d := Date{Original: original}
	if original == "" {
		return d, false
	}
	if t, err := time.Parse(time.RFC3339Nano, original); err == nil {
		d.Precision = DatePrecisionTimestamp
		d.Year = t.Year()
		d.Month = int(t.Month())
		d.Day = t.Day()
		d.Instant = t
		d.HasInstant = true
		return d, true
	}

	parts := strings.Split(original, "-")
	if len(parts) < 1 || len(parts) > 3 || len(parts[0]) != 4 || !allDigits(parts[0]) {
		return d, false
	}
	year, err := strconv.Atoi(parts[0])
	if err != nil {
		return d, false
	}
	switch len(parts) {
	case 1:
		d.Year = year
		d.Precision = DatePrecisionYear
		return d, true
	case 2:
		if len(parts[1]) != 2 || !allDigits(parts[1]) {
			return d, false
		}
		month, _ := strconv.Atoi(parts[1])
		if month < 1 || month > 12 {
			return d, false
		}
		d.Year = year
		d.Month = month
		d.Precision = DatePrecisionMonth
		return d, true
	case 3:
		if len(parts[1]) != 2 || len(parts[2]) != 2 || !allDigits(parts[1]) || !allDigits(parts[2]) {
			return d, false
		}
		month, _ := strconv.Atoi(parts[1])
		day, _ := strconv.Atoi(parts[2])
		if month < 1 || month > 12 || day < 1 || day > daysInMonth(year, month) {
			return d, false
		}
		d.Year = year
		d.Month = month
		d.Day = day
		d.Precision = DatePrecisionDay
		return d, true
	default:
		return d, false
	}
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func daysInMonth(year, month int) int {
	switch month {
	case 1, 3, 5, 7, 8, 10, 12:
		return 31
	case 4, 6, 9, 11:
		return 30
	case 2:
		if year%4 == 0 && (year%100 != 0 || year%400 == 0) {
			return 29
		}
		return 28
	default:
		return 0
	}
}

func parseSeriesPosition(raw string) (float64, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return 0, false
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}
	return value, true
}

// plainText converts an untrusted description string into display text. Markup
// is reduced to text, script and style contents are dropped and whitespace is
// collapsed.
func plainText(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	s = html.UnescapeString(s)
	if strings.ContainsRune(s, '<') && strings.ContainsRune(s, '>') {
		s = stripTags(s)
	}
	return strings.Join(strings.Fields(s), " ")
}

func stripTags(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	skipDepth := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c != '<' {
			if skipDepth == 0 {
				b.WriteByte(c)
			}
			i++
			continue
		}
		relEnd := strings.IndexByte(s[i+1:], '>')
		if relEnd < 0 {
			if skipDepth == 0 {
				b.WriteByte(c)
			}
			i++
			continue
		}
		rawTag := s[i+1 : i+1+relEnd]
		trimmed := strings.TrimSpace(rawTag)
		if trimmed == "" || !(isASCIILetter(trimmed[0]) || trimmed[0] == '/' || trimmed[0] == '!' || trimmed[0] == '?') {
			if skipDepth == 0 {
				b.WriteByte(c)
			}
			i++
			continue
		}
		i += relEnd + 2
		closing := strings.HasPrefix(trimmed, "/")
		selfClosing := strings.HasSuffix(trimmed, "/")
		name := trimmed
		if closing {
			name = strings.TrimSpace(strings.TrimPrefix(trimmed, "/"))
		} else if strings.HasPrefix(name, "!") || strings.HasPrefix(name, "?") {
			continue
		}
		if idx := strings.IndexAny(name, " \t\r\n/"); idx >= 0 {
			name = name[:idx]
		}
		name = strings.ToLower(name)
		if name == "script" || name == "style" {
			if closing {
				if skipDepth > 0 {
					skipDepth--
				}
			} else if !selfClosing {
				skipDepth++
			}
			continue
		}
		if skipDepth == 0 && isBlockTag(name) {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

func isASCIILetter(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func isBlockTag(name string) bool {
	switch name {
	case "br", "p", "div", "li", "ul", "ol", "tr", "td", "th", "table",
		"blockquote", "section", "article", "header", "footer", "hr", "pre",
		"h1", "h2", "h3", "h4", "h5", "h6":
		return true
	default:
		return false
	}
}

// looksLikeWork reports whether a scheme string designates a work reference.
func looksLikeWork(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	if lower == "" {
		return false
	}
	if strings.HasPrefix(lower, "urn:work:") || strings.HasPrefix(lower, "work:") {
		return true
	}
	for _, field := range strings.FieldsFunc(lower, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		switch field {
		case "work", "workid", "workkey":
			return true
		}
	}
	return false
}
