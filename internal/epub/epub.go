// Package epub reads publication metadata from EPUB archives.
//
// It hides ZIP, namespace and resource-path details from callers. All reads
// are bounded by the limits in this package.
package epub

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

const (
	// MaxArchiveEntries bounds the number of ZIP entries inspected.
	MaxArchiveEntries = 4096
	// MaxMetadataBytes bounds each XML metadata document read from an archive.
	MaxMetadataBytes = 2 << 20

	containerPath = "META-INF/container.xml"
	packageMedia  = "application/oebps-package+xml"
	dcNamespace   = "http://purl.org/dc/elements/1.1/"
)

// Publication is the metadata resolved from an EPUB package document.
type Publication struct {
	Title    string
	Creators []string
}

// Read parses the package document referenced by an EPUB archive.
//
// The returned warnings describe recoverable metadata problems. An error
// means the archive could not be read as an EPUB package.
func Read(r io.ReaderAt, size int64) (Publication, []string, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return Publication{}, nil, fmt.Errorf("not a readable ZIP archive: %w", err)
	}
	if len(zr.File) > MaxArchiveEntries {
		return Publication{}, nil, fmt.Errorf("archive has %d entries (limit %d)", len(zr.File), MaxArchiveEntries)
	}

	container, err := readEntry(zr, containerPath)
	if err != nil {
		return Publication{}, nil, err
	}
	packagePath, warnings, err := parseContainer(container)
	if err != nil {
		return Publication{}, nil, err
	}

	packageData, err := readEntry(zr, packagePath)
	if err != nil {
		return Publication{}, nil, err
	}
	pub, packageWarnings, err := parsePackage(packageData)
	if err != nil {
		return Publication{}, nil, err
	}
	warnings = append(warnings, packageWarnings...)
	return pub, warnings, nil
}

// readEntry reads a single named metadata entry with size and path checks.
func readEntry(zr *zip.Reader, name string) ([]byte, error) {
	if !safeRelativePath(name) {
		return nil, fmt.Errorf("unsafe archive path %q", name)
	}
	var found *zip.File
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("duplicate archive entry %q", name)
		}
		found = f
	}
	if found == nil {
		return nil, fmt.Errorf("missing %s", name)
	}
	if found.FileInfo().IsDir() {
		return nil, fmt.Errorf("%s is a directory", name)
	}
	if found.Flags&1 != 0 {
		return nil, fmt.Errorf("%s is encrypted", name)
	}
	if found.UncompressedSize64 > MaxMetadataBytes {
		return nil, fmt.Errorf("%s exceeds metadata size limit", name)
	}
	rc, err := found.Open()
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, MaxMetadataBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if len(data) > MaxMetadataBytes {
		return nil, fmt.Errorf("%s exceeds metadata size limit", name)
	}
	return data, nil
}

// safeRelativePath reports whether p stays inside the archive root.
func safeRelativePath(p string) bool {
	if p == "" || strings.ContainsRune(p, '\x00') || strings.Contains(p, "\\") {
		return false
	}
	if strings.HasPrefix(p, "/") {
		return false
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return false
	}
	return true
}

type containerDocument struct {
	Rootfiles []struct {
		FullPath  string `xml:"full-path,attr"`
		MediaType string `xml:"media-type,attr"`
	} `xml:"rootfiles>rootfile"`
}

func parseContainer(data []byte) (string, []string, error) {
	var doc containerDocument
	if err := xml.Unmarshal(data, &doc); err != nil {
		return "", nil, fmt.Errorf("parse %s: %w", containerPath, err)
	}
	packagePath := ""
	packageCount := 0
	for _, rootfile := range doc.Rootfiles {
		if !strings.EqualFold(strings.TrimSpace(rootfile.MediaType), packageMedia) {
			continue
		}
		packageCount++
		if packagePath == "" {
			packagePath = strings.TrimSpace(rootfile.FullPath)
		}
	}
	if packagePath == "" {
		return "", nil, fmt.Errorf("%s declares no package document", containerPath)
	}
	if !safeRelativePath(packagePath) {
		return "", nil, fmt.Errorf("unsafe package path %q", packagePath)
	}
	var warnings []string
	if packageCount > 1 {
		warnings = append(warnings, "multiple package documents declared")
	}
	return packagePath, warnings, nil
}

func parsePackage(data []byte) (Publication, []string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true

	var pub Publication
	var warnings []string
	seenRoot := false
	sawMetadata := false
	inMetadata := false
	depth := 0
	metadataDepth := 0

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Publication{}, nil, fmt.Errorf("parse package document: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if !seenRoot {
				if t.Name.Local != "package" {
					return Publication{}, nil, errors.New("package document root is not <package>")
				}
				seenRoot = true
			}
			depth++
			if !inMetadata && t.Name.Local == "metadata" {
				inMetadata = true
				sawMetadata = true
				metadataDepth = depth
				continue
			}
			if inMetadata && depth == metadataDepth+1 {
				switch t.Name.Local {
				case "title", "creator":
					if t.Name.Space != "" && t.Name.Space != dcNamespace {
						continue
					}
					var text string
					if err := dec.DecodeElement(&text, &t); err != nil {
						return Publication{}, nil, fmt.Errorf("parse package document: %w", err)
					}
					depth--
					text = strings.TrimSpace(text)
					if text == "" {
						continue
					}
					if t.Name.Local == "title" {
						if pub.Title == "" {
							pub.Title = text
						}
					} else {
						pub.Creators = append(pub.Creators, text)
					}
				}
			}
		case xml.EndElement:
			if inMetadata && depth == metadataDepth {
				inMetadata = false
			}
			depth--
		}
	}
	if !seenRoot {
		return Publication{}, nil, errors.New("package document is empty")
	}
	if !sawMetadata {
		return Publication{}, nil, errors.New("package document has no metadata element")
	}
	return pub, warnings, nil
}
