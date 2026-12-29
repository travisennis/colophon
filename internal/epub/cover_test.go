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
	"golang.org/x/image/bmp"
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

func TestCoverPageDecoys(t *testing.T) {
	type testCase struct {
		name string
		doc  string
		want string
	}
	cases := []testCase{
		{
			name: "valid XML CDATA img decoy",
			doc:  `<html><body><![CDATA[a > <img src="decoy.png">]]></body></html>`,
		},
		{
			name: "valid XML CDATA image decoy",
			doc:  `<svg xmlns="http://www.w3.org/2000/svg"><![CDATA[a > <image href="decoy.png"/>]]></svg>`,
		},
		{
			name: "fallback CDATA img decoy",
			doc:  `<!DOCTYPE html><html><body><![CDATA[a > <img src="decoy.png">]]><img src=art.png></body></html>`,
			want: "OEBPS/art.png",
		},
		{
			name: "fallback CDATA image decoy",
			doc:  `<svg><![CDATA[a > <image xlink:href="decoy.png">]]><image xlink:href=art.png/></svg>`,
			want: "OEBPS/art.png",
		},
		{
			name: "fallback unclosed CDATA decoy",
			doc:  `<html><body><![CDATA[<img src="decoy.png">`,
		},
		{
			name: "fallback nested template decoys",
			doc:  `<html><body><template><template><img src="inner.png"></template><img src="outer.png"></template><img src=art.png></body></html>`,
			want: "OEBPS/art.png",
		},
	}
	for _, tag := range []string{"textarea", "template", "noscript", "script", "style"} {
		cases = append(cases,
			testCase{
				name: "valid XML skips " + tag,
				doc:  `<html><body><` + tag + `><img src="decoy.png"/><image xlink:href="other.png"/></` + tag + `><img src="art.png"/></body></html>`,
				want: "OEBPS/art.png",
			},
			testCase{
				name: "fallback skips " + tag,
				doc:  `<html><body><` + tag + `><img src="decoy.png"><image xlink:href="other.png"></` + tag + `><img src=art.png></body></html>`,
				want: "OEBPS/art.png",
			},
		)
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			name, err := coverImagePath([]byte(tt.doc), "OEBPS")
			if tt.want == "" {
				if !errors.Is(err, errCover) {
					t.Fatalf("coverImagePath = %q, %v; want errCover", name, err)
				}
				return
			}
			if err != nil || name != tt.want {
				t.Fatalf("coverImagePath = %q, %v; want %q", name, err, tt.want)
			}
		})
	}
}

func TestHTMLCoverFallbackSharedScanner(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{
			name: "compact unquoted xlink href",
			doc:  `<svg><image xlink:href=art.png/></svg>`,
			want: "OEBPS/art.png",
		},
		{
			name: "duplicate image href keeps first",
			doc:  `<svg><image href=first.png href=second.png/></svg>`,
			want: "OEBPS/first.png",
		},
		{
			name: "CDATA decoy",
			doc:  `<html><body><![CDATA[<img src="decoy.png">]]><img src=art.png></body></html>`,
			want: "OEBPS/art.png",
		},
		{
			name: "inert container decoy",
			doc:  `<html><body><template><img src="decoy.png"></template><img src=art.png></body></html>`,
			want: "OEBPS/art.png",
		},
		{
			name: "unclosed declaration",
			doc:  `<html><body><!DOCTYPE html`,
		},
		{
			name: "unclosed declaration hides image",
			doc:  `<html><body><!DOCTYPE <img src="art.png">`,
		},
		{
			name: "unclosed processing instruction",
			doc:  `<html><body><?xml version="1.0"`,
		},
		{
			name: "unclosed CDATA",
			doc:  `<html><body><![CDATA[<img src="decoy.png">`,
		},
		{
			name: "unclosed image tag retains reference",
			doc:  `<html><body><img src="art.png"`,
			want: "OEBPS/art.png",
		},
	}
	for _, tag := range []string{"textarea", "template", "noscript", "script", "style"} {
		tests = append(tests, struct {
			name string
			doc  string
			want string
		}{
			name: "inert " + tag + " decoy",
			doc:  `<html><body><` + tag + `><img src="decoy.png"></` + tag + `><img src=art.png></body></html>`,
			want: "OEBPS/art.png",
		})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := scanHTMLCoverImage([]byte(tt.doc), "OEBPS")
			if tt.want == "" {
				if ok {
					t.Fatalf("scanHTMLCoverImage = %q, true; want no image", got)
				}
				return
			}
			if !ok || got != tt.want {
				t.Fatalf("scanHTMLCoverImage = %q, %v; want %q", got, ok, tt.want)
			}
		})
	}
}

func TestCoverPageImageHref(t *testing.T) {
	tests := []struct {
		name    string
		doc     string
		want    string
		wantErr bool
	}{
		{
			name: "valid SVG xlink href",
			doc:  `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image xlink:href="art.png"/></svg>`,
			want: "OEBPS/art.png",
		},
		{
			name: "valid SVG plain href",
			doc:  `<svg xmlns="http://www.w3.org/2000/svg"><image href="art.png"/></svg>`,
			want: "OEBPS/art.png",
		},
		{
			name: "fallback uppercase xlink href",
			doc:  `<SVG><IMAGE XLINK:HREF=art.png/></SVG>`,
			want: "OEBPS/art.png",
		},
		{
			name: "fallback quoted xlink href",
			doc:  `<svg><image xlink:href="art.png" data=bad.value/></svg>`,
			want: "OEBPS/art.png",
		},
		{
			name: "fallback plain href",
			doc:  `<svg><image href=art.png/></svg>`,
			want: "OEBPS/art.png",
		},
		{
			name: "fallback namespace-equivalent href",
			doc:  `<svg><image xl:href=art.png/></svg>`,
			want: "OEBPS/art.png",
		},
		{
			name:    "img does not use xlink href",
			doc:     `<html><body><img xlink:href=art.png></body></html>`,
			wantErr: true,
		},
		{
			name:    "image does not use src",
			doc:     `<svg><image src=art.png/></svg>`,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, err := coverImagePath([]byte(tt.doc), "OEBPS")
			if tt.wantErr {
				if !errors.Is(err, errCover) {
					t.Fatalf("coverImagePath = %q, %v; want errCover", name, err)
				}
				return
			}
			if err != nil || name != tt.want {
				t.Fatalf("coverImagePath = %q, %v; want %q", name, err, tt.want)
			}
		})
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
	if _, err := CoverData(bytes.NewReader(archive), int64(len(archive)), Cover{Path: "OEBPS/art.png"}); !errors.Is(err, errCover) {
		t.Fatalf("pixel limit error = %v", err)
	}
}

func TestCoverDataFailuresWrapErrCover(t *testing.T) {
	var bmpImage bytes.Buffer
	if err := bmp.Encode(&bmpImage, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	archive := func(t *testing.T, files ...epubtest.File) []byte {
		t.Helper()
		data, err := epubtest.Build(epubtest.Book{Title: "Cover", ExtraFiles: files})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	tests := []struct {
		name    string
		archive []byte
		cover   Cover
	}{
		{
			name:    "missing entry",
			archive: archive(t),
			cover:   Cover{Path: "OEBPS/missing.png"},
		},
		{
			name: "oversized entry",
			archive: archive(t, epubtest.File{
				Name: "OEBPS/cover.png",
				Body: string(make([]byte, maxCoverBytes+1)),
			}),
			cover: Cover{Path: "OEBPS/cover.png"},
		},
		{
			name: "invalid document",
			archive: archive(t, epubtest.File{
				Name: "OEBPS/cover.xhtml",
				Body: `<html xmlns="http://www.w3.org/1999/xhtml"><body>No image</body></html>`,
			}),
			cover: Cover{Path: "OEBPS/cover.xhtml", MediaType: "application/xhtml+xml"},
		},
		{
			name: "unsupported image",
			archive: archive(t, epubtest.File{
				Name: "OEBPS/art.bmp",
				Body: bmpImage.String(),
			}),
			cover: Cover{Path: "OEBPS/art.bmp"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := CoverData(bytes.NewReader(tt.archive), int64(len(tt.archive)), tt.cover); !errors.Is(err, errCover) {
				t.Fatalf("CoverData error = %v, want errCover", err)
			}
		})
	}
	if _, err := CoverData(bytes.NewReader([]byte("not a ZIP archive")), int64(len("not a ZIP archive")), Cover{Path: "cover.png"}); !errors.Is(err, errCover) {
		t.Fatalf("malformed ZIP error = %v, want errCover", err)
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
			name: "SVG document with HTML-style xlink href",
			cover: epubtest.CoverSpec{
				Path:      "cover-art-fallback",
				MediaType: "image/svg+xml",
				Body:      `<SVG><IMAGE XLINK:HREF=art.png/></SVG>`,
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
