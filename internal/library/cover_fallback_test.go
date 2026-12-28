package library_test

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/library"
)

func libraryCoverPNG(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestCoverSelectionFallsThroughUnusableCandidates(t *testing.T) {
	valid := libraryCoverPNG(t)
	tests := []struct {
		name       string
		covers     []epubtest.CoverSpec
		files      []epubtest.File
		wantSource string
		wantPath   string
	}{
		{
			name: "invalid cover-image uses EPUB 2 cover ID",
			covers: []epubtest.CoverSpec{
				{ID: "cover-image", Path: "images/broken.jpg", MediaType: "image/jpeg", Method: "cover-image", Body: "not an image"},
				{ID: "meta-cover", Path: "images/good.png", MediaType: "image/png", Method: "meta", Body: valid},
				{Path: "guide.html", MediaType: "text/html", Method: "guide", Body: `<html><body><img src="good.png"></body></html>`},
			},
			wantSource: "epub2-cover-id",
			wantPath:   "OEBPS/images/good.png",
		},
		{
			name: "invalid manifest covers use guide fallback",
			covers: []epubtest.CoverSpec{
				{ID: "cover-image", Path: "broken-cover.jpg", MediaType: "image/jpeg", Method: "cover-image", Body: "not an image"},
				{ID: "meta-cover", Path: "broken-meta.jpg", MediaType: "image/jpeg", Method: "meta", Body: "also not an image"},
				{Path: "guide.html", MediaType: "text/html", Method: "guide", Body: `<!DOCTYPE html><HTML><BODY><IMG SRC=art.png></BODY></HTML>`},
			},
			files:      []epubtest.File{{Name: "OEBPS/art.png", Body: valid}},
			wantSource: "guide-cover",
			wantPath:   "OEBPS/guide.html",
		},
		{
			name: "usable primary cover wins",
			covers: []epubtest.CoverSpec{
				{ID: "cover-image", Path: "images/primary.png", MediaType: "image/png", Method: "cover-image", Body: valid},
				{ID: "meta-cover", Path: "images/fallback.png", MediaType: "image/png", Method: "meta", Body: valid},
			},
			wantSource: "epub3-cover-image",
			wantPath:   "OEBPS/images/primary.png",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeBook(t, dir, "book.epub", epubtest.Book{
				Title:      "Cover Fallback",
				Covers:     tt.covers,
				ExtraFiles: tt.files,
			})
			lib := openLibrary(t, dir)
			books := lib.List()
			if len(books) != 1 {
				t.Fatalf("books = %d", len(books))
			}
			book := books[0]
			if len(book.Warnings) != 0 {
				t.Fatalf("warnings = %v", book.Warnings)
			}
			if book.Cover == nil || book.Cover.Source != tt.wantSource || book.Cover.Path != tt.wantPath {
				t.Fatalf("cover = %+v, want source %q path %q", book.Cover, tt.wantSource, tt.wantPath)
			}
			if data, _, err := lib.Image(t.Context(), book.ID, library.CoverImage); err != nil || len(data) == 0 {
				t.Fatalf("cover image = %d bytes, err %v", len(data), err)
			}
		})
	}
}

func TestCoverSelectionWarnsWhenAllCandidatesAreUnusable(t *testing.T) {
	dir := t.TempDir()
	writeBook(t, dir, "book.epub", epubtest.Book{
		Title: "No Usable Cover",
		Covers: []epubtest.CoverSpec{
			{ID: "cover-image", Path: "broken-cover.jpg", MediaType: "image/jpeg", Method: "cover-image", Body: "not an image"},
			{ID: "meta-cover", Path: "broken-meta.jpg", MediaType: "image/jpeg", Method: "meta", Body: "still not an image"},
			{Path: "guide.html", MediaType: "text/html", Method: "guide", Body: `<html><body><p>No image here</p></body></html>`},
		},
	})
	lib := openLibrary(t, dir)
	books := lib.List()
	if len(books) != 1 {
		t.Fatalf("books = %d", len(books))
	}
	book := books[0]
	if book.Cover != nil {
		t.Fatalf("cover = %+v, want nil", book.Cover)
	}
	if len(book.Warnings) != 1 || !strings.Contains(book.Warnings[0], "invalid, unsupported or oversized cover") {
		t.Fatalf("warnings = %v", book.Warnings)
	}
}
