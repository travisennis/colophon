// Package epubtest builds small synthetic EPUB 2 and EPUB 3 fixtures for tests.
package epubtest

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"hash/crc32"
	"image"
	"image/jpeg"
	"io"
	"path"
	"strings"
	"time"
)

const (
	opfNamespace = "http://www.idpf.org/2007/opf"
	dcNamespace  = "http://purl.org/dc/elements/1.1/"
)

var fixedTime = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// Book describes the contents of a synthetic EPUB fixture.
type Book struct {
	// Convenience fields retained from the first fixture builder.
	Title       string
	Creators    []string
	Identifier  string
	Language    string
	PackagePath string

	// Version is "2.0" or "3.0"; an empty value means EPUB 3.
	Version  string
	UniqueID string

	Titles       []TitleSpec
	CreatorSpecs []PersonSpec
	Contributors []PersonSpec
	Identifiers  []IdentifierSpec
	Dates        []DateSpec
	Publishers   []string
	Languages    []string
	Subjects     []string
	Rights       []string
	Description  string
	Series       []SeriesSpec
	Covers       []CoverSpec

	PackageModified        string
	ReaderFixture          bool // Include an EPUB 3 navigation document and visible reading check.
	LegacyMetadataWrappers bool // Nest dc:* elements and meta elements in legacy wrappers.
	ExtraFiles             []File
	ExtraRootfiles         []Rootfile
}

// LocalizedText is a fixture text value with an xml:lang attribute.
type LocalizedText struct {
	Text     string
	Language string
}

// TitleSpec describes one title element and its metadata refinements.
type TitleSpec struct {
	ID               string
	Text             string
	Type             string
	Language         string
	FileAs           string
	DisplaySeq       int
	AlternateScripts []LocalizedText
}

// PersonSpec describes a creator or contributor with optional role and sort
// name metadata.
type PersonSpec struct {
	ID               string
	Name             string
	Role             string
	RoleScheme       string
	FileAs           string
	Language         string
	AlternateScripts []LocalizedText
}

// IdentifierSpec describes one dc:identifier element.
type IdentifierSpec struct {
	ID           string
	Value        string
	Scheme       string
	SchemeSystem string
	Primary      bool
	Work         bool
}

// DateSpec describes one dc:date element.
type DateSpec struct {
	ID    string
	Text  string
	Event string
}

// SeriesSpec describes one collection membership. Calibre emits legacy meta
// pairs; otherwise EPUB 3 output uses belongs-to-collection refinements, and
// EPUB 2 output falls back to Calibre pairs.
type SeriesSpec struct {
	ID       string
	Name     string
	Type     string
	Position string
	Calibre  bool
}

// CoverSpec declares one cover reference. Method is "cover-image", "meta" or
// "guide"; it defaults to "meta" for EPUB 2 and "cover-image" for EPUB 3.
type CoverSpec struct {
	ID        string
	Path      string
	MediaType string
	Method    string
	GuideType string
	Body      string
}

// File is an additional archive entry.
type File struct {
	Name string
	Body string
}

// Rootfile is an additional META-INF/container.xml rootfile entry.
type Rootfile struct {
	FullPath  string
	MediaType string
}

// Build returns the bytes of an EPUB containing the given metadata, a
// container, a package document, one XHTML chapter and any extra resources.
func Build(book Book) ([]byte, error) {
	packagePath := book.PackagePath
	if packagePath == "" {
		packagePath = "OEBPS/content.opf"
	}
	packageDir := path.Dir(packagePath)
	if packageDir == "." {
		packageDir = ""
	}

	version := book.Version
	switch version {
	case "", "3", "3.0":
		version = "3.0"
	case "2", "2.0":
		version = "2.0"
	default:
		return nil, fmt.Errorf("unsupported EPUB version %q", book.Version)
	}
	epub2 := version == "2.0"

	titles := append([]TitleSpec(nil), book.Titles...)
	if len(titles) == 0 && book.Title != "" {
		titles = append(titles, TitleSpec{Text: book.Title})
	}
	for i := range titles {
		if titles[i].ID == "" {
			titles[i].ID = fmt.Sprintf("title-%d", i+1)
		}
	}

	creators := append([]PersonSpec(nil), book.CreatorSpecs...)
	for _, name := range book.Creators {
		creators = append(creators, PersonSpec{Name: name})
	}
	for i := range creators {
		if creators[i].ID == "" {
			creators[i].ID = fmt.Sprintf("creator-%d", i+1)
		}
	}
	contributors := append([]PersonSpec(nil), book.Contributors...)
	for i := range contributors {
		if contributors[i].ID == "" {
			contributors[i].ID = fmt.Sprintf("contributor-%d", i+1)
		}
	}

	identifiers := append([]IdentifierSpec(nil), book.Identifiers...)
	if len(identifiers) == 0 && book.Identifier != "" {
		identifiers = append(identifiers, IdentifierSpec{ID: "uid", Value: book.Identifier, Primary: true})
	}
	for i := range identifiers {
		if identifiers[i].ID == "" {
			identifiers[i].ID = fmt.Sprintf("identifier-%d", i+1)
		}
	}
	uniqueID := book.UniqueID
	if uniqueID == "" {
		for _, identifier := range identifiers {
			if identifier.Primary && identifier.ID != "" {
				uniqueID = identifier.ID
				break
			}
		}
		if uniqueID == "" && len(identifiers) > 0 && identifiers[0].ID != "" {
			uniqueID = identifiers[0].ID
		}
		if uniqueID == "" {
			uniqueID = "uid"
		}
	}

	dates := append([]DateSpec(nil), book.Dates...)
	for i := range dates {
		if dates[i].ID == "" {
			dates[i].ID = fmt.Sprintf("date-%d", i+1)
		}
	}

	languages := append([]string(nil), book.Languages...)
	if book.Language != "" {
		found := false
		for _, language := range languages {
			if strings.EqualFold(language, book.Language) {
				found = true
				break
			}
		}
		if !found {
			languages = append([]string{book.Language}, languages...)
		}
	}
	if len(languages) == 0 {
		languages = []string{"en"}
	}

	series := append([]SeriesSpec(nil), book.Series...)
	for i := range series {
		if series[i].ID == "" {
			series[i].ID = fmt.Sprintf("collection-%d", i+1)
		}
	}

	type coverResource struct {
		id        string
		href      string
		mediaType string
		method    string
		body      string
	}
	var coverResources []coverResource
	var coverMetaIDs []string
	var guideLines []string
	for i, cover := range book.Covers {
		id := cover.ID
		if id == "" {
			id = fmt.Sprintf("cover-%d", i+1)
		}
		href := strings.TrimSpace(cover.Path)
		if href == "" {
			href = fmt.Sprintf("cover-%d.jpg", i+1)
		}
		mediaType := cover.MediaType
		if mediaType == "" {
			mediaType = inferMediaType(href)
		}
		method := strings.ToLower(strings.TrimSpace(cover.Method))
		if method == "" {
			if epub2 {
				method = "meta"
			} else {
				method = "cover-image"
			}
		}
		switch method {
		case "cover-image", "meta", "guide":
		default:
			return nil, fmt.Errorf("unknown cover method %q", cover.Method)
		}
		body := cover.Body
		if body == "" {
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 2, 3)), nil); err != nil {
				return nil, err
			}
			body = buf.String()
		}
		coverResources = append(coverResources, coverResource{id: id, href: href, mediaType: mediaType, method: method, body: body})
		if method == "meta" {
			coverMetaIDs = append(coverMetaIDs, id)
		}
		if method == "guide" {
			guideType := cover.GuideType
			if guideType == "" {
				guideType = "cover"
			}
			guideLines = append(guideLines, fmt.Sprintf("    <reference type=\"%s\" href=\"%s\" title=\"Cover\"/>\n",
				escape(guideType), escape(href)))
		}
	}

	var opf strings.Builder
	opf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	if epub2 {
		fmt.Fprintf(&opf, `<package xmlns="%s" xmlns:opf="%s" version="%s" unique-identifier="%s">`+"\n",
			opfNamespace, opfNamespace, version, escape(uniqueID))
	} else {
		fmt.Fprintf(&opf, `<package xmlns="%s" version="%s" unique-identifier="%s">`+"\n",
			opfNamespace, version, escape(uniqueID))
	}
	var dc, meta strings.Builder
	fmt.Fprintf(&opf, "  <metadata xmlns:dc=\"%s\">\n", dcNamespace)

	// Identifiers.
	for _, identifier := range identifiers {
		if epub2 {
			fmt.Fprintf(&dc, "    <dc:identifier id=\"%s\"", escape(identifier.ID))
			scheme := identifier.Scheme
			if scheme == "" {
				scheme = identifier.SchemeSystem
			}
			if scheme == "" && identifier.Work {
				scheme = "work"
			}
			writeAttr(&dc, "opf:scheme", scheme)
			fmt.Fprintf(&dc, ">%s</dc:identifier>\n", escape(identifier.Value))
			continue
		}
		fmt.Fprintf(&dc, "    <dc:identifier id=\"%s\">%s</dc:identifier>\n", escape(identifier.ID), escape(identifier.Value))
		scheme := identifier.Scheme
		if scheme == "" {
			if identifier.Work {
				scheme = "work"
			} else if identifier.SchemeSystem != "" {
				scheme = identifier.SchemeSystem
			}
		}
		if scheme != "" || identifier.SchemeSystem != "" {
			fmt.Fprintf(&meta, "    <meta refines=\"#%s\" property=\"identifier-type\"", escape(identifier.ID))
			writeAttr(&meta, "scheme", identifier.SchemeSystem)
			fmt.Fprintf(&meta, ">%s</meta>\n", escape(scheme))
		}
	}

	// Titles and refinements.
	for _, title := range titles {
		fmt.Fprintf(&dc, "    <dc:title id=\"%s\"", escape(title.ID))
		if epub2 {
			writeAttr(&dc, "opf:file-as", title.FileAs)
		}
		writeAttr(&dc, "xml:lang", title.Language)
		fmt.Fprintf(&dc, ">%s</dc:title>\n", escape(title.Text))
		if epub2 {
			continue
		}
		writeRefinementMeta(&meta, title.ID, "title-type", "", "", title.Type)
		writeRefinementMeta(&meta, title.ID, "file-as", "", "", title.FileAs)
		if title.DisplaySeq > 0 {
			writeRefinementMeta(&meta, title.ID, "display-seq", "", "", fmt.Sprintf("%d", title.DisplaySeq))
		}
		for _, alternate := range title.AlternateScripts {
			writeRefinementMeta(&meta, title.ID, "alternate-script", "", alternate.Language, alternate.Text)
		}
	}

	// Creators and contributors.
	writePeople := func(element string, people []PersonSpec) {
		for _, person := range people {
			fmt.Fprintf(&dc, "    <dc:%s id=\"%s\"", element, escape(person.ID))
			if epub2 {
				writeAttr(&dc, "opf:role", person.Role)
				writeAttr(&dc, "opf:file-as", person.FileAs)
			}
			writeAttr(&dc, "xml:lang", person.Language)
			fmt.Fprintf(&dc, ">%s</dc:%s>\n", escape(person.Name), element)
			if epub2 {
				continue
			}
			if person.Role != "" {
				scheme := person.RoleScheme
				if scheme == "" {
					scheme = "marc:relators"
				}
				writeRefinementMeta(&meta, person.ID, "role", scheme, "", person.Role)
			}
			writeRefinementMeta(&meta, person.ID, "file-as", "", "", person.FileAs)
			for _, alternate := range person.AlternateScripts {
				writeRefinementMeta(&meta, person.ID, "alternate-script", "", alternate.Language, alternate.Text)
			}
		}
	}
	writePeople("creator", creators)
	writePeople("contributor", contributors)

	// Dates.
	for _, date := range dates {
		if epub2 {
			fmt.Fprintf(&dc, "    <dc:date id=\"%s\"", escape(date.ID))
			writeAttr(&dc, "opf:event", date.Event)
			fmt.Fprintf(&dc, ">%s</dc:date>\n", escape(date.Text))
			continue
		}
		fmt.Fprintf(&dc, "    <dc:date id=\"%s\">%s</dc:date>\n", escape(date.ID), escape(date.Text))
		writeRefinementMeta(&meta, date.ID, "event", "", "", date.Event)
	}

	for _, publisher := range book.Publishers {
		fmt.Fprintf(&dc, "    <dc:publisher>%s</dc:publisher>\n", escape(publisher))
	}
	for _, language := range languages {
		fmt.Fprintf(&dc, "    <dc:language>%s</dc:language>\n", escape(language))
	}
	for _, subject := range book.Subjects {
		fmt.Fprintf(&dc, "    <dc:subject>%s</dc:subject>\n", escape(subject))
	}
	for _, rights := range book.Rights {
		fmt.Fprintf(&dc, "    <dc:rights>%s</dc:rights>\n", escape(rights))
	}
	if book.Description != "" {
		fmt.Fprintf(&dc, "    <dc:description>%s</dc:description>\n", escape(book.Description))
	}

	if book.PackageModified != "" {
		if epub2 {
			fmt.Fprintf(&meta, "    <meta name=\"dcterms:modified\" content=\"%s\"/>\n", escape(book.PackageModified))
		} else {
			fmt.Fprintf(&meta, "    <meta property=\"dcterms:modified\">%s</meta>\n", escape(book.PackageModified))
		}
	}

	// Series memberships.
	for _, membership := range series {
		if epub2 || membership.Calibre {
			fmt.Fprintf(&meta, "    <meta name=\"calibre:series\" content=\"%s\"/>\n", escape(membership.Name))
			if membership.Position != "" {
				fmt.Fprintf(&meta, "    <meta name=\"calibre:series_index\" content=\"%s\"/>\n", escape(membership.Position))
			}
			continue
		}
		fmt.Fprintf(&meta, "    <meta property=\"belongs-to-collection\" id=\"%s\">%s</meta>\n",
			escape(membership.ID), escape(membership.Name))
		writeRefinementMeta(&meta, membership.ID, "collection-type", "", "", membership.Type)
		writeRefinementMeta(&meta, membership.ID, "group-position", "", "", membership.Position)
	}

	for _, coverID := range coverMetaIDs {
		fmt.Fprintf(&meta, "    <meta name=\"cover\" content=\"%s\"/>\n", escape(coverID))
	}

	if book.LegacyMetadataWrappers {
		if dc.Len() > 0 {
			opf.WriteString("    <dc-metadata>\n")
			opf.WriteString(dc.String())
			opf.WriteString("    </dc-metadata>\n")
		}
		if meta.Len() > 0 {
			opf.WriteString("    <x-metadata>\n")
			opf.WriteString(meta.String())
			opf.WriteString("    </x-metadata>\n")
		}
	} else {
		opf.WriteString(dc.String())
		opf.WriteString(meta.String())
	}
	opf.WriteString("  </metadata>\n")
	opf.WriteString("  <manifest>\n")
	opf.WriteString("    <item id=\"chapter\" href=\"chapter.xhtml\" media-type=\"application/xhtml+xml\"/>\n")
	if book.ReaderFixture {
		opf.WriteString(`    <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>` + "\n")
	}
	for _, cover := range coverResources {
		fmt.Fprintf(&opf, "    <item id=\"%s\" href=\"%s\" media-type=\"%s\"", escape(cover.id), escape(cover.href), escape(cover.mediaType))
		if cover.method == "cover-image" {
			opf.WriteString(` properties="cover-image"`)
		}
		opf.WriteString("/>\n")
	}
	opf.WriteString("  </manifest>\n")
	opf.WriteString("  <spine>\n")
	opf.WriteString("    <itemref idref=\"chapter\"/>\n")
	opf.WriteString("  </spine>\n")
	if len(guideLines) > 0 {
		opf.WriteString("  <guide>\n")
		for _, line := range guideLines {
			opf.WriteString(line)
		}
		opf.WriteString("  </guide>\n")
	}
	opf.WriteString("</package>\n")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if err := writeEntry(zw, "mimetype", "application/epub+zip", zip.Store); err != nil {
		return nil, err
	}

	var container strings.Builder
	container.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	container.WriteString(`<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">` + "\n")
	container.WriteString("  <rootfiles>\n")
	fmt.Fprintf(&container, "    <rootfile full-path=\"%s\" media-type=\"application/oebps-package+xml\"/>\n", escape(packagePath))
	for _, rootfile := range book.ExtraRootfiles {
		fmt.Fprintf(&container, "    <rootfile full-path=\"%s\" media-type=\"%s\"/>\n",
			escape(rootfile.FullPath), escape(rootfile.MediaType))
	}
	container.WriteString("  </rootfiles>\n")
	container.WriteString("</container>\n")
	if err := writeEntry(zw, "META-INF/container.xml", container.String(), zip.Deflate); err != nil {
		return nil, err
	}
	if err := writeEntry(zw, packagePath, opf.String(), zip.Deflate); err != nil {
		return nil, err
	}

	chapterPath := path.Join(packageDir, "chapter.xhtml")
	chapterTitle := book.Title
	if chapterTitle == "" && len(titles) > 0 {
		chapterTitle = titles[0].Text
	}
	body := "<p>Hello from the fixture.</p>"
	if book.ReaderFixture {
		body = "<h1>" + escape(chapterTitle) + "</h1><p>The lighthouse flashes twice.</p><p>A small boat turns toward the harbor. On the pier, someone raises a lantern in reply.</p>"
	}
	chapter := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<html xmlns="http://www.w3.org/1999/xhtml">
<head><title>%s</title></head>
<body>%s</body>
</html>
`, escape(chapterTitle), body)
	if book.ReaderFixture {
		nav := `<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" lang="en"><head><title>Contents</title></head><body><nav epub:type="toc"><ol><li><a href="chapter.xhtml">The signal</a></li></ol></nav></body></html>`
		if err := writeEntry(zw, path.Join(packageDir, "nav.xhtml"), nav, zip.Deflate); err != nil {
			return nil, err
		}
	}
	if err := writeEntry(zw, chapterPath, chapter, zip.Deflate); err != nil {
		return nil, err
	}
	for _, cover := range coverResources {
		coverPath := path.Join(packageDir, cover.href)
		if err := writeEntry(zw, coverPath, cover.body, zip.Deflate); err != nil {
			return nil, err
		}
	}
	for _, extra := range book.ExtraFiles {
		if err := writeEntry(zw, extra.Name, extra.Body, zip.Deflate); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeRefinementMeta(b *strings.Builder, target, property, scheme, language, value string) {
	if value == "" {
		return
	}
	fmt.Fprintf(b, "    <meta refines=\"#%s\" property=\"%s\"", escape(target), escape(property))
	writeAttr(b, "scheme", scheme)
	writeAttr(b, "xml:lang", language)
	fmt.Fprintf(b, ">%s</meta>\n", escape(value))
}

func writeAttr(b *strings.Builder, name, value string) {
	if value == "" {
		return
	}
	fmt.Fprintf(b, " %s=\"%s\"", name, escape(value))
}

func inferMediaType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".xhtml", ".html":
		return "application/xhtml+xml"
	default:
		return "application/octet-stream"
	}
}

func writeEntry(zw *zip.Writer, name, body string, method uint16) error {
	header := &zip.FileHeader{Name: name, Method: method}
	// EPUB requires mimetype first, stored without ZIP extra fields.
	if name == "mimetype" {
		header.CRC32 = crc32.ChecksumIEEE([]byte(body))
		header.UncompressedSize64 = uint64(len(body))
		header.CompressedSize64 = uint64(len(body))
		w, err := zw.CreateRaw(header)
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, body)
		return err
	}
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
