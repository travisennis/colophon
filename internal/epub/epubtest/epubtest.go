// Package epubtest builds small synthetic EPUB fixtures for tests.
package epubtest

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"path"
	"strings"
	"time"
)

var fixedTime = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// Book describes the contents of a synthetic EPUB fixture.
type Book struct {
	Title       string
	Creators    []string
	Identifier  string
	Language    string
	PackagePath string
}

// Build returns the bytes of an EPUB containing the given metadata, a
// container, a package document and one XHTML chapter. An empty Title omits
// the dc:title element.
func Build(book Book) ([]byte, error) {
	packagePath := book.PackagePath
	if packagePath == "" {
		packagePath = "OEBPS/content.opf"
	}
	packageDir := path.Dir(packagePath)
	if packageDir == "." {
		packageDir = ""
	}
	chapterHref := "chapter.xhtml"
	chapterPath := path.Join(packageDir, chapterHref)
	language := book.Language
	if language == "" {
		language = "en"
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	if err := writeEntry(zw, "mimetype", "application/epub+zip", zip.Store); err != nil {
		return nil, err
	}
	container := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="%s" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>
`, escape(packagePath))
	if err := writeEntry(zw, "META-INF/container.xml", container, zip.Deflate); err != nil {
		return nil, err
	}

	var opf strings.Builder
	opf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	opf.WriteString(`<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid">` + "\n")
	opf.WriteString(`  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">` + "\n")
	if book.Identifier != "" {
		fmt.Fprintf(&opf, "    <dc:identifier id=\"uid\">%s</dc:identifier>\n", escape(book.Identifier))
	}
	if book.Title != "" {
		fmt.Fprintf(&opf, "    <dc:title>%s</dc:title>\n", escape(book.Title))
	}
	for _, creator := range book.Creators {
		fmt.Fprintf(&opf, "    <dc:creator>%s</dc:creator>\n", escape(creator))
	}
	fmt.Fprintf(&opf, "    <dc:language>%s</dc:language>\n", escape(language))
	opf.WriteString("  </metadata>\n")
	opf.WriteString("  <manifest>\n")
	fmt.Fprintf(&opf, "    <item id=\"chapter\" href=\"%s\" media-type=\"application/xhtml+xml\"/>\n", escape(chapterHref))
	opf.WriteString("  </manifest>\n")
	opf.WriteString("  <spine>\n")
	opf.WriteString("    <itemref idref=\"chapter\"/>\n")
	opf.WriteString("  </spine>\n")
	opf.WriteString("</package>\n")
	if err := writeEntry(zw, packagePath, opf.String(), zip.Deflate); err != nil {
		return nil, err
	}

	chapter := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<html xmlns="http://www.w3.org/1999/xhtml">
<head><title>%s</title></head>
<body><p>Hello from the fixture.</p></body>
</html>
`, escape(book.Title))
	if err := writeEntry(zw, chapterPath, chapter, zip.Deflate); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeEntry(zw *zip.Writer, name, body string, method uint16) error {
	header := &zip.FileHeader{Name: name, Method: method}
	header.Modified = fixedTime
	w, err := zw.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = w.Write([]byte(body))
	return err
}

func escape(s string) string {
	var b bytes.Buffer
	if err := xml.EscapeText(&b, []byte(s)); err != nil {
		return s
	}
	return b.String()
}
