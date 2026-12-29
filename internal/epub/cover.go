package epub

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"path"
	"strings"

	_ "golang.org/x/image/webp"
)

const (
	maxCoverBytes  = 16 << 20
	maxCoverEdge   = 8192
	maxCoverPixels = 16_000_000
)

var errCover = errors.New("invalid or unsupported cover")

var htmlVoidElements = []string{
	"area", "base", "br", "col", "embed", "hr", "img", "input",
	"link", "meta", "param", "source", "track", "wbr",
}

// CoverData returns the cover image bytes for cover.
//
// Every failure satisfies errors.Is(err, errCover), including archive and ZIP
// failures, missing or oversized entries, invalid cover documents, and
// unsupported or oversized images. Errors may wrap internal detail.
// CoverData checks the image header before any full raster allocation.
func CoverData(r io.ReaderAt, size int64, cover Cover) ([]byte, error) {
	if err := checkArchiveEntryLimit(r, size); err != nil {
		return nil, coverError(err)
	}
	z, err := zip.NewReader(r, size)
	if err != nil {
		return nil, coverError(err)
	}
	if len(z.File) > MaxArchiveEntries {
		return nil, coverError(fmt.Errorf("archive has %d entries (limit %d)", len(z.File), MaxArchiveEntries))
	}
	name := cover.Path
	if coverIsDocument(cover) {
		doc, err := readEntry(z, name)
		if err != nil {
			return nil, coverError(err)
		}
		name, err = coverImagePath(doc, path.Dir(name))
		if err != nil {
			return nil, coverError(err)
		}
	}
	data, err := readResource(z, name, maxCoverBytes)
	if err != nil {
		return nil, coverError(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, coverError(err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxCoverEdge || cfg.Height > maxCoverEdge || cfg.Width*cfg.Height > maxCoverPixels {
		return nil, coverError(errors.New("cover dimensions exceed limits"))
	}
	switch format {
	case "jpeg", "png", "gif", "webp":
		return data, nil
	}
	return nil, coverError(fmt.Errorf("unsupported cover image format %q", format))
}

// coverError guarantees the CoverData error contract while retaining internal
// detail for diagnostics.
func coverError(err error) error {
	if errors.Is(err, errCover) {
		return err
	}
	return fmt.Errorf("%w: %w", errCover, err)
}

func coverIsDocument(cover Cover) bool {
	for _, mediaType := range []string{normalizedMediaType(cover.MediaType), normalizedMediaType(mediaTypeForPath(cover.Path))} {
		switch mediaType {
		case "application/xhtml+xml", "text/html", "image/svg+xml":
			return true
		}
	}
	return false
}

func normalizedMediaType(raw string) string {
	if i := strings.IndexByte(raw, ';'); i >= 0 {
		raw = raw[:i]
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

// A cover document can name one archive-local raster image through an XHTML
// img element or an SVG image element. Never follow a nested page, stylesheet,
// external URI or script.
func coverImagePath(doc []byte, dir string) (string, error) {
	dec, err := newXMLDecoder(doc)
	if err != nil {
		return "", errCover
	}
	// HTML cover pages often use void elements, unquoted attributes and
	// non-XML entities. Decode them leniently; the scanner below catches
	// markup that the XML tokenizer still cannot recover. Valid XML that
	// reaches EOF without an image is authoritative and is not rescanned.
	dec.Strict = false
	dec.AutoClose = htmlVoidElements
	skipDepth := 0
	cleanEOF := false
	for {
		token, err := dec.Token()
		if err != nil {
			if errors.Is(err, errUnsupportedCharset) {
				return "", errCover
			}
			cleanEOF = errors.Is(err, io.EOF)
			break
		}
		switch t := token.(type) {
		case xml.StartElement:
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			if isSkippedCoverElement(t.Name.Local) {
				skipDepth = 1
				continue
			}
			ref, ok := coverImageReference(t)
			if !ok {
				continue
			}
			name, resolved := resolveHref(dir, strings.TrimSpace(ref))
			if !resolved {
				return "", errCover
			}
			return name, nil
		case xml.EndElement:
			if skipDepth > 0 {
				skipDepth--
			}
		}
	}
	if cleanEOF {
		return "", errCover
	}
	if name, ok := scanHTMLCoverImage(doc, dir); ok {
		return name, nil
	}
	return "", errCover
}

// isSkippedCoverElement reports inert or raw-text elements whose
// markup-like contents must never contribute cover image references.
func isSkippedCoverElement(name string) bool {
	switch strings.ToLower(name) {
	case "script", "style", "textarea", "template", "noscript":
		return true
	default:
		return false
	}
}

func coverImageReference(start xml.StartElement) (string, bool) {
	for _, attr := range start.Attr {
		if strings.EqualFold(start.Name.Local, "img") && strings.EqualFold(attr.Name.Local, "src") {
			return attr.Value, true
		}
		if strings.EqualFold(start.Name.Local, "image") && strings.EqualFold(attr.Name.Local, "href") {
			return attr.Value, true
		}
	}
	return "", false
}

// scanHTMLCoverImage is a small tolerant fallback for non-XML HTML markup that
// the XML tokenizer rejects, such as unquoted dotted attributes.
func scanHTMLCoverImage(doc []byte, dir string) (string, bool) {
	src, _, err := prepareXMLBytes(doc)
	if err != nil {
		return "", false
	}
	s := string(src)
	for i := 0; i < len(s); {
		rel := strings.IndexByte(s[i:], '<')
		if rel < 0 {
			break
		}
		i += rel + 1
		if i >= len(s) {
			break
		}
		switch s[i] {
		case '!':
			switch {
			case strings.HasPrefix(s[i:], "!--"):
				i = skipComment(s, i+3)
			case strings.HasPrefix(s[i:], "![CDATA["):
				start := i + len("![CDATA[")
				end := strings.Index(s[start:], "]]>")
				if end < 0 {
					return "", false
				}
				i = start + end + len("]]>")
			default:
				if next, ok := scanMarkupEnd(s, i+1); ok {
					i = next
				} else {
					return "", false
				}
			}
			continue
		case '?', '/':
			next, ok := scanMarkupEnd(s, i+1)
			if !ok {
				return "", false
			}
			i = next
			continue
		}
		if !isASCIILetter(s[i]) {
			continue
		}
		nameStart := i
		for i < len(s) && isHTMLNameChar(s[i]) {
			i++
		}
		tag := strings.ToLower(s[nameStart:i])
		if isSkippedCoverElement(tag) {
			next, ok := scanMarkupEnd(s, i)
			if !ok {
				return "", false
			}
			i = skipHTMLCoverElement(s, next, tag)
			continue
		}
		var ref string
		var found bool
		switch tag {
		case "img":
			attrs, next := parseHTMLAttributes(s, i)
			i = next
			ref, found = attrs["src"]
		case "image":
			attrs, next := parseHTMLAttributes(s, i)
			i = next
			ref, found = imageHref(attrs)
		default:
			next, ok := scanMarkupEnd(s, i)
			if !ok {
				return "", false
			}
			i = next
			continue
		}
		if !found {
			continue
		}
		name, resolved := resolveHref(dir, strings.TrimSpace(ref))
		if !resolved {
			return "", false
		}
		return name, true
	}
	return "", false
}

func imageHref(attrs map[string]string) (string, bool) {
	for _, name := range []string{"href", "xlink:href"} {
		if ref, ok := attrs[name]; ok {
			return ref, true
		}
	}
	var matched string
	for name := range attrs {
		if len(name) > len(":href") && strings.HasSuffix(name, ":href") {
			if matched == "" || name < matched {
				matched = name
			}
		}
	}
	if matched != "" {
		return attrs[matched], true
	}
	return "", false
}

// skipHTMLCoverElement returns the index just after an inert element. Raw-text
// elements end at their first matching close tag; template elements are
// balanced so nested templates do not expose decoy markup.
func skipHTMLCoverElement(s string, start int, tag string) int {
	if tag != "template" {
		return skipRawElement(s, start, tag)
	}
	if isSelfClosingCoverTag(s, start) {
		return start
	}
	depth := 1
	for i := start; i < len(s); {
		rel := strings.IndexByte(s[i:], '<')
		if rel < 0 {
			return len(s)
		}
		i += rel
		switch {
		case strings.HasPrefix(s[i:], "<!--"):
			i = skipComment(s, i+len("<!--"))
		case strings.HasPrefix(s[i:], "<![CDATA["):
			payload := i + len("<![CDATA[")
			end := strings.Index(s[payload:], "]]>")
			if end < 0 {
				return len(s)
			}
			i = payload + end + len("]]>")
		case strings.HasPrefix(s[i:], "</"):
			j := i + 2
			nameStart := j
			for j < len(s) && isHTMLNameChar(s[j]) {
				j++
			}
			name := strings.ToLower(s[nameStart:j])
			next, ok := scanMarkupEnd(s, j)
			if !ok {
				return len(s)
			}
			i = next
			if name == "template" {
				depth--
				if depth == 0 {
					return i
				}
			}
		case i+1 < len(s) && (s[i+1] == '!' || s[i+1] == '?'):
			next, ok := scanMarkupEnd(s, i+2)
			if !ok {
				return len(s)
			}
			i = next
		case i+1 < len(s) && isASCIILetter(s[i+1]):
			j := i + 1
			nameStart := j
			for j < len(s) && isHTMLNameChar(s[j]) {
				j++
			}
			name := strings.ToLower(s[nameStart:j])
			next, ok := scanMarkupEnd(s, j)
			if !ok {
				return len(s)
			}
			i = next
			if name == "template" {
				if !isSelfClosingCoverTag(s, i) {
					depth++
				}
			} else if isSkippedCoverElement(name) {
				i = skipHTMLCoverElement(s, i, name)
			}
		default:
			i++
		}
	}
	return len(s)
}

func isSelfClosingCoverTag(s string, afterTag int) bool {
	i := afterTag - 2
	if i < 0 {
		return false
	}
	for i >= 0 && isHTMLSpace(s[i]) {
		i--
	}
	return i >= 0 && s[i] == '/'
}

func parseHTMLAttributes(s string, i int) (map[string]string, int) {
	attrs := make(map[string]string)
	for i < len(s) {
		for i < len(s) && isHTMLSpace(s[i]) {
			i++
		}
		if i >= len(s) {
			return attrs, i
		}
		if s[i] == '>' {
			return attrs, i + 1
		}
		if s[i] == '/' {
			i++
			continue
		}
		nameStart := i
		for i < len(s) && !isHTMLSpace(s[i]) && s[i] != '=' && s[i] != '>' && s[i] != '/' {
			i++
		}
		if i == nameStart {
			i++
			continue
		}
		name := strings.ToLower(s[nameStart:i])
		for i < len(s) && isHTMLSpace(s[i]) {
			i++
		}
		value := ""
		if i < len(s) && s[i] == '=' {
			i++
			for i < len(s) && isHTMLSpace(s[i]) {
				i++
			}
			if i < len(s) && (s[i] == '"' || s[i] == '\'') {
				quote := s[i]
				i++
				if end := strings.IndexByte(s[i:], quote); end >= 0 {
					value = s[i : i+end]
					i += end + 1
				} else {
					value = s[i:]
					i = len(s)
				}
			} else {
				valueStart := i
				for i < len(s) && !isHTMLSpace(s[i]) && s[i] != '>' {
					if s[i] == '/' && i+1 < len(s) && s[i+1] == '>' {
						break
					}
					i++
				}
				value = s[valueStart:i]
			}
		}
		if _, exists := attrs[name]; !exists {
			attrs[name] = html.UnescapeString(value)
		}
	}
	return attrs, i
}

func isHTMLNameChar(b byte) bool {
	return isASCIILetter(b) || ('0' <= b && b <= '9') || b == '-' || b == ':' || b == '_'
}
