package epub

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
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
	archive, err := openArchive(r, size)
	if err != nil {
		return nil, coverError(err)
	}
	return archive.CoverData(cover)
}

// CoverData returns the cover image bytes from the parsed archive. Its limits
// and error contract match CoverData.
func (a *Archive) CoverData(cover Cover) ([]byte, error) {
	data, err := a.coverData(cover)
	if err != nil {
		return nil, coverError(err)
	}
	return data, nil
}

func (a *Archive) coverData(cover Cover) ([]byte, error) {
	name := cover.Path
	if coverIsDocument(cover) {
		doc, err := a.readEntry(name)
		if err != nil {
			return nil, err
		}
		name, err = coverImagePath(doc, path.Dir(name))
		if err != nil {
			return nil, err
		}
	}
	data, err := a.readResource(name, maxCoverBytes)
	if err != nil {
		return nil, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxCoverEdge || cfg.Height > maxCoverEdge || cfg.Width*cfg.Height > maxCoverPixels {
		return nil, errors.New("cover dimensions exceed limits")
	}
	switch format {
	case "jpeg", "png", "gif", "webp":
		return data, nil
	}
	return nil, fmt.Errorf("unsupported cover image format %q", format)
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
	scanner := newHTMLScanner(s, isCoverImageTag, true)
	for {
		tok, ok := scanner.next()
		if !ok {
			return "", false
		}
		switch tok.kind {
		case htmlTextToken, htmlCommentToken:
			continue
		case htmlCDATAToken, htmlDeclarationToken, htmlEndTagToken:
			if !tok.closed {
				return "", false
			}
			continue
		case htmlStartTagToken:
			if isSkippedCoverElement(tok.name) {
				if !tok.closed {
					return "", false
				}
				scanner.pos = skipHTMLCoverElement(s, tok.end, tok.name)
				continue
			}
			var ref string
			var found bool
			switch tok.name {
			case "img":
				ref, found = tok.attrs["src"]
			case "image":
				ref, found = imageHref(tok.attrs)
			default:
				if !tok.closed {
					return "", false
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
	}
}

func isCoverImageTag(name string) bool {
	return name == "img" || name == "image"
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
	scanner := htmlScanner{s: s, pos: start, looseEndTags: true}
	for {
		tok, ok := scanner.next()
		if !ok {
			return len(s)
		}
		switch tok.kind {
		case htmlTextToken, htmlCommentToken:
			continue
		case htmlCDATAToken, htmlDeclarationToken:
			if !tok.closed {
				return len(s)
			}
		case htmlEndTagToken:
			if !tok.closed {
				return len(s)
			}
			if tok.name == "template" {
				depth--
				if depth == 0 {
					return tok.end
				}
			}
		case htmlStartTagToken:
			if !tok.closed {
				return len(s)
			}
			if tok.name == "template" {
				if !isSelfClosingCoverTag(s, tok.end) {
					depth++
				}
			} else if isSkippedCoverElement(tok.name) {
				scanner.pos = skipHTMLCoverElement(s, tok.end, tok.name)
			}
		}
	}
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
