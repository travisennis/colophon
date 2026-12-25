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
		return q, library.ErrQuery
	}
	return q, q.Validate()
}

func (h *handler) handleCatalog(w http.ResponseWriter, r *http.Request) {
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
	// Resolve the page first so If-None-Match: * cannot mask missing groups
	// or out-of-range pages. Skip Atom serialization on a validator hit.
	key := fmt.Sprintf("opds-v6\n%d\n%x\n%s\n%s\n%s", h.lib.Generation(), h.lib.ClassificationDigest(), updated.Format(time.RFC3339Nano), media, href)
	tag := fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(key+"\n"+images.String())))
	h.catalogCache(w)
	w.Header().Set("ETag", "W/"+tag)
	for _, line := range r.Header.Values("If-None-Match") {
		for _, value := range strings.Split(line, ",") {
			value = strings.TrimSpace(value)
			if value == "*" || strings.TrimPrefix(value, "W/") == tag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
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
