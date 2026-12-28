package epub_test

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/travisennis/colophon/internal/epub"
)

const testContainerTemplate = `<?xml version="1.0" encoding="UTF-8"?>
<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/book.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`

func testPackageDocument(declaration, title string) string {
	return `<?xml version="1.0" encoding="` + declaration + `"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>` + title + `</dc:title>
  </metadata>
</package>`
}

func encodeUTF16(s string, order binary.ByteOrder, bom bool) string {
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

func TestReadDecodesXMLDeclaredEncodings(t *testing.T) {
	utf8Package := testPackageDocument("UTF-8", "UTF-16 Container")

	tests := []struct {
		name        string
		container   string
		pkg         string
		wantTitle   string
		wantErrPart string
	}{
		{
			name:      "container UTF-16LE BOM",
			container: encodeUTF16(strings.Replace(testContainerTemplate, `encoding="UTF-8"`, `encoding="UTF-16"`, 1), binary.LittleEndian, true),
			pkg:       utf8Package,
			wantTitle: "UTF-16 Container",
		},
		{
			name:      "container UTF-16BE BOM",
			container: encodeUTF16(strings.Replace(testContainerTemplate, `encoding="UTF-8"`, `encoding="UTF-16"`, 1), binary.BigEndian, true),
			pkg:       utf8Package,
			wantTitle: "UTF-16 Container",
		},
		{
			name:      "container declared windows-1252",
			container: strings.Replace(testContainerTemplate, `encoding="UTF-8"`, `encoding="windows-1252"`, 1),
			pkg:       utf8Package,
			wantTitle: "UTF-16 Container",
		},
		{
			name:      "package UTF-16LE BOM",
			container: testContainerTemplate,
			pkg:       encodeUTF16(testPackageDocument("UTF-16", "Café 東京"), binary.LittleEndian, true),
			wantTitle: "Café 東京",
		},
		{
			name:      "package UTF-16BE BOM",
			container: testContainerTemplate,
			pkg:       encodeUTF16(testPackageDocument("UTF-16", "Café 東京"), binary.BigEndian, true),
			wantTitle: "Café 東京",
		},
		{
			name:      "package declared UTF-16 without BOM",
			container: testContainerTemplate,
			pkg:       encodeUTF16(testPackageDocument("UTF-16BE", "Café 東京"), binary.BigEndian, false),
			wantTitle: "Café 東京",
		},
		{
			name:      "package declared windows-1252",
			container: testContainerTemplate,
			pkg:       testPackageDocument("windows-1252", "Caf\xe9"),
			wantTitle: "Café",
		},
		{
			name:      "package UTF-8 BOM",
			container: testContainerTemplate,
			pkg:       "\xef\xbb\xbf" + utf8Package,
			wantTitle: "UTF-16 Container",
		},
		{
			name:        "container unsupported charset",
			container:   strings.Replace(testContainerTemplate, `encoding="UTF-8"`, `encoding="x-not-a-charset"`, 1),
			pkg:         utf8Package,
			wantErrPart: "container.xml",
		},
		{
			name:        "package unsupported charset",
			container:   testContainerTemplate,
			pkg:         testPackageDocument("x-not-a-charset", "Broken"),
			wantErrPart: "parse package document",
		},
		{
			name:        "package malformed UTF-16",
			container:   testContainerTemplate,
			pkg:         string([]byte{0xff, 0xfe, '<'}),
			wantErrPart: "UTF-16",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := makeZip(t, []zipEntry{
				{name: "META-INF/container.xml", body: tt.container},
				{name: "OEBPS/book.opf", body: tt.pkg},
			})
			pub, warnings, err := epub.Read(bytes.NewReader(data), int64(len(data)))
			if tt.wantErrPart != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErrPart) {
					t.Fatalf("Read error = %v, want containing %q", err, tt.wantErrPart)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(warnings) != 0 {
				t.Fatalf("warnings = %v", warnings)
			}
			if pub.Title != tt.wantTitle {
				t.Fatalf("title = %q, want %q", pub.Title, tt.wantTitle)
			}
		})
	}
}
