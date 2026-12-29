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
	if hasPrecondition(r.Header.Values("If-Match")) && !entityTagListMatches(r.Header.Values("If-Match"), etag, true) {
		return entityTagPreconditionsFailed
	}
	if hasPrecondition(r.Header.Values("If-None-Match")) && entityTagListMatches(r.Header.Values("If-None-Match"), etag, false) {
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

func hasPrecondition(values []string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

// entityTagListMatches evaluates If-Match (strong comparison) or
// If-None-Match (weak comparison) against current, accepting a lone wildcard.
// Malformed lists never match.
func entityTagListMatches(values []string, current string, strong bool) bool {
	tags, wildcard, ok := parseEntityTagList(values)
	if !ok {
		return false
	}
	if wildcard {
		return true
	}
	for _, tag := range tags {
		if strong {
			if entityTagStrongMatch(tag, current) {
				return true
			}
		} else if entityTagWeakMatch(tag, current) {
			return true
		}
	}
	return false
}

// parseEntityTagList strictly parses If-Match and If-None-Match field values.
// A wildcard must stand alone; otherwise every entity tag must be complete and
// comma-separated without trailing junk. Empty list elements are tolerated.
func parseEntityTagList(values []string) (tags []string, wildcard, ok bool) {
	s := strings.Join(values, ",")
	if strings.Trim(s, " \t") == "*" {
		return nil, true, true
	}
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
			return nil, false, false
		}
		tag, rest, valid := scanEntityTag(s)
		if !valid {
			return nil, false, false
		}
		tags = append(tags, tag)
		s = strings.TrimLeft(rest, " \t")
		if s == "" {
			break
		}
		if s[0] != ',' {
			return nil, false, false
		}
		s = s[1:]
	}
	return tags, false, true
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
