package httpserver

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/travisennis/colophon/internal/library"
	"github.com/travisennis/colophon/internal/opds"
)

func catalogQuery(r *http.Request) (library.Query, error) {
	q := library.Query{Shelf: library.Shelf(r.PathValue("shelf")), GroupID: r.PathValue("id"), Page: 1, Limit: library.DefaultLimit}
	switch q.Shelf {
	case library.Authors, library.Series, library.Subjects, library.Kinds, library.Genres, library.Forms, library.Lengths, library.Years:
	case library.Books, library.Search, library.Recent, library.Read, library.Unread, library.Shortlist, library.History, library.Uncertain, library.SetAside:
		if q.GroupID != "" {
			return q, library.ErrNotFound
		}
	default:
		return q, library.ErrNotFound
	}
	return parseQuery(q, r.URL.RawQuery, false)
}

// Both presentations accept the same paging, text and ordering parameters.
// The web form also encodes the current directory and group in the URL.
func parseQuery(q library.Query, raw string, browser bool) (library.Query, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return q, library.ErrQuery
	}
	for key, v := range values {
		if browser && key == "q" && len(v) == 1 && strings.TrimSpace(v[0]) == "" {
			continue
		}
		if len(v) != 1 || v[0] == "" {
			return q, library.ErrQuery
		}
		switch key {
		case "shelf":
			if !browser {
				return q, library.ErrQuery
			}
			q.Shelf = library.Shelf(v[0])
		case "group":
			if !browser {
				return q, library.ErrQuery
			}
			q.GroupID = v[0]
		case "reverse":
			if v[0] != "1" {
				return q, library.ErrQuery
			}
			q.Reverse = true
		case "page":
			q.Page, err = strconv.Atoi(v[0])
		case "limit":
			q.Limit, err = strconv.Atoi(v[0])
		case "sort":
			q.Sort = v[0]
		case "q":
			q.Text = strings.TrimSpace(v[0])
			if !utf8.ValidString(q.Text) || library.NormalizeText(q.Text) == "" {
				return q, library.ErrQuery
			}
		default:
			return q, library.ErrQuery
		}
		if err != nil {
			return q, library.ErrQuery
		}
	}
	if q.Shelf == library.Search && q.Text == "" {
		if !browser {
			return q, library.ErrQuery
		}
		q.Shelf = library.Books
	}
	return q, q.Validate()
}

func (h *handler) handleCatalog(w http.ResponseWriter, r *http.Request) {
	h.catalogCache(w)
	updated := h.lib.CatalogUpdated()
	href := r.URL.Path
	var media string
	var images strings.Builder
	var render func() ([]byte, error)
	switch href {
	case "/opds", opds.SearchPath:
		if r.URL.RawQuery != "" {
			http.Error(w, "invalid catalog query", http.StatusBadRequest)
			return
		}
		if href == opds.SearchPath {
			media = opds.SearchMediaType
			render = func() ([]byte, error) { return []byte(opds.SearchDescription), nil }
		} else {
			media = opds.NavigationMediaType
			render = func() ([]byte, error) {
				return opds.Navigation(h.lib.Count(), updated, h.lib.Classified(), h.lib.ReadingShelves()...)
			}
		}
	default:
		q, err := catalogQuery(r)
		var page library.Page
		if err == nil {
			page, err = h.lib.Browse(q)
		}
		if errors.Is(err, library.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "invalid catalog query", http.StatusBadRequest)
			return
		}
		href, media = opds.Href(q), opds.MediaType(q)
		// A failed full decode suppresses image links without a metadata rescan.
		for _, book := range page.Books {
			if book.Cover != nil && !book.Stale {
				images.WriteString(book.ID)
				images.WriteByte(0)
			}
		}
		render = func() ([]byte, error) { return opds.Feed(page, updated) }
	}
	// Resolve the page before preconditions so they cannot mask missing
	// groups or out-of-range pages. Skip Atom serialization on a 304.
	key := fmt.Sprintf("opds-v6\n%d\n%x\n%s\n%s\n%s", h.lib.Generation(), h.lib.ClassificationDigest(), updated.Format(time.RFC3339Nano), media, href)
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(key+"\n"+images.String())))
	w.Header().Set("ETag", etag)
	if hasPrecondition(r.Header.Values("If-Match")) && !entityTagListMatches(r.Header.Values("If-Match"), etag, true) {
		http.Error(w, "precondition failed", http.StatusPreconditionFailed)
		return
	}
	if hasPrecondition(r.Header.Values("If-None-Match")) && entityTagListMatches(r.Header.Values("If-None-Match"), etag, false) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body, err := render()
	if err != nil {
		w.Header().Del("ETag")
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeDocument(w, r, media, body)
}

func (h *handler) catalogCache(w http.ResponseWriter) {
	if h.lib.HasReading() {
		w.Header().Set("Cache-Control", "private, no-store")
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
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
