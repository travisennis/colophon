package bookagent

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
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

func TestSeriesIndexDecimalOnly(t *testing.T) {
	for _, index := range []string{"0", "1", "2.5", "-1.25", "+3.5", ".5", "5."} {
		data := header + "\n" + strings.Replace(row, ",2.5,", ","+index+",", 1) + "\n"
		table, err := Parse([]byte(data))
		if err != nil {
			t.Fatalf("rejected decimal series_index %q: %v", index, err)
		}
		if got := table.Rows["A, B.epub"].SeriesIndex; got != index {
			t.Fatalf("series_index = %q, want %q", got, index)
		}
	}
	for _, index := range []string{"0x1p2", "0X1P2", "0x1.8p1", "1_0", "1_0.5", "1e2", "NaN", "Inf", ".", "1.2.3"} {
		data := header + "\n" + strings.Replace(row, ",2.5,", ","+index+",", 1) + "\n"
		if table, err := Parse([]byte(data)); err == nil || table != nil {
			t.Fatalf("accepted non-decimal series_index %q", index)
		}
	}
}

func TestReadRejectsSameSizeInPlaceRewrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "library.csv")
	original := []byte(header + "\n" + row + "\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, known := fileChangeTime(before); !known {
		t.Skip("platform does not expose inode change time")
	}
	replacement := bytes.Replace(original, []byte("fiction"), []byte("fantasy"), 1)
	if len(replacement) != len(original) || bytes.Equal(replacement, original) {
		t.Fatal("test replacement must preserve size and change contents")
	}
	afterRead := func() {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			t.Error(err)
			return
		}
		_, writeErr := f.WriteAt(replacement, 0)
		if err := f.Close(); writeErr == nil {
			writeErr = err
		}
		if writeErr != nil {
			t.Error(writeErr)
			return
		}
		if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
			t.Error(err)
		}
	}
	data, err := readClassification(path, afterRead)
	if err == nil || data != nil {
		t.Fatalf("accepted same-size in-place CSV rewrite: %q", data)
	}
}

func TestReadAcceptsStableCSV(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.csv")
	want := []byte(header + "\n" + row + "\n")
	if err := os.WriteFile(path, want, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("read changed file contents")
	}
}

func classificationCSV(genre string, rows int) []byte {
	var b strings.Builder
	b.WriteString(header)
	b.WriteByte('\n')
	for i := 0; i < rows; i++ {
		fmt.Fprintf(&b, "book%05d.epub,%s,fantasy,novel,54000,novel,180,212,1998,Orbit,2.5,OL1W,curated\n", i, genre)
	}
	return []byte(b.String())
}

func TestReadRejectsConcurrentInPlaceRewrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.csv")
	first := classificationCSV("fiction", 30000)
	second := classificationCSV("fantasy", 30000)
	if len(first) != len(second) || bytes.Equal(first, second) {
		t.Fatal("test payloads must preserve size and differ")
	}
	if err := os.WriteFile(path, first, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, known := fileChangeTime(before); !known {
		t.Skip("platform does not expose inode change time")
	}
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			done <- err
			return
		}
		defer func() { _ = f.Close() }()
		for i := 0; ; i++ {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			payload := first
			if i%2 == 1 {
				payload = second
			}
			if _, err := f.WriteAt(payload, 0); err != nil {
				done <- err
				return
			}
			if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
				done <- err
				return
			}
		}
	}()
	torn := false
	for i := 0; i < 8 && !torn; i++ {
		got, err := Read(path)
		if err != nil {
			continue
		}
		torn = !bytes.Equal(got, first) && !bytes.Equal(got, second)
	}
	close(stop)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if torn {
		t.Fatal("Read returned a torn CSV during an in-place rewrite")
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
