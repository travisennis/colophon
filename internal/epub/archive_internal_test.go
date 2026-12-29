package epub

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
)

type centralDirectoryTracker struct {
	reader       io.ReaderAt
	centralStart int64
	centralReads int
}

func (t *centralDirectoryTracker) ReadAt(p []byte, off int64) (int, error) {
	if off >= t.centralStart {
		t.centralReads++
	}
	return t.reader.ReadAt(p, off)
}

func zipCentralDirectoryStart(t testing.TB, data []byte) int64 {
	t.Helper()
	end := bytes.LastIndex(data, []byte("PK\x05\x06"))
	if end < 0 || end+zipEndRecordSize > len(data) {
		t.Fatal("archive has no end of central directory record")
	}
	return int64(binary.LittleEndian.Uint32(data[end+16 : end+20]))
}

func TestArchiveReusesCentralDirectoryAcrossReads(t *testing.T) {
	raster := testCoverPNG(t)
	extra := []epubtest.File{
		{Name: "OEBPS/cover.xhtml", Body: `<html xmlns="http://www.w3.org/1999/xhtml"><body><img src="art.png"/></body></html>`},
		{Name: "OEBPS/art.png", Body: string(raster)},
		{Name: "OEBPS/second.png", Body: string(raster)},
	}
	for i := 0; i < 128; i++ {
		extra = append(extra, epubtest.File{
			Name: fmt.Sprintf("OEBPS/padding-%03d.txt", i),
			Body: "padding",
		})
	}
	data, err := epubtest.Build(epubtest.Book{Title: "Reuse", ExtraFiles: extra})
	if err != nil {
		t.Fatal(err)
	}

	tracker := &centralDirectoryTracker{
		reader:       bytes.NewReader(data),
		centralStart: zipCentralDirectoryStart(t, data),
	}
	archive, err := OpenArchive(tracker, int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if tracker.centralReads == 0 {
		t.Fatal("OpenArchive did not read the central directory")
	}

	tracker.centralReads = 0
	if _, _, err := archive.Read(); err != nil {
		t.Fatal(err)
	}
	if tracker.centralReads != 0 {
		t.Fatalf("Archive.Read performed %d central-directory reads", tracker.centralReads)
	}

	covers := []Cover{
		{Path: "OEBPS/cover.xhtml", MediaType: "application/xhtml+xml"},
		{Path: "OEBPS/art.png"},
		{Path: "OEBPS/second.png"},
	}
	for _, cover := range covers {
		tracker.centralReads = 0
		got, err := archive.CoverData(cover)
		if err != nil {
			t.Fatalf("CoverData(%s): %v", cover.Path, err)
		}
		if !bytes.Equal(got, raster) {
			t.Fatalf("CoverData(%s) returned wrong image bytes", cover.Path)
		}
		if tracker.centralReads != 0 {
			t.Fatalf("CoverData(%s) performed %d central-directory reads", cover.Path, tracker.centralReads)
		}
	}
}

func TestCoverDataRejectsDuplicateIndexedEntry(t *testing.T) {
	raster := testCoverPNG(t)
	data, err := epubtest.Build(epubtest.Book{
		Title: "Duplicate",
		ExtraFiles: []epubtest.File{
			{Name: "OEBPS/duplicate.png", Body: string(raster)},
			{Name: "OEBPS/duplicate.png", Body: string(raster)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cover := Cover{Path: "OEBPS/duplicate.png"}
	if _, err := CoverData(bytes.NewReader(data), int64(len(data)), cover); !errors.Is(err, errCover) || !strings.Contains(err.Error(), "duplicate archive entry") {
		t.Fatalf("CoverData error = %v, want duplicate entry error wrapping errCover", err)
	}
	archive, err := OpenArchive(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := archive.CoverData(cover); !errors.Is(err, errCover) || !strings.Contains(err.Error(), "duplicate archive entry") {
		t.Fatalf("Archive.CoverData error = %v, want duplicate entry error wrapping errCover", err)
	}
}

func BenchmarkCoverLookup(b *testing.B) {
	raster := testCoverPNG(b)
	extra := []epubtest.File{{Name: "OEBPS/art.png", Body: string(raster)}}
	for i := 0; i < 256; i++ {
		extra = append(extra, epubtest.File{
			Name: fmt.Sprintf("OEBPS/padding-%03d.txt", i),
			Body: "padding",
		})
	}
	data, err := epubtest.Build(epubtest.Book{Title: "Benchmark", ExtraFiles: extra})
	if err != nil {
		b.Fatal(err)
	}
	archive, err := OpenArchive(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		b.Fatal(err)
	}
	cover := Cover{Path: "OEBPS/art.png"}

	b.Run("reused archive", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := archive.CoverData(cover); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("reparse per call", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := CoverData(bytes.NewReader(data), int64(len(data)), cover); err != nil {
				b.Fatal(err)
			}
		}
	})
}
