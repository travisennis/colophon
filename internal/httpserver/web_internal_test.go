package httpserver

import (
	"testing"

	"github.com/travisennis/colophon/internal/library"
)

func TestDetailContextSkipsAPIValidation(t *testing.T) {
	lib, err := library.Open(t.TempDir(), library.WithCacheDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer lib.Close()
	defaults := library.Query{Shelf: library.Books, Page: 1, Limit: library.DefaultLimit}
	invalid := defaults
	invalid.Page = 2 // An empty library has only page one.
	if got := detailContext(lib, invalid, defaults, true); got != invalid {
		t.Fatalf("API detail context = %+v, want %+v without validation", got, invalid)
	}
	if got := detailContext(lib, invalid, defaults, false); got != defaults {
		t.Fatalf("HTML detail context = %+v, want default %+v", got, defaults)
	}
	valid := defaults
	valid.Limit = 1
	if got := detailContext(lib, valid, defaults, false); got != valid {
		t.Fatalf("valid HTML detail context = %+v, want %+v", got, valid)
	}
}
