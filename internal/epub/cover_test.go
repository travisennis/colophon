package epub

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"testing"
	"unicode/utf16"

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
	name, err = coverImagePath([]byte(`<!DOCTYPE html><HTML><BODY><IMG SRC=art.png></BODY></HTML>`), "OEBPS")
	if err != nil || name != "OEBPS/art.png" {
		t.Fatalf("HTML image %q: %v", name, err)
	}
	if name, err := coverImagePath([]byte(`<!DOCTYPE html><HTML><BODY><P>No image&nbsp;</P></BODY></HTML>`), "OEBPS"); !errors.Is(err, errCover) {
		t.Fatalf("HTML without image = %q, %v; want errCover", name, err)
	}
	name, err = coverImagePath([]byte(`<html><script>var cover = "<img src='wrong.png'>";</script><body><img src="art.png"></body></html>`), "OEBPS")
	if err != nil || name != "OEBPS/art.png" {
		t.Fatalf("HTML image after script %q: %v", name, err)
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

func testCoverPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeCoverUTF16(s string, order binary.ByteOrder, bom bool) string {
	units := utf16.Encode([]rune(s))
	out := make([]byte, 0, len(units)*2+2)
	if bom {
		if order == binary.LittleEndian {
			out = append(out, 0xff, 0xfe)
		} else {
			out = append(out, 0xfe, 0xff)
		}
	}
	var buf [2]byte
	for _, unit := range units {
		order.PutUint16(buf[:], unit)
		out = append(out, buf[:]...)
	}
	return string(out)
}

func TestCoverDataDocuments(t *testing.T) {
	raster := testCoverPNG(t)
	utf16Doc := encodeCoverUTF16(`<?xml version="1.0" encoding="UTF-16"?><html xmlns="http://www.w3.org/1999/xhtml"><body><img src="art.png"/></body></html>`, binary.LittleEndian, true)
	tests := []struct {
		name  string
		cover epubtest.CoverSpec
	}{
		{
			name: "SVG document with uppercase media type",
			cover: epubtest.CoverSpec{
				Path:      "cover-art",
				MediaType: "IMAGE/SVG+XML",
				Body:      `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="art.png"/></svg>`,
			},
		},
		{
			name: "non-XML HTML with uppercase media type",
			cover: epubtest.CoverSpec{
				Path:      "cover-page",
				MediaType: "TEXT/HTML",
				Method:    "guide",
				Body:      `<!DOCTYPE html><HTML><HEAD><META CHARSET="utf-8"><TITLE>Cover</TITLE></HEAD><BODY><P>Cover&nbsp;page</P><IMG SRC=art.png></BODY></HTML>`,
			},
		},
		{
			name: "XHTML with no extension and uppercase media type",
			cover: epubtest.CoverSpec{
				Path:      "cover-doc",
				MediaType: "APPLICATION/XHTML+XML",
				Body:      `<html xmlns="http://www.w3.org/1999/xhtml"><body><img src="art.png"/></body></html>`,
			},
		},
		{
			name: "XHTML UTF-16 BOM",
			cover: epubtest.CoverSpec{
				Path:      "utf16.xhtml",
				MediaType: "application/xhtml+xml",
				Body:      utf16Doc,
			},
		},
		{
			name: "XHTML declared windows-1252",
			cover: epubtest.CoverSpec{
				Path:      "legacy.xhtml",
				MediaType: "application/xhtml+xml",
				Body:      "<?xml version=\"1.0\" encoding=\"windows-1252\"?><html xmlns=\"http://www.w3.org/1999/xhtml\"><body><img alt=\"Caf\xe9\" src=\"art.png\"/></body></html>",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive, err := epubtest.Build(epubtest.Book{
				Title:      "Cover",
				Covers:     []epubtest.CoverSpec{tt.cover},
				ExtraFiles: []epubtest.File{{Name: "OEBPS/art.png", Body: string(raster)}},
			})
			if err != nil {
				t.Fatal(err)
			}
			pub, warnings, err := Read(bytes.NewReader(archive), int64(len(archive)))
			if err != nil {
				t.Fatal(err)
			}
			if len(warnings) != 0 || pub.Cover == nil {
				t.Fatalf("cover = %+v, warnings = %v", pub.Cover, warnings)
			}
			data, err := CoverData(bytes.NewReader(archive), int64(len(archive)), *pub.Cover)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, raster) {
				t.Fatal("cover data does not match referenced raster")
			}
		})
	}
}

func TestCoverDataRejectsInvalidDocumentEncoding(t *testing.T) {
	raster := testCoverPNG(t)
	for name, body := range map[string]string{
		"unsupported charset": `<?xml version="1.0" encoding="x-not-a-charset"?><html xmlns="http://www.w3.org/1999/xhtml"><body><img src="art.png"/></body></html>`,
		"malformed UTF-16":    string([]byte{0xff, 0xfe, '<'}),
	} {
		t.Run(name, func(t *testing.T) {
			archive, err := epubtest.Build(epubtest.Book{
				Title: "Cover",
				Covers: []epubtest.CoverSpec{{
					Path: "cover.xhtml", MediaType: "application/xhtml+xml", Body: body,
				}},
				ExtraFiles: []epubtest.File{{Name: "OEBPS/art.png", Body: string(raster)}},
			})
			if err != nil {
				t.Fatal(err)
			}
			pub, _, err := Read(bytes.NewReader(archive), int64(len(archive)))
			if err != nil || pub.Cover == nil {
				t.Fatalf("cover = %+v, err = %v", pub.Cover, err)
			}
			if _, err := CoverData(bytes.NewReader(archive), int64(len(archive)), *pub.Cover); !errors.Is(err, errCover) {
				t.Fatalf("CoverData error = %v, want errCover", err)
			}
		})
	}
}
