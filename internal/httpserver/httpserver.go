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
	_, _ = io.WriteString(w, "ok\n")
}

func writeDocument(w http.ResponseWriter, r *http.Request, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func setPrivateNoCache(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, no-cache")
}

func (h *handler) handleDownload(w http.ResponseWriter, r *http.Request) {
	setPrivateNoCache(w)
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
	defer func() { _ = src.Close() }()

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
		setPrivateNoCache(w)
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		id := r.PathValue("id")
		info, err := h.lib.ImageInfo(ctx, id, kind)
		if err != nil {
			writeImageError(w, r, err)
			return
		}
		decision := evaluateEntityTagPreconditions(r, info.ETag)
		if r.Method == http.MethodHead || decision != entityTagPreconditionsPass {
			if !info.Cached {
				if _, err := h.lib.ValidateImage(ctx, id, kind); err != nil {
					writeImageError(w, r, err)
					return
				}
			}
			setImageHeaders(w, info.ETag)
			if !writeEntityTagPreconditions(w, decision) {
				return
			}
			if r.Method == http.MethodHead {
				if info.Cached {
					serveConditionalContent(w, r, "", time.Time{}, &sizedReadSeeker{size: info.Size}, info.ETag)
				} else {
					w.WriteHeader(http.StatusOK)
				}
			}
			return
		}
		data, tag, err := h.lib.Image(ctx, id, kind)
		if err != nil {
			writeImageError(w, r, err)
			return
		}
		setImageHeaders(w, tag)
		serveConditionalContent(w, r, "", time.Time{}, bytes.NewReader(data), tag)
	}
}

func writeImageError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, library.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Retry-After", "5")
	http.Error(w, "image unavailable", http.StatusServiceUnavailable)
}

func setImageHeaders(w http.ResponseWriter, tag string) {
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("ETag", tag)
}

// sizedReadSeeker provides a zero-filled stream of known length so HEAD can
// delegate header and range calculation to ServeContent without reading a
// cached JPEG.
type sizedReadSeeker struct {
	size   int64
	offset int64
}

func (s *sizedReadSeeker) Read(p []byte) (int, error) {
	if s.offset >= s.size {
		return 0, io.EOF
	}
	n := int64(len(p))
	if remaining := s.size - s.offset; n > remaining {
		n = remaining
	}
	clear(p[:n])
	s.offset += n
	return int(n), nil
}

func (s *sizedReadSeeker) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = s.offset + offset
	case io.SeekEnd:
		next = s.size + offset
	default:
		return 0, errors.New("invalid seek whence")
	}
	if next < 0 {
		return 0, errors.New("negative seek position")
	}
	s.offset = next
	return next, nil
}
