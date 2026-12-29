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
	defer func() { _ = lib.Close() }()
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

type recordingBrowseValidator struct {
	calls []library.Query
	err   error
}

func (v *recordingBrowseValidator) ValidateBrowse(q library.Query) error {
	v.calls = append(v.calls, q)
	return v.err
}

func TestDetailContextUsesLightweightValidation(t *testing.T) {
	defaults := library.Query{Shelf: library.Books, Page: 1, Limit: library.DefaultLimit}
	context := defaults
	context.Shelf = library.Authors
	context.Page = 2
	validator := &recordingBrowseValidator{}
	if got := detailContext(validator, context, defaults, false); got != context {
		t.Fatalf("valid context = %+v, want %+v", got, context)
	}
	if len(validator.calls) != 1 || validator.calls[0] != context {
		t.Fatalf("validation calls = %+v, want [%+v]", validator.calls, context)
	}

	validator = &recordingBrowseValidator{err: library.ErrNotFound}
	if got := detailContext(validator, context, defaults, false); got != defaults {
		t.Fatalf("invalid context = %+v, want defaults %+v", got, defaults)
	}
	if len(validator.calls) != 1 {
		t.Fatalf("invalid context validation calls = %d, want 1", len(validator.calls))
	}

	validator = &recordingBrowseValidator{}
	if got := detailContext(validator, context, defaults, true); got != context {
		t.Fatalf("API context = %+v, want %+v", got, context)
	}
	if len(validator.calls) != 0 {
		t.Fatalf("API context validation calls = %d, want 0", len(validator.calls))
	}
	if got := detailContext(validator, defaults, defaults, false); got != defaults {
		t.Fatalf("default context = %+v, want %+v", got, defaults)
	}
	if len(validator.calls) != 0 {
		t.Fatalf("default context validation calls = %d, want 0", len(validator.calls))
	}
}
