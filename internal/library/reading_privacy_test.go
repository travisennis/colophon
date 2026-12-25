package library

import (
	"io"
	"path/filepath"
	"testing"

	"github.com/travisennis/colophon/internal/config"
)

// An edit to non-exportable fields must not invalidate any feed, even when
// other information from the same CSV is shared.
func TestPrivateEditsDoNotChangeFeed(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Reading{HistoryCSV: filepath.Join(dir, "history"), ShortlistCSV: filepath.Join(dir, "short"), SetAsideCSV: filepath.Join(dir, "stop"), ExposeReading: "shortlist,set-aside,read"}
	source := classifications{configFile: "example"}
	base := &Library{books: []entry{{pub: Publication{Title: "North", Creators: []string{"Author"}, Filename: "north.epub", ID: "book"}}}, byID: map[string]int{"book": 0}}
	var last *Library
	for _, value := range []string{"2000", "2010"} {
		putFile(t, cfg.ShortlistCSV, "filename,note\nnorth.epub,private "+value)
		putFile(t, cfg.HistoryCSV, "title,author,publication_year,isbn,date_read\nNorth,Author,,,1/1/"+value)
		putFile(t, cfg.SetAsideCSV, "title,author,isbn,date_stopped,reason\nNorth,Author,,1/1/"+value+",secret "+value)
		if !source.reading.poll(cfg, true, io.Discard) {
			t.Fatal("source not loaded")
		}
		next := source.apply(base, last, io.Discard)
		if last != nil && (next.overlayDigest != last.overlayDigest || next.catalogUpdated != last.catalogUpdated || next.books[0].pub.Updated != last.books[0].pub.Updated) {
			t.Fatal("private edits changed validators")
		}
		r := next.books[0].pub.Reading
		if !r.Has(Read) || !r.Has(SetAside) || !r.Has(Shortlist) || r.Has(History) {
			t.Fatal(r)
		}
		last = next
	}
}
