package library_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub"
	"github.com/travisennis/colophon/internal/epub/epubtest"
)

func seriesAtWarningCap() []epubtest.SeriesSpec {
	series := make([]epubtest.SeriesSpec, 0, epub.MaxWarnings*2)
	for i := 0; i < epub.MaxWarnings; i++ {
		name := fmt.Sprintf("Capped Series %03d", i)
		series = append(series,
			epubtest.SeriesSpec{Name: name, Type: "series", Position: "1"},
			epubtest.SeriesSpec{Name: name, Type: "series", Position: "2"},
		)
	}
	return series
}

func TestScannerWarningsRespectMaxWarnings(t *testing.T) {
	unusableCover := []epubtest.CoverSpec{{
		ID:        "cover-image",
		Path:      "images/broken.jpg",
		MediaType: "image/jpeg",
		Method:    "cover-image",
		Body:      "not an image",
	}}
	tests := []struct {
		name   string
		title  string
		covers []epubtest.CoverSpec
	}{
		{name: "unusable cover at cap", title: "Capped Cover", covers: unusableCover},
		{name: "missing title at cap", title: ""},
		{name: "unusable cover and missing title at cap", title: "", covers: unusableCover},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeBook(t, dir, "capped.epub", epubtest.Book{
				Title:  tt.title,
				Series: seriesAtWarningCap(),
				Covers: tt.covers,
			})
			lib := openLibrary(t, dir)
			books := lib.List()
			if len(books) != 1 {
				t.Fatalf("books = %d, want 1", len(books))
			}
			warnings := books[0].Warnings
			if len(warnings) != epub.MaxWarnings {
				t.Fatalf("warnings = %d, want %d: %v", len(warnings), epub.MaxWarnings, warnings)
			}
			if warnings[len(warnings)-1] != epub.OmittedWarningsMessage {
				t.Fatalf("last warning = %q, want %q", warnings[len(warnings)-1], epub.OmittedWarningsMessage)
			}
			for i, warning := range warnings[:len(warnings)-1] {
				if !strings.Contains(warning, "conflicting series positions") {
					t.Fatalf("warning %d = %q, want retained series conflict", i, warning)
				}
			}
		})
	}
}

func TestMissingTitleWarningBelowCap(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "untitled.epub", epubtest.Book{})
	lib := openLibrary(t, dir)
	books := lib.List()
	if len(books) != 1 {
		t.Fatalf("books = %d, want 1", len(books))
	}
	warnings := books[0].Warnings
	if len(warnings) != 1 || !strings.Contains(warnings[0], "missing title; using filename") {
		t.Fatalf("warnings = %v, want missing-title warning", warnings)
	}
	if books[0].Title != "untitled" {
		t.Fatalf("title = %q, want filename fallback", books[0].Title)
	}
}
