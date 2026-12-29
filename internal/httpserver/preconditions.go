package httpserver

import (
	"io"
	"net/http"
	"strings"
	"time"
)

type entityTagPrecondition int

const (
	entityTagPreconditionsPass entityTagPrecondition = iota
	entityTagPreconditionsNotModified
	entityTagPreconditionsFailed
)

// evaluateEntityTagPreconditions evaluates If-Match (strong) before
// If-None-Match (weak) using strict entity-tag parsing.
func evaluateEntityTagPreconditions(r *http.Request, etag string) entityTagPrecondition {
	if state := evaluateEntityTagList(r.Header.Values("If-Match"), etag, true); state == entityTagListNoMatch || state == entityTagListMalformed {
		return entityTagPreconditionsFailed
	}
	if evaluateEntityTagList(r.Header.Values("If-None-Match"), etag, false) == entityTagListMatch {
		return entityTagPreconditionsNotModified
	}
	return entityTagPreconditionsPass
}

// writeEntityTagPreconditions writes a 412 or 304 response for the evaluated
// precondition and reports whether content serving should continue.
func writeEntityTagPreconditions(w http.ResponseWriter, condition entityTagPrecondition) bool {
	switch condition {
	case entityTagPreconditionsFailed:
		http.Error(w, "precondition failed", http.StatusPreconditionFailed)
		return false
	case entityTagPreconditionsNotModified:
		w.WriteHeader(http.StatusNotModified)
		return false
	default:
		return true
	}
}

// checkEntityTagPreconditions evaluates If-Match (strong) before If-None-Match
// (weak) using strict entity-tag parsing. It writes 412 or 304 and returns
// false when a precondition decides the response; otherwise it returns true.
func checkEntityTagPreconditions(w http.ResponseWriter, r *http.Request, etag string) bool {
	return writeEntityTagPreconditions(w, evaluateEntityTagPreconditions(r, etag))
}

// serveConditionalContent applies strict ETag preconditions before delegating
// Range, If-Range, and If-Modified-Since handling to http.ServeContent. The
// handled headers are stripped because ServeContent parses them permissively.
func serveConditionalContent(w http.ResponseWriter, r *http.Request, name string, modtime time.Time, content io.ReadSeeker, etag string) {
	if !checkEntityTagPreconditions(w, r, etag) {
		return
	}
	r.Header.Del("If-Match")
	r.Header.Del("If-None-Match")
	http.ServeContent(w, r, name, modtime, content)
}

type entityTagListState uint8

const (
	entityTagListAbsent entityTagListState = iota
	entityTagListMalformed
	entityTagListNoMatch
	entityTagListMatch
)

// evaluateEntityTagList evaluates one If-Match (strong comparison) or
// If-None-Match (weak comparison) header against current. It returns absent
// for missing or whitespace-only values, and treats malformed lists as
// non-matching while keeping them distinct from absent values.
func evaluateEntityTagList(values []string, current string, strong bool) entityTagListState {
	if len(values) == 0 {
		return entityTagListAbsent
	}
	if len(values) == 1 {
		if strings.TrimSpace(values[0]) == "" {
			return entityTagListAbsent
		}
		return matchEntityTagList(values[0], current, strong)
	}
	present := false
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			present = true
			break
		}
	}
	if !present {
		return entityTagListAbsent
	}
	return matchEntityTagList(strings.Join(values, ","), current, strong)
}

// matchEntityTagList evaluates a present field-value list. A lone wildcard
// matches; malformed lists never match.
func matchEntityTagList(s, current string, strong bool) entityTagListState {
	if strings.Trim(s, " \t") == "*" {
		return entityTagListMatch
	}
	matched := false
	for s != "" {
		s = strings.TrimLeft(s, " \t")
		if s == "" {
			break
		}
		if s[0] == ',' {
			s = s[1:]
			continue
		}
		if s[0] == '*' {
			return entityTagListMalformed
		}
		tag, rest, valid := scanEntityTag(s)
		if !valid {
			return entityTagListMalformed
		}
		if strong {
			if entityTagStrongMatch(tag, current) {
				matched = true
			}
		} else if entityTagWeakMatch(tag, current) {
			matched = true
		}
		s = strings.TrimLeft(rest, " \t")
		if s == "" {
			break
		}
		if s[0] != ',' {
			return entityTagListMalformed
		}
		s = s[1:]
	}
	if matched {
		return entityTagListMatch
	}
	return entityTagListNoMatch
}

func scanEntityTag(s string) (tag, rest string, ok bool) {
	start := 0
	if strings.HasPrefix(s, "W/") {
		start = 2
	}
	if len(s)-start < 2 || s[start] != '"' {
		return "", "", false
	}
	for i := start + 1; i < len(s); i++ {
		c := s[i]
		switch {
		case c == 0x21 || c >= 0x23 && c <= 0x7e || c >= 0x80:
		case c == '"':
			return s[:i+1], s[i+1:], true
		default:
			return "", "", false
		}
	}
	return "", "", false
}

func entityTagStrongMatch(a, b string) bool {
	return a == b && strings.HasPrefix(a, `"`)
}

func entityTagWeakMatch(a, b string) bool {
	return strings.TrimPrefix(a, "W/") == strings.TrimPrefix(b, "W/")
}
