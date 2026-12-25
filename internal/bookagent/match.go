package bookagent

import (
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Strength describes how strongly two identities agree.
type Strength string

const (
	// Confirmed identifies a shared edition or a work match with strong evidence.
	Confirmed Strength = "confirmed"
	// Possible identifies title-only similarity or an ISBN with conflicting metadata.
	Possible Strength = "possible"
	// None means no identity evidence connects the records.
	None Strength = "none"
)

type identityKey struct {
	title  string
	author string
}

type aliasPair struct {
	left  identityKey
	right identityKey
}

// Aliases holds reviewed, symmetric work identity pairs. Its zero value and nil
// are valid and match nothing.
type Aliases map[aliasPair]struct{}

// Identity holds the normalized keys used for matching one record.
type Identity struct {
	titleKeys      map[string]struct{}
	looseTitleKeys map[string]struct{}
	authorKeys     map[string]struct{}
	isbns          map[string]struct{}
}

// NewIdentity precomputes title, author and identifier keys for matching.
func NewIdentity(titles, authors, ids []string) Identity {
	identity := Identity{
		titleKeys:      make(map[string]struct{}, len(titles)),
		looseTitleKeys: make(map[string]struct{}, len(titles)),
		authorKeys:     make(map[string]struct{}, len(authors)),
		isbns:          make(map[string]struct{}, len(ids)),
	}
	for _, title := range titles {
		if key := titleKey(title); key != "" {
			identity.titleKeys[key] = struct{}{}
		}
		if key := looseTitleKey(title); key != "" {
			identity.looseTitleKeys[key] = struct{}{}
		}
	}
	for _, author := range authors {
		if key := authorKey(author); key != "" {
			identity.authorKeys[key] = struct{}{}
		}
	}
	for _, value := range ids {
		if key := isbn(value); key != "" {
			identity.isbns[key] = struct{}{}
		}
	}
	return identity
}

// Match returns the strength of the identity evidence. A shared ISBN identifies
// an edition unless descriptive metadata conflicts; aliases and matching title
// plus author identify a work. Title-only agreement stays possible.
func Match(left, right Identity, aliases Aliases) Strength {
	sharedISBN := intersects(left.isbns, right.isbns)
	title := intersects(left.titleKeys, right.titleKeys)
	loose := intersects(left.looseTitleKeys, right.looseTitleKeys)
	author := intersects(left.authorKeys, right.authorKeys)

	if sharedISBN {
		// Contradictory descriptive metadata must not be hidden by an ISBN.
		if (len(left.authorKeys) > 0 && len(right.authorKeys) > 0 && !author) ||
			(len(left.titleKeys) > 0 && len(right.titleKeys) > 0 && !(title || loose)) {
			return Possible
		}
		return Confirmed
	}
	if (author && (title || loose)) || matchesAlias(left, right, aliases) {
		return Confirmed
	}
	if title || loose {
		return Possible
	}
	return None
}

// ParseAliases validates optional reviewed identity aliases. Each alias needs
// evidence, an ISO date and two distinct normalized title-and-author endpoints.
func ParseAliases(data []byte) (Aliases, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("identity aliases must be UTF-8")
	}
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, errors.New("identity aliases must be valid JSON")
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, errors.New("identity aliases must be a list")
	}
	aliases := make(Aliases)
	for _, item := range list {
		alias, ok := item.(map[string]any)
		if !ok {
			return nil, errors.New("each identity alias must be an object")
		}
		evidence, evidenceOK := alias["evidence"].(string)
		reviewedOn, reviewedOnOK := alias["reviewed_on"].(string)
		if !evidenceOK || !reviewedOnOK || trimSpace(evidence) == "" || trimSpace(reviewedOn) == "" {
			return nil, errors.New("identity aliases require evidence and reviewed_on")
		}
		if !validISODate(reviewedOn) {
			return nil, errors.New("identity aliases require an ISO reviewed_on date")
		}
		var endpoints [2]identityKey
		for i, side := range []string{"left", "right"} {
			value, present := alias[side]
			if !present {
				return nil, errors.New("alias endpoints must be objects")
			}
			endpoint, ok := value.(map[string]any)
			if !ok {
				return nil, errors.New("alias endpoints must be objects")
			}
			title, titleOK := endpoint["title"].(string)
			author, authorOK := endpoint["author"].(string)
			if !titleOK || !authorOK || trimSpace(title) == "" || trimSpace(author) == "" {
				return nil, errors.New("alias endpoints require title and author")
			}
			key := identityKey{title: titleKey(title), author: authorKey(author)}
			if key.title == "" || key.author == "" {
				return nil, errors.New("alias endpoints require meaningful title and author")
			}
			endpoints[i] = key
		}
		if endpoints[0] == endpoints[1] {
			return nil, errors.New("identity alias already matches normalized identity")
		}
		aliases[makeAliasPair(endpoints[0], endpoints[1])] = struct{}{}
	}
	return aliases, nil
}

func intersects(left, right map[string]struct{}) bool {
	if len(left) > len(right) {
		left, right = right, left
	}
	for key := range left {
		if _, ok := right[key]; ok {
			return true
		}
	}
	return false
}

// Iterate only reviewed pairs. Materializing the Cartesian product of
// titles and creators would give an unusually large OPF quadratic memory use.
func matchesAlias(left, right Identity, aliases Aliases) bool {
	if len(aliases) == 0 {
		return false
	}
	for pair := range aliases {
		if (right.includes(pair.right) && left.includes(pair.left)) ||
			(right.includes(pair.left) && left.includes(pair.right)) {
			return true
		}
	}
	return false
}

func (i Identity) includes(k identityKey) bool {
	_, t := i.titleKeys[k.title]
	_, a := i.authorKeys[k.author]
	return t && a
}

func makeAliasPair(left, right identityKey) aliasPair {
	if lessIdentityKey(right, left) {
		left, right = right, left
	}
	return aliasPair{left: left, right: right}
}

func lessIdentityKey(left, right identityKey) bool {
	if left.title != right.title {
		return left.title < right.title
	}
	return left.author < right.author
}

func titleKey(value string) string {
	value = seriesPattern.ReplaceAllString(value, "")
	value = novelPattern.ReplaceAllString(value, "")
	return normalized(value)
}

func looseTitleKey(value string) string {
	value = strings.ReplaceAll(value, "_", ":")
	value = parentheticalPattern.ReplaceAllString(value, "")
	if i := strings.IndexAny(value, ":;"); i >= 0 {
		value = value[:i]
	}
	value = normalized(value)
	for _, article := range [...]string{"the ", "a ", "an "} {
		if strings.HasPrefix(value, article) {
			return value[len(article):]
		}
	}
	return value
}

func authorKey(value string) string {
	if last, first, ok := strings.Cut(value, ","); ok {
		value = first + " " + last
	}
	return normalized(value)
}

const unicodeSpace = `[\x{9}-\x{d}\x{1c}-\x{20}\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}]`

var (
	seriesPattern        = regexp.MustCompile(unicodeSpace + `*\([^)]*#` + unicodeSpace + `*\p{Nd}[^)]*\)`)
	novelPattern         = regexp.MustCompile(`(?i)` + unicodeSpace + `*:` + unicodeSpace + `*a novel` + unicodeSpace + `*$`)
	parentheticalPattern = regexp.MustCompile(`\([^)]*\)`)
)

// isbn returns a normalized ISBN-13, converting valid ISBN-10 values, or "".
func isbn(value string) string {
	runes := []rune(trimSpace(value))
	if len(runes) >= len("urn:isbn:") && strings.EqualFold(string(runes[:len("urn:isbn:")]), "urn:isbn:") {
		runes = runes[len("urn:isbn:"):]
	}
	clean := make([]rune, 0, len(runes))
	for _, r := range runes {
		if r == '-' || r == ' ' {
			continue
		}
		clean = append(clean, unicode.ToUpper(r))
	}
	if len(clean) == 10 {
		sum := 0
		valid := true
		for i, r := range clean {
			if i == 9 && r == 'X' {
				sum += 10
				continue
			}
			digit, ok := decimalDigit(r)
			if !ok {
				valid = false
				break
			}
			sum += (10 - i) * digit
		}
		if valid && sum%11 == 0 {
			body := append([]rune{'9', '7', '8'}, clean[:9]...)
			total := 0
			for i, r := range body {
				digit, _ := decimalDigit(r)
				if i%2 == 0 {
					total += digit
				} else {
					total += 3 * digit
				}
			}
			check := (10 - total%10) % 10
			return string(append(body, rune('0'+check)))
		}
	}
	if len(clean) == 13 && clean[0] == '9' && clean[1] == '7' && (clean[2] == '8' || clean[2] == '9') {
		total := 0
		valid := true
		for i, r := range clean {
			digit, ok := decimalDigit(r)
			if !ok {
				valid = false
				break
			}
			if i%2 == 0 {
				total += digit
			} else {
				total += 3 * digit
			}
		}
		if valid && total%10 == 0 {
			return string(clean)
		}
	}
	return ""
}

func decimalDigit(r rune) (int, bool) {
	if r >= '0' && r <= '9' {
		return int(r - '0'), true
	}
	if !unicode.IsDigit(r) {
		return 0, false
	}
	start := r
	for unicode.IsDigit(start - 1) {
		start--
	}
	return int(r-start) % 10, true
}

func validISODate(value string) bool {
	if len(value) == 10 {
		switch {
		case value[4] == '-' && value[7] == '-':
			return validCalendarDate(value[:4] + value[5:7] + value[8:])
		case value[4] == '-' && value[5] == 'W' && value[8] == '-':
			return validISOWeekDate(value[:4], value[6:8], value[9:])
		}
		return false
	}
	if len(value) == 8 {
		if allASCIIDigits(value) {
			return validCalendarDate(value)
		}
		if value[4] == 'W' {
			return validISOWeekDate(value[:4], value[5:7], value[7:])
		}
		if value[4] == '-' && value[5] == 'W' {
			return validISOWeekDate(value[:4], value[6:8], "")
		}
		return false
	}
	if len(value) == 7 && value[4] == 'W' {
		return validISOWeekDate(value[:4], value[5:7], "")
	}
	return false
}

func validCalendarDate(value string) bool {
	if len(value) != 8 || !allASCIIDigits(value) {
		return false
	}
	year, _ := strconv.Atoi(value[:4])
	month, _ := strconv.Atoi(value[4:6])
	day, _ := strconv.Atoi(value[6:])
	if year < 1 || year > 9999 || month < 1 || month > 12 || day < 1 || day > 31 {
		return false
	}
	date := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	return date.Year() == year && int(date.Month()) == month && date.Day() == day
}

func validISOWeekDate(yearText, weekText, dayText string) bool {
	if !allASCIIDigits(yearText) || !allASCIIDigits(weekText) ||
		(dayText != "" && !allASCIIDigits(dayText)) {
		return false
	}
	year, _ := strconv.Atoi(yearText)
	week, _ := strconv.Atoi(weekText)
	day := 1
	if dayText != "" {
		day, _ = strconv.Atoi(dayText)
	}
	if year < 1 || year > 9999 || week < 1 || week > 53 || day < 1 || day > 7 {
		return false
	}
	jan4 := time.Date(year, time.January, 4, 0, 0, 0, 0, time.UTC)
	offset := int(jan4.Weekday()) - int(time.Monday)
	if offset < 0 {
		offset += 7
	}
	date := jan4.AddDate(0, 0, -offset+(week-1)*7+(day-1))
	isoYear, isoWeek := date.ISOWeek()
	return isoYear == year && isoWeek == week
}

func allASCIIDigits(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}

func trimSpace(value string) string {
	return strings.TrimFunc(value, isSpace)
}

func isSpace(r rune) bool {
	return (r >= 0x1c && r <= 0x1f) || unicode.IsSpace(r)
}

// book-agent uses NFKD, full Unicode case folding, then drops characters
// with a nonzero combining class before separating words.
func normalized(s string) string {
	var b strings.Builder
	space := false
	for _, r := range cases.Fold().String(norm.NFKD.String(s)) {
		if r >= 128 && norm.NFD.PropertiesString(string(r)).CCC() != 0 {
			continue
		}
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			if space {
				b.WriteByte(' ')
				space = false
			}
			b.WriteRune(r)
		} else if b.Len() > 0 {
			space = true
		}
	}
	return b.String()
}
