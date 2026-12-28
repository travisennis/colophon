package epub

import (
	"encoding/binary"
	"fmt"
	"io"
)

const (
	zipEndSignature        = 0x06054b50
	zipEndRecordSize       = 22
	zipEndMaxEntries       = 0xffff
	zipEndMaxDirectorySize = 0xffffffff
	zip64LocatorSignature  = 0x07064b50
	zip64LocatorSize       = 20
	zip64EndSignature      = 0x06064b50
	zip64EndRecordSize     = 56
	zip64TotalEntriesAt    = 32
)

// checkArchiveEntryLimit rejects archives that declare too many central
// directory entries before archive/zip allocates per-entry structures.
func checkArchiveEntryLimit(r io.ReaderAt, size int64) error {
	count, ok := declaredArchiveEntries(r, size)
	if !ok || count <= MaxArchiveEntries {
		return nil
	}
	return fmt.Errorf("archive has %d entries (limit %d)", count, MaxArchiveEntries)
}

// declaredArchiveEntries reads only the end-of-central-directory tail,
// following the ZIP64 record when the standard fields carry sentinel values.
func declaredArchiveEntries(r io.ReaderAt, size int64) (uint64, bool) {
	endOffset, end, ok := findZipDirectoryEnd(r, size)
	if !ok {
		return 0, false
	}
	entries := uint64(binary.LittleEndian.Uint16(end[10:12]))
	directorySize := binary.LittleEndian.Uint32(end[12:16])
	directoryOffset := binary.LittleEndian.Uint32(end[16:20])
	if entries == zipEndMaxEntries || directorySize == zipEndMaxDirectorySize || directoryOffset == zipEndMaxDirectorySize {
		if count, ok := zip64ArchiveEntries(r, size, endOffset); ok {
			return count, true
		}
	}
	return entries, true
}

func findZipDirectoryEnd(r io.ReaderAt, size int64) (int64, []byte, bool) {
	if size < zipEndRecordSize {
		return 0, nil, false
	}
	for _, window := range [...]int64{1024, 65 * 1024} {
		n := min(window, size)
		buf := make([]byte, int(n))
		if got, _ := r.ReadAt(buf, size-n); got != len(buf) {
			return 0, nil, false
		}
		for i := len(buf) - zipEndRecordSize; i >= 0; i-- {
			if buf[i] != 'P' || buf[i+1] != 'K' || buf[i+2] != 5 || buf[i+3] != 6 {
				continue
			}
			commentLen := int(binary.LittleEndian.Uint16(buf[i+20 : i+22]))
			if i+zipEndRecordSize+commentLen > len(buf) {
				return 0, nil, false
			}
			return size - n + int64(i), buf[i : i+zipEndRecordSize], true
		}
		if n == size {
			break
		}
	}
	return 0, nil, false
}

func zip64ArchiveEntries(r io.ReaderAt, size, endOffset int64) (uint64, bool) {
	locatorOffset := endOffset - zip64LocatorSize
	if locatorOffset < 0 {
		return 0, false
	}
	var locator [zip64LocatorSize]byte
	if got, _ := r.ReadAt(locator[:], locatorOffset); got != len(locator) {
		return 0, false
	}
	if binary.LittleEndian.Uint32(locator[0:4]) != zip64LocatorSignature ||
		binary.LittleEndian.Uint32(locator[4:8]) != 0 ||
		binary.LittleEndian.Uint32(locator[16:20]) != 1 {
		return 0, false
	}
	offset := binary.LittleEndian.Uint64(locator[8:16])
	if size < zip64EndRecordSize || offset > uint64(size-zip64EndRecordSize) {
		return 0, false
	}
	var record [zip64EndRecordSize]byte
	if got, _ := r.ReadAt(record[:], int64(offset)); got != len(record) {
		return 0, false
	}
	if binary.LittleEndian.Uint32(record[0:4]) != zip64EndSignature {
		return 0, false
	}
	return binary.LittleEndian.Uint64(record[zip64TotalEntriesAt : zip64TotalEntriesAt+8]), true
}
