package library

import (
	"bytes"
	"github.com/travisennis/colophon/internal/bookagent"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub"
	"github.com/travisennis/colophon/internal/epub/epubtest"
)

const csvHeader = "filename,kind,genre,form,word_count,length_class,pages_est,pages_print,first_publish_year,series,series_index,ol_work_key,source\n"
const csvRow = "book.epub,fiction,fantasy; mystery,novel,54000,novel,180,212,1998,Orbit,2.5,OL1W,curated\n"

func putFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestClassificationTransactions(t *testing.T) {
	dir := t.TempDir()
	cfg, table := filepath.Join(dir, "settings.json"), filepath.Join(dir, "table.csv")
	putFile(t, cfg, `{"libraryCSV":"table.csv"}`)
	putFile(t, table, csvHeader+csvRow)
	s := classifications{configFile: cfg}
	var log bytes.Buffer
	if !s.poll(true, &log) || s.table == nil {
		t.Fatal(log.String())
	}
	original := s.table
	for _, broken := range []string{"", csvHeader, csvHeader + "book.epub,fiction,", csvHeader + csvRow + csvRow, csvHeader + csvRow + "\"partial"} {
		putFile(t, table, broken)
		for range 4 {
			if s.poll(false, &log) || s.table != original {
				t.Fatal("partial write replaced good table")
			}
		}
	}
	putFile(t, table, strings.Replace(csvHeader+csvRow, "fantasy", "horror", 1))
	if s.poll(false, &log) || s.table != original {
		t.Fatal("accepted unstable CSV")
	}
	if !s.poll(false, &log) || s.table == original {
		t.Fatal("never recovered")
	}
	putFile(t, cfg, `{"libraryCSV":`)
	if s.poll(false, &log) || s.table == nil {
		t.Fatal("invalid JSON replaced good table")
	}
	putFile(t, cfg, `{"libraryCSV":"missing.csv"}`)
	if !s.poll(false, &log) || s.table != nil {
		t.Fatal("previous source remained visible after switch")
	}
	if strings.Contains(log.String(), dir) || strings.Contains(log.String(), "book.epub") {
		t.Fatal("diagnostic leaked path")
	}
}

func TestClassificationsStaySeparate(t *testing.T) {
	dir, base, data := t.TempDir(), t.TempDir(), t.TempDir()
	cfg := filepath.Join(data, "config.json")
	putFile(t, cfg, `{"libraryCSV":"library.csv"}`)
	csv := filepath.Join(data, "library.csv")
	putFile(t, csv, csvHeader+csvRow+"Book.epub,wrong,,,,,,,,,,,\n")
	writeInternalBook(t, dir, "book.epub", epubtest.Book{Title: "First", Dates: []epubtest.DateSpec{{Text: "2010"}}, Series: []epubtest.SeriesSpec{{Name: "Orbit", Type: "series", Position: "8"}}})
	report, err := CheckWithCSV(dir, csv)
	if err != nil || report.Classifications == nil || *report.Classifications != (ClassificationTotals{Matched: 1, Unmatched: 1, Conflicts: 1}) {
		t.Fatalf("report %+v %v", report, err)
	}
	lib, err := Open(dir, WithCacheDir(base), WithConfigFile(cfg))
	if err != nil {
		t.Fatal(err)
	}
	p := lib.List()[0]
	if p.Classification == nil || p.Classification.Kind != "fiction" || len(p.Conflicts()) != 2 || p.Series[0].Position != 8 || p.ShelfSeries()[0].Position != 2.5 {
		t.Fatalf("metadata %+v", p)
	}
	p.Classification.Genres[0] = "changed"
	again, _ := lib.Get(p.ID)
	if again.Classification.Genres[0] != "fantasy" {
		t.Fatal("mutable classification")
	}
	if err := lib.Close(); err != nil {
		t.Fatal(err)
	}
	clean, err := Open(dir, WithCacheDir(base))
	if err != nil {
		t.Fatal(err)
	}
	defer clean.Close()
	raw := clean.List()[0]
	if clean.SourceOpens() != 0 || raw.Classification != nil || raw.ID != p.ID || strings.Contains(raw.Search.Text, "fantasy") || raw.Series[0].Position != 8 {
		t.Fatal("CSV leaked into cache")
	}
}

func TestBlankClassificationPreservesEPUB(t *testing.T) {
	table, err := bookagent.Parse([]byte(csvHeader + "book.epub,,,,,,,,,,,,\n"))
	if err != nil {
		t.Fatal(err)
	}
	c := table.Rows["book.epub"]
	p := Publication{Series: []epub.Series{{Name: "Orbit", Position: 8, HasPosition: true}}, Classification: &c}
	if p.ShelfSeries()[0].Position != 8 || len(p.Conflicts()) > 0 {
		t.Fatal("empty cells replaced EPUB data")
	}
}
