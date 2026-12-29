package epub

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
)

// Archive is a parsed EPUB ZIP archive with its entries indexed by name.
// It lets metadata, resource, and repeated cover reads share one central
// directory parse and constant-time entry lookups.
type Archive struct {
	entries map[string]archiveEntry
}

type archiveEntry struct {
	file      *zip.File
	duplicate bool
}

// archiveParseError retains the raw ZIP parse failure for CoverData's error
// contract while letting Read present the historical diagnostic prefix.
type archiveParseError struct {
	err error
}

func (e *archiveParseError) Error() string { return e.err.Error() }
func (e *archiveParseError) Unwrap() error { return e.err }

// OpenArchive checks the archive entry limit, parses the ZIP central
// directory, and indexes entries by their exact archive name. The returned
// Archive is safe for concurrent use when r is safe for concurrent ReadAt
// calls.
func OpenArchive(r io.ReaderAt, size int64) (*Archive, error) {
	archive, err := openArchive(r, size)
	if err != nil {
		var parseErr *archiveParseError
		if errors.As(err, &parseErr) {
			return nil, fmt.Errorf("not a readable ZIP archive: %w", parseErr.err)
		}
		return nil, err
	}
	return archive, nil
}

func openArchive(r io.ReaderAt, size int64) (*Archive, error) {
	if err := checkArchiveEntryLimit(r, size); err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, &archiveParseError{err}
	}
	if len(zr.File) > MaxArchiveEntries {
		return nil, fmt.Errorf("archive has %d entries (limit %d)", len(zr.File), MaxArchiveEntries)
	}
	entries := make(map[string]archiveEntry, len(zr.File))
	for _, file := range zr.File {
		if entry, ok := entries[file.Name]; ok {
			entry.duplicate = true
			entries[file.Name] = entry
			continue
		}
		entries[file.Name] = archiveEntry{file: file}
	}
	return &Archive{entries: entries}, nil
}

// Read parses the package document referenced by the archive and returns its
// metadata and recoverable warnings. Its behavior matches Read.
func (a *Archive) Read() (Publication, []string, error) {
	container, err := a.readEntry(containerPath)
	if err != nil {
		return Publication{}, nil, err
	}
	packagePath, warnings, err := parseContainer(container)
	if err != nil {
		return Publication{}, nil, err
	}

	packageData, err := a.readEntry(packagePath)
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

// readEntry reads a single named metadata entry with size and path checks.
func (a *Archive) readEntry(name string) ([]byte, error) {
	return a.readResource(name, MaxMetadataBytes)
}

func (a *Archive) readResource(name string, limit int) ([]byte, error) {
	if !safeRelativePath(name) {
		return nil, fmt.Errorf("unsafe archive path %q", name)
	}
	entry, ok := a.entries[name]
	if !ok {
		return nil, fmt.Errorf("missing %s", name)
	}
	if entry.duplicate {
		return nil, fmt.Errorf("duplicate archive entry %q", name)
	}
	found := entry.file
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
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%s exceeds size limit", name)
	}
	return data, nil
}
