package epub_test

import (
	"bytes"
	"testing"

	"github.com/travisennis/colophon/internal/epub"
	"github.com/travisennis/colophon/internal/epub/epubtest"
)

func FuzzRead(f *testing.F) {
	valid, err := epubtest.Build(epubtest.Book{Title: "Fuzz", Creators: []string{"A"}})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(valid)
	f.Add([]byte(""))
	f.Add([]byte("PK\x03\x04"))
	f.Add([]byte(`<container><rootfiles><rootfile full-path="../x" media-type="application/oebps-package+xml"/></rootfiles></container>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		_, _, _ = epub.Read(bytes.NewReader(data), int64(len(data)))
	})
}
