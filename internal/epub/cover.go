package epub

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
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
	if cover.MediaType == "application/xhtml+xml" || cover.MediaType == "text/html" || mediaTypeForPath(name) == "application/xhtml+xml" {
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

// A guide can name a cover page. Follow just one archive-local raster
// reference, never a nested page, stylesheet, external URI or script.
func coverImagePath(doc []byte, dir string) (string, error) {
	d := xml.NewDecoder(bytes.NewReader(doc))
	for {
		token, err := d.Token()
		if err != nil {
			return "", errCover
		}
		start, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		for _, attr := range start.Attr {
			if (start.Name.Local == "img" && attr.Name.Local == "src") || (start.Name.Local == "image" && attr.Name.Local == "href") {
				name, ok := resolveHref(dir, strings.TrimSpace(attr.Value))
				if !ok {
					return "", errCover
				}
				return name, nil
			}
		}
	}
}
