package library_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/library"
)

func writePNGCoverBook(t *testing.T, dir, name string, width, height int) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	writeBook(t, dir, name, epubtest.Book{
		Title:      name,
		Identifier: "urn:fixture:" + name,
		Covers: []epubtest.CoverSpec{{
			Path:      "cover.png",
			MediaType: "image/png",
			Body:      b.String(),
		}},
	})
}

func TestImageInfoAndValidateAvoidCoverWork(t *testing.T) {
	dir := t.TempDir()
	cacheBase := filepath.Join(t.TempDir(), "cache")
	writePNGCoverBook(t, dir, "Book.epub", 90, 60)
	lib := openCached(t, dir, cacheBase, nil)
	book := lib.List()[0]
	cacheDir, err := library.CacheDir(dir, cacheBase)
	if err != nil {
		t.Fatal(err)
	}

	if decodes, renders := lib.ImageWork(); decodes != 0 || renders != 0 {
		t.Fatalf("initial image work = %d decodes, %d renders; want 0, 0", decodes, renders)
	}
	initialOpens := lib.SourceOpens()
	info, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage)
	if err != nil {
		t.Fatalf("ImageInfo cover: %v", err)
	}
	if info.Cached || info.Size != 0 || info.ETag == "" {
		t.Fatalf("uncached cover info = %+v", info)
	}
	if decodes, renders := lib.ImageWork(); decodes != 0 || renders != 0 {
		t.Fatalf("ImageInfo work = %d decodes, %d renders; want 0, 0", decodes, renders)
	}
	if opens := lib.SourceOpens(); opens != initialOpens {
		t.Fatalf("ImageInfo opened sources: %d -> %d", initialOpens, opens)
	}

	if tag, err := lib.ValidateImage(t.Context(), book.ID, library.CoverImage); err != nil || tag != info.ETag {
		t.Fatalf("ValidateImage = %q, %v; want %q, nil", tag, err, info.ETag)
	}
	decodes, renders := lib.ImageWork()
	if decodes != 1 || renders != 0 {
		t.Fatalf("uncached validation work = %d decodes, %d renders; want 1, 0", decodes, renders)
	}
	if entries, err := os.ReadDir(filepath.Join(cacheDir, "thumbs")); err == nil {
		for _, entry := range entries {
			if filepath.Ext(entry.Name()) == ".jpg" {
				t.Fatalf("validation wrote cached JPEG %q", entry.Name())
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read thumb cache: %v", err)
	}

	data, tag, err := lib.Image(t.Context(), book.ID, library.CoverImage)
	if err != nil || len(data) == 0 || tag != info.ETag {
		t.Fatalf("Image = %d bytes, %q, %v; want %q", len(data), tag, err, info.ETag)
	}
	decodes, renders = lib.ImageWork()
	if decodes != 2 || renders != 2 {
		t.Fatalf("render work = %d decodes, %d renders; want 2, 2", decodes, renders)
	}

	beforeOpens := lib.SourceOpens()
	beforeDecodes, beforeRenders := lib.ImageWork()
	cached, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage)
	if err != nil {
		t.Fatalf("cached ImageInfo: %v", err)
	}
	if !cached.Cached || cached.Size != int64(len(data)) || cached.ETag != tag {
		t.Fatalf("cached info = %+v, want cached size %d tag %q", cached, len(data), tag)
	}
	if validated, err := lib.ValidateImage(t.Context(), book.ID, library.CoverImage); err != nil || validated != tag {
		t.Fatalf("cached ValidateImage = %q, %v; want %q, nil", validated, err, tag)
	}
	if again, againTag, err := lib.Image(t.Context(), book.ID, library.CoverImage); err != nil || !bytes.Equal(again, data) || againTag != tag {
		t.Fatalf("cached Image = %d bytes, %q, %v", len(again), againTag, err)
	}
	if decodes, renders := lib.ImageWork(); decodes != beforeDecodes || renders != beforeRenders {
		t.Fatalf("cached requests changed work from %d/%d to %d/%d", beforeDecodes, beforeRenders, decodes, renders)
	}
	if opens := lib.SourceOpens(); opens != beforeOpens {
		t.Fatalf("cached requests opened sources: %d -> %d", beforeOpens, opens)
	}

	if err := os.Remove(filepath.Join(dir, "Book.epub")); err != nil {
		t.Fatal(err)
	}
	offline, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage)
	if err != nil || !offline.Cached || offline.Size != int64(len(data)) {
		t.Fatalf("offline cached ImageInfo = %+v, %v", offline, err)
	}
	if validated, err := lib.ValidateImage(t.Context(), book.ID, library.CoverImage); err != nil || validated != tag {
		t.Fatalf("offline cached ValidateImage = %q, %v", validated, err)
	}
	if again, _, err := lib.Image(t.Context(), book.ID, library.CoverImage); err != nil || !bytes.Equal(again, data) {
		t.Fatalf("offline cached Image = %d bytes, %v", len(again), err)
	}
	if decodes, renders := lib.ImageWork(); decodes != beforeDecodes || renders != beforeRenders {
		t.Fatalf("offline cached requests changed work from %d/%d to %d/%d", beforeDecodes, beforeRenders, decodes, renders)
	}
}

func TestImageInfoAndValidateKnownFailures(t *testing.T) {
	t.Run("unknown book and invalid kind", func(t *testing.T) {
		dir := t.TempDir()
		writePNGCoverBook(t, dir, "Book.epub", 20, 30)
		lib := openCached(t, dir, t.TempDir(), nil)
		book := lib.List()[0]
		for _, tc := range []struct {
			id   string
			kind library.ImageKind
		}{
			{"urn:colophon:edition:unknown", library.CoverImage},
			{book.ID, library.ImageKind("other")},
		} {
			if _, err := lib.ImageInfo(t.Context(), tc.id, tc.kind); !errors.Is(err, library.ErrNotFound) {
				t.Fatalf("ImageInfo(%q, %q) err = %v, want ErrNotFound", tc.id, tc.kind, err)
			}
			if _, err := lib.ValidateImage(t.Context(), tc.id, tc.kind); !errors.Is(err, library.ErrNotFound) {
				t.Fatalf("ValidateImage(%q, %q) err = %v, want ErrNotFound", tc.id, tc.kind, err)
			}
		}
		if decodes, renders := lib.ImageWork(); decodes != 0 || renders != 0 {
			t.Fatalf("missing metadata work = %d/%d, want 0/0", decodes, renders)
		}
	})

	t.Run("no cover", func(t *testing.T) {
		dir := t.TempDir()
		writeBook(t, dir, "NoCover.epub", epubtest.Book{Title: "No Cover"})
		lib := openCached(t, dir, t.TempDir(), nil)
		book := lib.List()[0]
		if _, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage); !errors.Is(err, library.ErrNotFound) {
			t.Fatalf("ImageInfo no cover err = %v, want ErrNotFound", err)
		}
		if _, err := lib.ValidateImage(t.Context(), book.ID, library.CoverImage); !errors.Is(err, library.ErrNotFound) {
			t.Fatalf("ValidateImage no cover err = %v, want ErrNotFound", err)
		}
		if decodes, renders := lib.ImageWork(); decodes != 0 || renders != 0 {
			t.Fatalf("no cover work = %d/%d, want 0/0", decodes, renders)
		}
	})

	t.Run("known broken", func(t *testing.T) {
		dir := t.TempDir()
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 50, 80))); err != nil {
			t.Fatal(err)
		}
		writeBook(t, dir, "Broken.epub", epubtest.Book{
			Title: "Broken",
			Covers: []epubtest.CoverSpec{{
				Path:      "cover.png",
				MediaType: "image/png",
				Body:      b.String()[:33],
			}},
		})
		lib := openCached(t, dir, t.TempDir(), nil)
		book := lib.List()[0]
		if info, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage); err != nil || info.Cached {
			t.Fatalf("initial broken ImageInfo = %+v, %v", info, err)
		}
		if _, err := lib.ValidateImage(t.Context(), book.ID, library.CoverImage); !errors.Is(err, library.ErrNotFound) {
			t.Fatalf("ValidateImage broken err = %v, want ErrNotFound", err)
		}
		if decodes, renders := lib.ImageWork(); decodes != 1 || renders != 0 {
			t.Fatalf("broken validation work = %d/%d, want 1/0", decodes, renders)
		}
		if _, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage); !errors.Is(err, library.ErrNotFound) {
			t.Fatalf("known-broken ImageInfo err = %v, want ErrNotFound", err)
		}
		if _, err := lib.ValidateImage(t.Context(), book.ID, library.CoverImage); !errors.Is(err, library.ErrNotFound) {
			t.Fatalf("known-broken ValidateImage err = %v, want ErrNotFound", err)
		}
		if decodes, renders := lib.ImageWork(); decodes != 1 || renders != 0 {
			t.Fatalf("known-broken work = %d/%d, want 1/0", decodes, renders)
		}
	})

	t.Run("unavailable source", func(t *testing.T) {
		dir := t.TempDir()
		writePNGCoverBook(t, dir, "Gone.epub", 20, 30)
		lib := openCached(t, dir, t.TempDir(), nil)
		book := lib.List()[0]
		if _, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, "Gone.epub")); err != nil {
			t.Fatal(err)
		}
		if _, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage); !errors.Is(err, library.ErrUnavailable) {
			t.Fatalf("missing-source ImageInfo err = %v, want ErrUnavailable", err)
		}
		if _, err := lib.ValidateImage(t.Context(), book.ID, library.CoverImage); !errors.Is(err, library.ErrUnavailable) {
			t.Fatalf("missing-source ValidateImage err = %v, want ErrUnavailable", err)
		}
		if decodes, renders := lib.ImageWork(); decodes != 0 || renders != 0 {
			t.Fatalf("missing-source work = %d/%d, want 0/0", decodes, renders)
		}
	})

	t.Run("mismatched source", func(t *testing.T) {
		dir := t.TempDir()
		writePNGCoverBook(t, dir, "Changed.epub", 20, 30)
		path := filepath.Join(dir, "Changed.epub")
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		lib := openCached(t, dir, t.TempDir(), nil)
		book := lib.List()[0]
		changed := append([]byte(nil), data...)
		changed[len(changed)/2] ^= 0xff
		if err := os.WriteFile(path, changed, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
		if _, err := lib.ImageInfo(t.Context(), book.ID, library.CoverImage); !errors.Is(err, library.ErrUnavailable) {
			t.Fatalf("mismatched-source ImageInfo err = %v, want ErrUnavailable", err)
		}
		if _, err := lib.ValidateImage(t.Context(), book.ID, library.CoverImage); !errors.Is(err, library.ErrUnavailable) {
			t.Fatalf("mismatched-source ValidateImage err = %v, want ErrUnavailable", err)
		}
		if decodes, renders := lib.ImageWork(); decodes != 0 || renders != 0 {
			t.Fatalf("mismatched-source work = %d/%d, want 0/0", decodes, renders)
		}
	})

	t.Run("canceled context", func(t *testing.T) {
		dir := t.TempDir()
		writePNGCoverBook(t, dir, "Book.epub", 20, 30)
		lib := openCached(t, dir, t.TempDir(), nil)
		book := lib.List()[0]
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := lib.ImageInfo(ctx, book.ID, library.CoverImage); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled ImageInfo err = %v, want context.Canceled", err)
		}
		if _, err := lib.ValidateImage(ctx, book.ID, library.CoverImage); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled ValidateImage err = %v, want context.Canceled", err)
		}
		if decodes, renders := lib.ImageWork(); decodes != 0 || renders != 0 {
			t.Fatalf("canceled work = %d/%d, want 0/0", decodes, renders)
		}
	})
}
