package library_test

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	"github.com/travisennis/colophon/internal/library"
)

func TestImageCacheReuseAndReplacement(t *testing.T) {
	dir, base := t.TempDir(), t.TempDir()
	put := func(name string, w int) {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, 600))); err != nil {
			t.Fatal(err)
		}
		writeBook(t, dir, name+".epub", epubtest.Book{
			Title: name, Identifier: "urn:fixture:" + name,
			Covers: []epubtest.CoverSpec{{Path: "cover.png", MediaType: "image/png", Body: b.String()}},
		})
	}
	put("Alpha", 400)
	put("Beta", 300)
	l := openCached(t, dir, base, nil)
	books := l.List()
	kinds := []library.ImageKind{library.CoverImage, library.Thumbnail}
	before := l.SourceOpens()
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			b, tag, err := l.Image(t.Context(), books[0].ID, kinds[i%2])
			if err != nil || len(b) == 0 || tag == "" {
				t.Errorf("concurrent image: %s %v", tag, err)
			}
		})
	}
	wg.Wait()
	if got := l.SourceOpens() - before; got != 1 {
		t.Fatalf("concurrent misses opened source %d times", got)
	}
	type result struct{ data, tag string }
	fetch := func(lib *library.Library) map[string]result {
		out := map[string]result{}
		for _, book := range books {
			for _, kind := range kinds {
				b, tag, err := lib.Image(t.Context(), book.ID, kind)
				if err != nil {
					t.Fatal(err)
				}
				out[book.Title+string(kind)] = result{string(b), tag}
			}
		}
		return out
	}
	original := fetch(l)
	closeLib(t, l)
	warm := openCached(t, dir, base, nil)
	for k, v := range fetch(warm) {
		if v != original[k] {
			t.Fatalf("changed on restart: %s", k)
		}
	}
	if warm.SourceOpens() != 0 {
		t.Fatal("restart read original EPUB")
	}
	closeLib(t, warm)
	put("Alpha", 501)
	changed := openCached(t, dir, base, nil)
	before = changed.SourceOpens()
	updated := fetch(changed)
	if changed.SourceOpens()-before != 1 {
		t.Fatal("expected exactly one image cache miss")
	}
	for _, kind := range kinds {
		a, b := "Alpha"+string(kind), "Beta"+string(kind)
		if updated[a].data == original[a].data || updated[a].tag == original[a].tag || updated[b] != original[b] {
			t.Fatalf("wrong invalidation for %s", kind)
		}
	}
	cache, err := library.CacheDir(dir, base)
	if err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(filepath.Join(cache, "thumbs"))
	if err != nil || len(files) != 6 {
		t.Fatalf("cache files %v, err %v", files, err)
	}
	for _, f := range files {
		info, err := f.Info()
		if err != nil || info.Mode().Perm() != 0600 || filepath.Ext(f.Name()) != ".jpg" {
			t.Errorf("unexpected file %s (%v)", f.Name(), err)
		}
	}

	// Simulate an upgrade with only files from an older recipe present.
	for _, f := range files {
		path := filepath.Join(cache, "thumbs", f.Name())
		if err := os.Rename(path, path+".previous"); err != nil {
			t.Fatal(err)
		}
	}
	before = changed.SourceOpens()
	fetch(changed)
	if changed.SourceOpens()-before != 2 {
		t.Fatal("obsolete cache entries prevented regeneration")
	}
}
