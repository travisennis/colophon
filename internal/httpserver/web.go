package httpserver

import (
	"errors"
	"net/http"
	"strings"

	"github.com/travisennis/colophon/internal/library"
	"github.com/travisennis/colophon/internal/web"
)

func asset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var media string
	switch name {
	case "catalog.css":
		media = "text/css; charset=utf-8"
	case "catalog.js":
		media = "text/javascript; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	data, err := web.Asset(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeDocument(w, r, media, data)
}

func (h *handler) handleWeb(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	h.catalogCache(w)
	api := strings.HasPrefix(r.URL.Path, "/api/")
	defaultQuery := library.Query{Shelf: library.Books, Page: 1, Limit: library.DefaultLimit}
	q, err := parseQuery(defaultQuery, r.URL.RawQuery, true)
	if err != nil {
		http.Error(w, "invalid catalog query", http.StatusBadRequest)
		return
	}
	if !h.lib.AllowsReading(q) {
		http.NotFound(w, r)
		return
	}
	var view web.Catalog
	if id := r.PathValue("id"); id != "" {
		book, ok := h.lib.Get(id)
		if !ok {
			http.NotFound(w, r)
			return
		}
		// A detail page carries the list context for its Back link. Ignore
		// context the library cannot list instead of emitting a broken link.
		// API detail responses omit the Back link and skip list validation.
		view = web.Detail(book, detailContext(h.lib, q, defaultQuery, api))
	} else {
		p, err := h.lib.Browse(q)
		if errors.Is(err, library.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "invalid catalog page", http.StatusBadRequest)
			return
		}
		view = web.List(p)
	}
	data, err := view.Render(api)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	media := "text/html; charset=utf-8"
	if api {
		media = "application/json"
	}
	writeDocument(w, r, media, data)
}

type browseValidator interface {
	ValidateBrowse(library.Query) error
}

func detailContext(lib browseValidator, q, defaults library.Query, api bool) library.Query {
	if api || q == defaults {
		return q
	}
	if err := lib.ValidateBrowse(q); err != nil {
		return defaults
	}
	return q
}
