package bookagent

import (
	"strings"
	"testing"
)

const row = `"A, B.epub",fiction,"mystery; space opera; Mystery",novel,42311,novel,141,210,1997,"First, Last",2.5,/works/OL1W,curated+derived`

func TestLibraryCSV(t *testing.T) {
	table, err := Parse([]byte("\ufeff" + header + "\r\n" + row + "\r\nempty.epub,,,,,,,,,,,,\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	c := table.Rows["A, B.epub"]
	if len(table.Rows) != 2 || c.Kind != "fiction" || strings.Join(c.Genres, ",") != "mystery,space opera" || c.Form != "novel" || c.WordCount != 42311 || c.LengthClass != "novel" || c.PagesEst != 141 || c.PagesPrint != 210 || c.FirstPublishYear != 1997 || c.Series != "First, Last" || c.SeriesIndex != "2.5" || c.WorkKey != "/works/OL1W" || c.Source != "curated+derived" {
		t.Fatalf("unexpected classification %+v", c)
	}
	if table.Rows["empty.epub"].SeriesIndex != "" {
		t.Fatal("invented position")
	}
}

func TestInvalidTableNeverReturnsPartialData(t *testing.T) {
	for _, bad := range []string{
		"", header, strings.Replace(header, "kind", "genre", 1) + "\n" + row,
		header + "\n" + row + "\n" + row, header + "\n" + row + "\npartial.epub,fiction", header + "\n" + row + "\n\"unterminated",
		header + "\n" + strings.Replace(row, "2.5", "NaN", 1), header + "\n" + strings.Replace(row, "42311", "-5", 1),
		header + "\n" + strings.Replace(row, "A, B.epub", "../book.epub", 1),
	} {
		if table, err := Parse([]byte(bad)); err == nil || table != nil {
			t.Fatalf("accepted malformed CSV %q", bad)
		}
	}
}

func FuzzLibraryCSV(f *testing.F) {
	f.Add([]byte(header + "\n" + row))
	f.Add([]byte(header + "\npartial,"))
	f.Fuzz(func(t *testing.T, data []byte) {
		table, err := Parse(data)
		if (err == nil) != (table != nil) {
			t.Fatal("partial result")
		}
	})
}
