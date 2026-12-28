package epub

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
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

// CoverData checks the image header before any full raster allocation.
func CoverData(r io.ReaderAt, size int64, cover Cover) ([]byte, error) {
	if err := checkArchiveEntryLimit(r, size); err != nil {
		return nil, errCover
	}
	z, err := zip.NewReader(r, size)
	if err != nil || len(z.File) > MaxArchiveEntries {
		return nil, errCover
	}
	name := cover.Path
	if coverIsDocument(cover) {
		doc, err := readEntry(z, name)
		if err != nil {
			return nil, err
		}
		name, err = coverImagePath(doc, path.Dir(name))
		if err != nil {
			return nil, err
		}
	}
	data, err := readResource(z, name, maxCoverBytes)
	if err != nil {
		return nil, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxCoverEdge || cfg.Height > maxCoverEdge || cfg.Width*cfg.Height > maxCoverPixels {
		return nil, errCover
	}
	switch format {
	case "jpeg", "png", "gif", "webp":
		return data, nil
	}
	return nil, errCover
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
	// markup that the XML tokenizer still cannot recover.
	dec.Strict = false
	dec.AutoClose = htmlVoidElements
	skipDepth := 0
	for {
		token, err := dec.Token()
		if err != nil {
			if errors.Is(err, errUnsupportedCharset) {
				return "", errCover
			}
			break
		}
		switch t := token.(type) {
		case xml.StartElement:
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			if strings.EqualFold(t.Name.Local, "script") || strings.EqualFold(t.Name.Local, "style") {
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
	if name, ok := scanHTMLCoverImage(doc, dir); ok {
		return name, nil
	}
	return "", errCover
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
			if strings.HasPrefix(s[i:], "!--") {
				i = skipComment(s, i+3)
			} else if next, ok := scanMarkupEnd(s, i+1); ok {
				i = next
			} else {
				return "", false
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
			ref, found = attrs["href"]
		default:
			next, ok := scanMarkupEnd(s, i)
			if !ok {
				return "", false
			}
			i = next
			if tag == "script" || tag == "style" {
				i = skipRawElement(s, i, tag)
			}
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
