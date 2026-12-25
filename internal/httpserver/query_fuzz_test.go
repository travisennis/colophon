package httpserver

import (
	"testing"

	"github.com/travisennis/colophon/internal/library"
)

func FuzzParseQuery(f *testing.F) {
	for _, raw := range []string{"q=caf%C3%A9&page=1", "limit=-1", "q=%ff", "page=2&page=3", "shelf=authors&reverse=1"} {
		f.Add(raw)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		for _, browser := range []bool{false, true} {
			q, err := parseQuery(library.Query{Shelf: library.Books, Page: 1, Limit: library.DefaultLimit}, raw, browser)
			if err == nil && (q.Page < 1 || q.Limit < 1 || q.Limit > library.MaxLimit) {
				t.Fatalf("invalid paging: %+v", q)
			}
		}
	})
}
