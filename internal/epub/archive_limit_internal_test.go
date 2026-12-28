package epub

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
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
	binary.LittleEndian.PutUint64(data[recordOffset+zip64TotalEntriesAt:recordOffset+zip64TotalEntriesAt+8], entries)

	binary.LittleEndian.PutUint32(data[locatorOffset:locatorOffset+4], zip64LocatorSignature)
	binary.LittleEndian.PutUint64(data[locatorOffset+8:locatorOffset+16], uint64(recordOffset))
	binary.LittleEndian.PutUint32(data[locatorOffset+16:locatorOffset+20], 1)

	copy(data[endOffset:], testZipEndRecord(zipEndMaxEntries, zipEndMaxDirectorySize, zipEndMaxDirectorySize))
	return data
}

func TestArchiveEntryLimitUsesDeclaredCounts(t *testing.T) {
	cases := []struct {
		name      string
		data      []byte
		wantCount uint64
		wantErr   bool
	}{
		{
			name:      "standard at limit",
			data:      testStandardLimitArchive(256, MaxArchiveEntries),
			wantCount: MaxArchiveEntries,
		},
		{
			name:      "standard over limit",
			data:      testStandardLimitArchive(256, MaxArchiveEntries+1),
			wantCount: MaxArchiveEntries + 1,
			wantErr:   true,
		},
		{
			name:      "zip64 at limit",
			data:      testZip64LimitArchive(128, MaxArchiveEntries),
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
