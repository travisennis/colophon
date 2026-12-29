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
	CoverCandidates   []Cover // safe candidates in preference order; Cover is the first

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
// collapsed. Markup is stripped before character references are decoded so
// encoded text such as "&lt;" is not mistaken for a tag.
func plainText(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	if strings.IndexByte(s, '<') >= 0 {
		s = stripTags(s)
	}
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

// stripTags removes HTML-like markup in a single linear pass. It recognizes
// quoted attributes, comments, declarations, CDATA, and raw script/style text.
// Anything that does not begin a real construct is kept as literal text.
func stripTags(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	scanner := htmlScanner{s: s}
	for {
		tok, ok := scanner.next()
		if !ok {
			break
		}
		switch tok.kind {
		case htmlTextToken:
			b.WriteString(s[tok.start:tok.end])
		case htmlCommentToken:
			// Comments are dropped.
		case htmlCDATAToken:
			b.WriteString(s[tok.dataStart:tok.dataEnd])
			if !tok.closed {
				return b.String()
			}
		case htmlDeclarationToken:
			if !tok.closed {
				// Preserve an unclosed declaration or processing instruction
				// rather than dropping the remaining text.
				b.WriteString(s[tok.start:])
				return b.String()
			}
		case htmlEndTagToken:
			if !tok.closed {
				// Preserve an unclosed tag-like prefix rather than dropping the
				// remaining text.
				b.WriteString(s[tok.start:])
				return b.String()
			}
			if isBlockTag(tok.name) {
				b.WriteByte(' ')
			}
		case htmlStartTagToken:
			if !tok.closed {
				// Preserve an unclosed tag-like prefix rather than dropping the
				// remaining text.
				b.WriteString(s[tok.start:])
				return b.String()
			}
			if !tok.selfClosing && (tok.name == "script" || tok.name == "style") {
				scanner.pos = skipRawElement(s, tok.end, tok.name)
				continue
			}
			if isBlockTag(tok.name) {
				b.WriteByte(' ')
			}
		}
	}
	return b.String()
}

// htmlTokenKind identifies a tolerant markup token. The tokenizer is shared by
// plain-text extraction and the HTML cover-document fallback so both apply the
// same comment, declaration, CDATA, and tag rules.
type htmlTokenKind uint8

const (
	htmlTextToken htmlTokenKind = iota
	htmlCommentToken
	htmlCDATAToken
	htmlDeclarationToken
	htmlStartTagToken
	htmlEndTagToken
)

// htmlToken is one source range and its decoded structural details. CDATA
// tokens use dataStart/dataEnd for the payload; tag tokens carry the lowercase
// name and, when requested, their attributes.
type htmlToken struct {
	kind        htmlTokenKind
	start       int
	end         int
	dataStart   int
	dataEnd     int
	name        string
	attrs       map[string]string
	selfClosing bool
	closed      bool
}

// htmlScanner walks a string as tolerant HTML-like markup. Unexpected or
// incomplete markup is returned as tokens with closed=false so callers can
// preserve plain text or reject malformed cover documents as appropriate.
// looseEndTags treats any "</" prefix as markup even without a tag name; the
// cover fallback keeps that behavior to avoid decoding markup inside a
// malformed end-tag comment.
type htmlScanner struct {
	s            string
	pos          int
	wantAttrs    func(name string) bool
	looseEndTags bool
}

func newHTMLScanner(s string, wantAttrs func(name string) bool, looseEndTags bool) htmlScanner {
	return htmlScanner{s: s, wantAttrs: wantAttrs, looseEndTags: looseEndTags}
}

func (sc *htmlScanner) next() (htmlToken, bool) {
	if sc.pos >= len(sc.s) {
		return htmlToken{}, false
	}
	s := sc.s
	start := sc.pos
	if s[start] != '<' {
		end := len(s)
		if rel := strings.IndexByte(s[start:], '<'); rel >= 0 {
			end = start + rel
		}
		sc.pos = end
		return htmlToken{kind: htmlTextToken, start: start, end: end, closed: true}, true
	}

	switch {
	case strings.HasPrefix(s[start:], "<!--"):
		end := skipComment(s, start+len("<!--"))
		sc.pos = end
		return htmlToken{kind: htmlCommentToken, start: start, end: end, closed: true}, true
	case strings.HasPrefix(s[start:], "<![CDATA["):
		dataStart := start + len("<![CDATA[")
		if rel := strings.Index(s[dataStart:], "]]>"); rel >= 0 {
			dataEnd := dataStart + rel
			end := dataEnd + len("]]>")
			sc.pos = end
			return htmlToken{
				kind: htmlCDATAToken, start: start, end: end,
				dataStart: dataStart, dataEnd: dataEnd, closed: true,
			}, true
		}
		sc.pos = len(s)
		return htmlToken{
			kind: htmlCDATAToken, start: start, end: len(s),
			dataStart: dataStart, dataEnd: len(s),
		}, true
	case strings.HasPrefix(s[start:], "<!") || strings.HasPrefix(s[start:], "<?"):
		if end, ok := scanMarkupEnd(s, start+2); ok {
			sc.pos = end
			return htmlToken{kind: htmlDeclarationToken, start: start, end: end, closed: true}, true
		}
		sc.pos = len(s)
		return htmlToken{kind: htmlDeclarationToken, start: start, end: len(s)}, true
	case strings.HasPrefix(s[start:], "</"):
		if sc.looseEndTags {
			nameStart := start + 2
			j := nameStart
			for j < len(s) && isHTMLNameChar(s[j]) {
				j++
			}
			if end, ok := scanMarkupEnd(s, start+2); ok {
				sc.pos = end
				return htmlToken{
					kind: htmlEndTagToken, start: start, end: end,
					name: strings.ToLower(s[nameStart:j]), closed: true,
				}, true
			}
			sc.pos = len(s)
			return htmlToken{
				kind: htmlEndTagToken, start: start, end: len(s),
				name: strings.ToLower(s[nameStart:j]),
			}, true
		}
		if start+2 < len(s) && isASCIILetter(s[start+2]) {
			tag := scanTag(s, start+2, nil)
			sc.pos = tag.next
			return htmlToken{
				kind: htmlEndTagToken, start: start, end: tag.next,
				name: tag.name, closed: tag.closed,
			}, true
		}
	case start+1 < len(s) && isASCIILetter(s[start+1]):
		tag := scanTag(s, start+1, sc.wantAttrs)
		sc.pos = tag.next
		return htmlToken{
			kind: htmlStartTagToken, start: start, end: tag.next,
			name: tag.name, attrs: tag.attrs,
			selfClosing: tag.selfClosing, closed: tag.closed,
		}, true
	}
	sc.pos = start + 1
	return htmlToken{kind: htmlTextToken, start: start, end: start + 1, closed: true}, true
}

// htmlTag is the structural result of scanning a start or end tag.
type htmlTag struct {
	name        string
	next        int
	attrs       map[string]string
	selfClosing bool
	closed      bool
}

// scanTag scans a start or end tag whose name starts at start. It returns the
// lowercase name, the index just past the closing '>', whether the tag is
// self-closing, whether it was closed, and any requested attributes. Quoted
// attribute values may contain '>' or '<'. The first occurrence of an
// attribute wins, matching HTML parsing.
func scanTag(s string, start int, wantAttrs func(name string) bool) htmlTag {
	tag := htmlTag{next: len(s)}
	i := start
	for i < len(s) && !isTagNameTerminator(s[i]) {
		i++
	}
	tag.name = strings.ToLower(s[start:i])
	var attrs map[string]string
	if wantAttrs != nil && wantAttrs(tag.name) {
		attrs = make(map[string]string)
	}
	for i < len(s) {
		switch c := s[i]; {
		case isHTMLSpace(c):
			i++
			continue
		case c == '>':
			tag.attrs = attrs
			tag.next = i + 1
			tag.closed = true
			return tag
		case c == '/':
			if i+1 < len(s) && s[i+1] == '>' {
				tag.attrs = attrs
				tag.next = i + 2
				tag.selfClosing = true
				tag.closed = true
				return tag
			}
			i++
			continue
		}

		// Attribute name. A stray '=' has an empty name; consume its value
		// without recording it so malformed markup cannot mask an unclosed
		// quoted value later in the tag.
		nameStart := i
		for i < len(s) && !isHTMLSpace(s[i]) && s[i] != '=' && s[i] != '>' && s[i] != '/' {
			i++
		}
		name := strings.ToLower(s[nameStart:i])
		for i < len(s) && isHTMLSpace(s[i]) {
			i++
		}
		value := ""
		if i < len(s) && s[i] == '=' {
			i++
			for i < len(s) && isHTMLSpace(s[i]) {
				i++
			}
			if i >= len(s) {
				tag.attrs = attrs
				if attrs != nil && name != "" {
					setHTMLAttribute(attrs, name, value)
				}
				return tag
			}
			if quote := s[i]; quote == '"' || quote == '\'' {
				i++
				if end := strings.IndexByte(s[i:], quote); end >= 0 {
					value = s[i : i+end]
					i += end + 1
				} else {
					if attrs != nil && name != "" {
						setHTMLAttribute(attrs, name, s[i:])
					}
					tag.attrs = attrs
					return tag
				}
			} else {
				valueStart := i
				for i < len(s) && !isHTMLSpace(s[i]) && s[i] != '>' {
					i++
				}
				value = s[valueStart:i]
			}
		}
		if attrs != nil && name != "" {
			setHTMLAttribute(attrs, name, value)
		}
	}
	tag.attrs = attrs
	return tag
}

func setHTMLAttribute(attrs map[string]string, name, value string) {
	if _, exists := attrs[name]; !exists {
		attrs[name] = html.UnescapeString(value)
	}
}

// skipRawElement skips the raw text of a script or style element through its
// matching end tag. Raw text ends only at a case-insensitive closing tag name
// followed by a tag-name terminator, so a bare '<' in the content cannot hide
// the real end tag.
func skipRawElement(s string, start int, name string) int {
	for i := start; i < len(s); i++ {
		if s[i] != '<' || i+1 >= len(s) || s[i+1] != '/' {
			continue
		}
		j := i + 2
		if j+len(name) > len(s) || !strings.EqualFold(s[j:j+len(name)], name) {
			continue
		}
		k := j + len(name)
		if k < len(s) && !isTagNameTerminator(s[k]) {
			continue
		}
		next, ok := scanMarkupEnd(s, k)
		if !ok {
			return len(s)
		}
		return next
	}
	return len(s)
}

// skipComment returns the index just past the end of a comment whose body
// starts at start. It handles the HTML abrupt-closing forms as well as --> and
// --!>.
func skipComment(s string, start int) int {
	if start < len(s) {
		if s[start] == '>' {
			return start + 1
		}
		if s[start] == '-' && start+1 < len(s) && s[start+1] == '>' {
			return start + 2
		}
	}
	for i := start; i < len(s); i++ {
		if s[i] != '-' || i+1 >= len(s) || s[i+1] != '-' {
			continue
		}
		if i+2 < len(s) && s[i+2] == '>' {
			return i + 3
		}
		if i+3 < len(s) && s[i+2] == '!' && s[i+3] == '>' {
			return i + 4
		}
	}
	return len(s)
}

// scanMarkupEnd returns the index just past the first '>' outside quotes that
// starts at or after start.
func scanMarkupEnd(s string, start int) (int, bool) {
	var quote byte
	for i := start; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i + 1, true
		}
	}
	return 0, false
}

func isTagNameTerminator(b byte) bool {
	return isHTMLSpace(b) || b == '/' || b == '>'
}

func isHTMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func isASCIILetter(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

func isHTMLNameChar(b byte) bool {
	return isASCIILetter(b) || ('0' <= b && b <= '9') || b == '-' || b == ':' || b == '_'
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
