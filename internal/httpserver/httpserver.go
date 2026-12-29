// Package httpserver mounts Colophon's HTTP routes.
package httpserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/travisennis/colophon/internal/library"
)

// New returns the HTTP handler for one library snapshot.
func New(lib *library.Library) http.Handler {
	return catalogHandler(func() *library.Library { return lib })
}

// NewLive pins each request to one committed generation, even across a refresh.
func NewLive(live *library.Live) http.Handler { return catalogHandler(live.Current) }

func catalogHandler(current func() *library.Library) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealth)
	mount := func(pattern string, serve func(*handler, http.ResponseWriter, *http.Request)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			lib := current()
			if lib == nil {
				w.Header().Set("Retry-After", "2")
				http.Error(w, "catalog is warming up", http.StatusServiceUnavailable)
				return
			}
			serve(&handler{lib: lib}, w, r)
		})
	}
	mount("GET /readyz", func(_ *handler, w http.ResponseWriter, r *http.Request) { handleHealth(w, r) })
	mount("GET /opds", (*handler).handleCatalog)
	mount("GET /opds/{shelf}", (*handler).handleCatalog)
	mount("GET /opds/{shelf}/{id}", (*handler).handleCatalog)
	mount("GET /books/{id}/download", (*handler).handleDownload)
	mount("GET /books/{id}/cover", imageHandler(library.CoverImage))
	mount("GET /books/{id}/thumbnail", imageHandler(library.Thumbnail))
	mux.HandleFunc("GET /assets/{name}", asset)
	for _, route := range []string{"GET /{$}", "GET /books/{id}", "GET /api/books", "GET /api/books/{id}"} {
		mount(route, (*handler).handleWeb)
	}
	return mux
}

type handler struct {
	lib *library.Library
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, "ok\n")
}

func writeDocument(w http.ResponseWriter, r *http.Request, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		w.Write(body)
	}
}

func (h *handler) handleDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	src, err := h.lib.OpenSource(id)
	if err != nil {
		switch {
		case errors.Is(err, library.ErrNotFound):
			http.Error(w, "not found", http.StatusNotFound)
		case errors.Is(err, library.ErrUnavailable):
			w.Header().Set("Retry-After", "5")
			http.Error(w, "book unavailable", http.StatusServiceUnavailable)
		default:
			http.Error(w, "internal error", http.StatusInternalServerError)
		}
		return
	}
	defer src.Close()

	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", src.ETag)
	w.Header().Set("Content-Type", library.EPUBMediaType)
	w.Header().Set("Content-Disposition", attachmentDisposition(src.Name))
	// Omit Last-Modified so HTTP date validators cannot authorize a stale 304
	// or 206 after a same-second replacement; src.ETag is the strong validator.
	serveConditionalContent(w, r, src.Name, time.Time{}, src.File, src.ETag)
}

// attachmentDisposition builds a safe Content-Disposition header with an
// ASCII fallback and an RFC 5987 UTF-8 filename.
func attachmentDisposition(name string) string {
	name = strings.ToValidUTF8(name, "_")
	base := path.Base(strings.ReplaceAll(name, "\\", "/"))
	base = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return '_'
		}
		return r
	}, base)
	if base == "" || base == "." || base == "/" {
		base = "book.epub"
	}
	ascii := strings.Map(func(r rune) rune {
		if r < 0x20 || r >= 0x7f || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, base)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii, rfc5987Encode(base))
}

func rfc5987Encode(s string) string {
	const attrChars = "!#$&+-.^_`|~"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(attrChars, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func imageHandler(kind library.ImageKind) func(*handler, http.ResponseWriter, *http.Request) {
	return func(h *handler, w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		data, tag, err := h.lib.Image(ctx, r.PathValue("id"), kind)
		if errors.Is(err, library.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "image unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Set("ETag", tag)
		serveConditionalContent(w, r, "", time.Time{}, bytes.NewReader(data), tag)
	}
}
