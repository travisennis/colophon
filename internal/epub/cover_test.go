package epub

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
)

func TestCoverPageReferences(t *testing.T) {
	for _, src := range []string{"https://example.org/a.jpg", "//example.org/a.jpg", "data:image/png,invalid", "../../a.jpg", "%2e%2e/%2e%2e/a.jpg", "/absolute.jpg"} {
		if name, err := coverImagePath([]byte(`<img src="`+src+`"/>`), "OEBPS"); err == nil {
			t.Errorf("accepted %q as %q", src, name)
		}
	}
	name, err := coverImagePath([]byte(`<svg xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="art.png"/></svg>`), "OEBPS")
	if err != nil || name != "OEBPS/art.png" {
		t.Fatalf("SVG image %q: %v", name, err)
	}
}

func TestCoverPixelBound(t *testing.T) {
	// Change the IHDR dimensions and checksum without allocating a huge image.
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	binary.BigEndian.PutUint32(b[16:20], 5000)
	binary.BigEndian.PutUint32(b[20:24], 5000)
	binary.BigEndian.PutUint32(b[29:33], crc32.ChecksumIEEE(b[12:29]))
	if _, err := png.DecodeConfig(bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
	archive, err := epubtest.Build(epubtest.Book{Title: "Large", Covers: []epubtest.CoverSpec{{Path: "art.png", Body: string(b)}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CoverData(bytes.NewReader(archive), int64(len(archive)), Cover{Path: "OEBPS/art.png"}); err != errCover {
		t.Fatalf("pixel limit error = %v", err)
	}
}
