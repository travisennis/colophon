// Package httpserver mounts Colophon's HTTP routes.
package httpserver

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/travisennis/colophon/internal/library"
	"github.com/travisennis/colophon/internal/opds"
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
	mount("GET /opds", (*handler).handleNavigation)
	mount("GET /opds/books", (*handler).handleBooks)
	mount("GET /books/{id}/download", (*handler).handleDownload)
	return mux
}

type handler struct {
	lib *library.Library
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, "ok\n")
}

func (h *handler) handleNavigation(w http.ResponseWriter, r *http.Request) {
	body, err := opds.Navigation(h.lib.List(), h.lib.CatalogUpdated())
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeDocument(w, r, opds.NavigationMediaType, body)
}

func (h *handler) handleBooks(w http.ResponseWriter, r *http.Request) {
	body, err := opds.Books(h.lib.List(), h.lib.CatalogUpdated())
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeDocument(w, r, opds.AcquisitionMediaType, body)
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

	w.Header().Set("ETag", src.ETag)
	w.Header().Set("Content-Type", library.EPUBMediaType)
	w.Header().Set("Content-Disposition", attachmentDisposition(src.Name))
	http.ServeContent(w, r, src.Name, src.ModTime, src.File)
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
