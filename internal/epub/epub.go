// Package epub reads publication metadata from EPUB archives.
//
// It hides ZIP, namespace and resource-path details from callers. All reads
// are bounded by the limits in this package.
package epub

import (
	"archive/zip"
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
	// MaxWarnings bounds the recoverable warnings reported for one book.
	MaxWarnings = 100
	// MaxCoverCandidates bounds the distinct cover candidates retained for one
	// publication. Excess candidates are ignored and reported as a warning.
	MaxCoverCandidates = 16

	containerPath = "META-INF/container.xml"
	packageMedia  = "application/oebps-package+xml"
	dcNamespace   = "http://purl.org/dc/elements/1.1/"
	opfNamespace  = "http://www.idpf.org/2007/opf"
)

// Read parses the package document referenced by an EPUB archive.
//
// The returned warnings describe recoverable metadata problems. An error
// means the archive could not be read as an EPUB package.
func Read(r io.ReaderAt, size int64) (Publication, []string, error) {
	if err := checkArchiveEntryLimit(r, size); err != nil {
		return Publication{}, nil, err
	}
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
	pub, packageWarnings, err := parsePackage(packageData, packagePath)
	if err != nil {
		return Publication{}, nil, err
	}
	warnings = append(warnings, packageWarnings...)
	return pub, limitWarnings(warnings), nil
}

// OmittedWarningsMessage marks where warnings were truncated to MaxWarnings.
const OmittedWarningsMessage = "additional warnings omitted"

// omittedWarningsMessage is kept as an internal alias for package tests and
// helpers that predate the exported notice.
const omittedWarningsMessage = OmittedWarningsMessage

// CapWarnings enforces MaxWarnings on a warning list while preserving the
// first MaxWarnings-1 entries and a visible truncation notice.
func CapWarnings(warnings []string) []string {
	return capWarnings(warnings, len(warnings) > MaxWarnings)
}

// limitWarnings is the internal entry point used by Read.
func limitWarnings(warnings []string) []string {
	return CapWarnings(warnings)
}

// capWarnings applies the package warning cap. dropped indicates that a
// producer already stopped collecting warnings at the limit.
func capWarnings(warnings []string, dropped bool) []string {
	return capWarningsAt(warnings, MaxWarnings, dropped)
}

// capWarningsAt enforces limit while preserving the same truncation policy for
// warning producers and merged lists, including limits of zero or one.
func capWarningsAt(warnings []string, limit int, dropped bool) []string {
	if !dropped && len(warnings) <= limit {
		return warnings
	}
	if limit <= 1 {
		return []string{OmittedWarningsMessage}
	}
	keep := len(warnings)
	if keep > limit-1 {
		keep = limit - 1
	}
	limited := make([]string, 0, keep+1)
	limited = append(limited, warnings[:keep]...)
	limited = append(limited, OmittedWarningsMessage)
	return limited
}

// readEntry reads a single named metadata entry with size and path checks.
func readEntry(zr *zip.Reader, name string) ([]byte, error) {
	return readResource(zr, name, MaxMetadataBytes)
}

func readResource(zr *zip.Reader, name string, limit int) ([]byte, error) {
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
	if found.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("%s exceeds size limit", name)
	}
	rc, err := found.Open()
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%s exceeds size limit", name)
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
	dec, err := newXMLDecoder(data)
	if err != nil {
		return "", nil, fmt.Errorf("parse %s: %w", containerPath, err)
	}
	var doc containerDocument
	if err := dec.Decode(&doc); err != nil {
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
	resolved, ok := resolveHref("", packagePath)
	if !ok {
		return "", nil, fmt.Errorf("unsafe package path %q", packagePath)
	}
	packagePath = resolved
	var warnings []string
	if packageCount > 1 {
		warnings = append(warnings, "multiple renditions declared; review required")
	}
	return packagePath, warnings, nil
}
