package epub

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub/epubtest"
)

func testZipEndRecord(entries uint16, directorySize, directoryOffset uint32) []byte {
	record := make([]byte, zipEndRecordSize)
	binary.LittleEndian.PutUint32(record[0:4], zipEndSignature)
	binary.LittleEndian.PutUint16(record[8:10], entries)
	binary.LittleEndian.PutUint16(record[10:12], entries)
	binary.LittleEndian.PutUint32(record[12:16], directorySize)
	binary.LittleEndian.PutUint32(record[16:20], directoryOffset)
	return record
}

func testCentralDirectory(entries int) []byte {
	data := make([]byte, entries*zipDirectoryHeaderSize)
	for offset := 0; offset < len(data); offset += zipDirectoryHeaderSize {
		binary.LittleEndian.PutUint32(data[offset:offset+4], zipDirectoryHeaderSig)
	}
	return data
}

func testDirectoryArchive(cd []byte, entries uint16, directorySize, directoryOffset uint32) []byte {
	data := make([]byte, 0, len(cd)+zipEndRecordSize)
	data = append(data, cd...)
	return append(data, testZipEndRecord(entries, directorySize, directoryOffset)...)
}

func testZip64EndArchive(prefix []byte, zip64Entries, zip64Size, zip64Offset uint64, classicEntries uint16, classicSize, classicOffset uint32) []byte {
	recordOffset := len(prefix)
	data := make([]byte, 0, len(prefix)+zip64EndRecordSize+zip64LocatorSize+zipEndRecordSize)
	data = append(data, prefix...)

	record := make([]byte, zip64EndRecordSize)
	binary.LittleEndian.PutUint32(record[0:4], zip64EndSignature)
	binary.LittleEndian.PutUint64(record[4:12], zip64EndRecordSize-12)
	binary.LittleEndian.PutUint64(record[24:32], zip64Entries)
	binary.LittleEndian.PutUint64(record[zip64TotalEntriesAt:zip64TotalEntriesAt+8], zip64Entries)
	binary.LittleEndian.PutUint64(record[zip64DirectorySizeAt:zip64DirectorySizeAt+8], zip64Size)
	binary.LittleEndian.PutUint64(record[zip64DirectoryOffsetAt:zip64DirectoryOffsetAt+8], zip64Offset)
	data = append(data, record...)

	locator := make([]byte, zip64LocatorSize)
	binary.LittleEndian.PutUint32(locator[0:4], zip64LocatorSignature)
	binary.LittleEndian.PutUint64(locator[8:16], uint64(recordOffset))
	binary.LittleEndian.PutUint32(locator[16:20], 1)
	data = append(data, locator...)

	return append(data, testZipEndRecord(classicEntries, classicSize, classicOffset)...)
}

func testStandardLimitArchive(prefix int, entries uint16) []byte {
	data := make([]byte, prefix+zipEndRecordSize)
	copy(data[prefix:], testZipEndRecord(entries, 0, 0))
	return data
}

func testZip64LimitArchive(prefix int, entries uint64) []byte {
	recordOffset := prefix
	locatorOffset := recordOffset + zip64EndRecordSize
	endOffset := locatorOffset + zip64LocatorSize
	data := make([]byte, endOffset+zipEndRecordSize)

	binary.LittleEndian.PutUint32(data[recordOffset:recordOffset+4], zip64EndSignature)
	binary.LittleEndian.PutUint64(data[recordOffset+4:recordOffset+12], zip64EndRecordSize-12)
	binary.LittleEndian.PutUint64(data[recordOffset+zip64TotalEntriesAt:recordOffset+zip64TotalEntriesAt+8], entries)

	binary.LittleEndian.PutUint32(data[locatorOffset:locatorOffset+4], zip64LocatorSignature)
	binary.LittleEndian.PutUint64(data[locatorOffset+8:locatorOffset+16], uint64(recordOffset))
	binary.LittleEndian.PutUint32(data[locatorOffset+16:locatorOffset+20], 1)

	copy(data[endOffset:], testZipEndRecord(zipEndMaxEntries, zipEndMaxDirectorySize, zipEndMaxDirectorySize))
	return data
}

func TestArchiveEntryLimitUsesDeclaredCounts(t *testing.T) {
	standardCD := testCentralDirectory(MaxArchiveEntries)
	zip64CD := testCentralDirectory(MaxArchiveEntries)
	cases := []struct {
		name      string
		data      []byte
		wantCount uint64
		wantErr   bool
	}{
		{
			name:      "standard at limit",
			data:      testDirectoryArchive(standardCD, MaxArchiveEntries, uint32(len(standardCD)), 0),
			wantCount: MaxArchiveEntries,
		},
		{
			name:      "standard over limit",
			data:      testStandardLimitArchive(256, MaxArchiveEntries+1),
			wantCount: MaxArchiveEntries + 1,
			wantErr:   true,
		},
		{
			name: "zip64 at limit",
			data: testZip64EndArchive(zip64CD, MaxArchiveEntries, uint64(len(zip64CD)), 0,
				zipEndMaxEntries, zipEndMaxDirectorySize, zipEndMaxDirectorySize),
			wantCount: MaxArchiveEntries,
		},
		{
			name:      "zip64 over limit",
			data:      testZip64LimitArchive(128, MaxArchiveEntries+1),
			wantCount: MaxArchiveEntries + 1,
			wantErr:   true,
		},
		{
			name:      "zip64 huge count",
			data:      testZip64LimitArchive(128, 1<<40),
			wantCount: 1 << 40,
			wantErr:   true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			count, ok := declaredArchiveEntries(bytes.NewReader(tc.data), int64(len(tc.data)))
			if !ok || count != tc.wantCount {
				t.Fatalf("declaredArchiveEntries = %d, %v; want %d, true", count, ok, tc.wantCount)
			}
			err := checkArchiveEntryLimit(bytes.NewReader(tc.data), int64(len(tc.data)))
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "entries") {
					t.Fatalf("checkArchiveEntryLimit error = %v, want entry limit error", err)
				}
			} else if err != nil {
				t.Fatalf("checkArchiveEntryLimit error = %v, want nil", err)
			}
		})
	}
}

func TestArchivePreflightRejectsForgedSmallCount(t *testing.T) {
	const actualEntries = 1<<16 + 2 // Congruent to the forged count modulo 65536.
	cd := testCentralDirectory(actualEntries)
	data := testDirectoryArchive(cd, 2, uint32(len(cd)), 0)

	if err := checkArchiveEntryLimit(bytes.NewReader(data), int64(len(data))); err == nil || !strings.Contains(err.Error(), "entries") {
		t.Fatalf("checkArchiveEntryLimit error = %v, want entry limit error", err)
	}
	if _, _, err := Read(bytes.NewReader(data), int64(len(data))); err == nil || !strings.Contains(err.Error(), "entries") {
		t.Fatalf("Read error = %v, want entry limit error", err)
	}
}

func TestArchivePreflightRejectsInconsistentZip64Count(t *testing.T) {
	cd := testCentralDirectory(2)
	cases := map[string][]byte{
		"classic fields with ZIP64 present": testZip64EndArchive(cd, 2, uint64(len(cd)), 0, 1, uint32(len(cd)), 0),
		"ZIP64 selected by size sentinel":   testZip64EndArchive(cd, 2, uint64(len(cd)), 0, 1, zipEndMaxDirectorySize, 0),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			err := checkArchiveEntryLimit(bytes.NewReader(data), int64(len(data)))
			if err == nil || !strings.Contains(err.Error(), "inconsistent") {
				t.Fatalf("checkArchiveEntryLimit error = %v, want inconsistent ZIP64 count error", err)
			}
		})
	}
}

func TestArchivePreflightRejectsOutOfBoundsDirectory(t *testing.T) {
	cd := testCentralDirectory(1)
	cases := map[string][]byte{
		"offset beyond file": testDirectoryArchive(cd, 1, uint32(len(cd)), uint32(len(cd)+zipEndRecordSize+1)),
		"size beyond file":   testDirectoryArchive(cd, 1, uint32(len(cd)+zipEndRecordSize+1), 0),
		"ZIP64 size beyond file": testZip64EndArchive(cd, 1, uint64(len(cd)+100), 0,
			zipEndMaxEntries, zipEndMaxDirectorySize, zipEndMaxDirectoryOffset),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			err := checkArchiveEntryLimit(bytes.NewReader(data), int64(len(data)))
			if err == nil || !strings.Contains(err.Error(), "exceeds file size") {
				t.Fatalf("checkArchiveEntryLimit error = %v, want directory bounds error", err)
			}
		})
	}
}

func TestArchivePreflightAcceptsValidZIPAndZIP64(t *testing.T) {
	standard, err := epubtest.Build(epubtest.Book{Title: "Valid"})
	if err != nil {
		t.Fatal(err)
	}
	endOffset, end, ok := findZipDirectoryEnd(bytes.NewReader(standard), int64(len(standard)))
	if !ok || endOffset+zipEndRecordSize != int64(len(standard)) {
		t.Fatalf("fixture EOCD offset = %d, ok = %v, size = %d", endOffset, ok, len(standard))
	}
	entries := uint64(binary.LittleEndian.Uint16(end[10:12]))
	directorySize := uint64(binary.LittleEndian.Uint32(end[12:16]))
	directoryOffset := uint64(binary.LittleEndian.Uint32(end[16:20]))
	zip64Sentinel := testZip64EndArchive(standard[:endOffset], entries, directorySize, directoryOffset,
		zipEndMaxEntries, zipEndMaxDirectorySize, zipEndMaxDirectoryOffset)
	zip64Matching := testZip64EndArchive(standard[:endOffset], entries, directorySize, directoryOffset,
		uint16(entries), uint32(directorySize), uint32(directoryOffset))

	for name, data := range map[string][]byte{
		"standard ZIP":        standard,
		"ZIP64 sentinel":      zip64Sentinel,
		"ZIP64 matching EOCD": zip64Matching,
	} {
		t.Run(name, func(t *testing.T) {
			if err := checkArchiveEntryLimit(bytes.NewReader(data), int64(len(data))); err != nil {
				t.Fatalf("checkArchiveEntryLimit error = %v, want nil", err)
			}
			reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatalf("zip.NewReader error = %v", err)
			}
			if uint64(len(reader.File)) != entries {
				t.Fatalf("zip entries = %d, want %d", len(reader.File), entries)
			}
			pub, _, err := Read(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatalf("Read error = %v", err)
			}
			if pub.Title != "Valid" {
				t.Fatalf("title = %q, want Valid", pub.Title)
			}
		})
	}
}

func TestReadAndCoverRejectDeclaredEntryCountBeforeZIPReader(t *testing.T) {
	archives := map[string][]byte{
		"standard": testStandardLimitArchive(256, MaxArchiveEntries+1),
		"zip64":    testZip64LimitArchive(128, 1<<40),
	}
	for name, data := range archives {
		t.Run(name, func(t *testing.T) {
			if _, _, err := Read(bytes.NewReader(data), int64(len(data))); err == nil || !strings.Contains(err.Error(), "entries") {
				t.Fatalf("Read error = %v, want declared entry limit error", err)
			}
			if _, err := CoverData(bytes.NewReader(data), int64(len(data)), Cover{Path: "cover.jpg"}); !errors.Is(err, errCover) {
				t.Fatalf("CoverData error = %v, want errCover", err)
			}
		})
	}
}
