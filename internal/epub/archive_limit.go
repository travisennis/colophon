package epub

import (
	"encoding/binary"
	"fmt"
	"io"
)

const (
	zipEndSignature          = 0x06054b50
	zipEndRecordSize         = 22
	zipEndMaxEntries         = 0xffff
	zipEndMaxDirectorySize   = 0xffffffff
	zipEndMaxDirectoryOffset = 0xffffffff
	zip64LocatorSignature    = 0x07064b50
	zip64LocatorSize         = 20
	zip64EndSignature        = 0x06064b50
	zip64EndRecordSize       = 56
	zip64TotalEntriesAt      = 32
	zip64DirectorySizeAt     = 40
	zip64DirectoryOffsetAt   = 48
	zipDirectoryHeaderSig    = 0x02014b50
	zipDirectoryHeaderSize   = 46
)

type zipDirectoryEnd struct {
	// endOffset is the offset used to align the end of the central directory:
	// the ZIP64 end record when present, otherwise the classic EOCD.
	endOffset int64
	entries   uint64
	size      uint64
	offset    uint64
}

type zip64DirectoryEnd struct {
	recordOffset int64
	entries      uint64
	size         uint64
	offset       uint64
}

// checkArchiveEntryLimit rejects archives that declare too many central
// directory entries, carry inconsistent end records, or contain more
// central-directory headers than MaxArchiveEntries before archive/zip
// allocates per-entry structures.
func checkArchiveEntryLimit(r io.ReaderAt, size int64) error {
	end, ok, err := parseZipDirectoryEnd(r, size)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if end.entries > MaxArchiveEntries {
		return fmt.Errorf("archive has %d entries (limit %d)", end.entries, MaxArchiveEntries)
	}
	return checkZipCentralDirectory(r, size, end)
}

// declaredArchiveEntries reads the end-of-central-directory tail and returns
// the declared entry count, following the ZIP64 record when present.
func declaredArchiveEntries(r io.ReaderAt, size int64) (uint64, bool) {
	end, ok, err := parseZipDirectoryEnd(r, size)
	if err != nil || !ok {
		return 0, false
	}
	return end.entries, true
}

func parseZipDirectoryEnd(r io.ReaderAt, size int64) (zipDirectoryEnd, bool, error) {
	endOffset, end, ok := findZipDirectoryEnd(r, size)
	if !ok {
		return zipDirectoryEnd{}, false, nil
	}
	classicEntries := uint64(binary.LittleEndian.Uint16(end[10:12]))
	classicSize := uint64(binary.LittleEndian.Uint32(end[12:16]))
	classicOffset := uint64(binary.LittleEndian.Uint32(end[16:20]))
	needsZip64 := classicEntries == zipEndMaxEntries ||
		classicSize == zipEndMaxDirectorySize ||
		classicOffset == zipEndMaxDirectoryOffset

	zip64, hasZip64, zip64Err := readZip64DirectoryEnd(r, size, endOffset)
	if zip64Err != nil {
		if needsZip64 {
			return zipDirectoryEnd{}, true, fmt.Errorf("archive has an invalid ZIP64 end record: %w", zip64Err)
		}
		// The classic fields do not ask for ZIP64, so stdlib ignores any
		// malformed ZIP64 record tail. Keep accepting such archives.
		hasZip64 = false
	}
	if needsZip64 && !hasZip64 {
		return zipDirectoryEnd{}, true, fmt.Errorf("archive uses ZIP64 end fields without a ZIP64 end record")
	}

	if hasZip64 {
		if classicEntries != zipEndMaxEntries && classicEntries != zip64.entries {
			return zipDirectoryEnd{}, true, fmt.Errorf("inconsistent ZIP entry count: EOCD declares %d, ZIP64 declares %d", classicEntries, zip64.entries)
		}
		if classicSize != zipEndMaxDirectorySize && classicSize != zip64.size {
			return zipDirectoryEnd{}, true, fmt.Errorf("inconsistent ZIP central directory size: EOCD declares %d, ZIP64 declares %d", classicSize, zip64.size)
		}
		if classicOffset != zipEndMaxDirectoryOffset && classicOffset != zip64.offset {
			return zipDirectoryEnd{}, true, fmt.Errorf("inconsistent ZIP central directory offset: EOCD declares %d, ZIP64 declares %d", classicOffset, zip64.offset)
		}
	}

	if needsZip64 {
		return zipDirectoryEnd{
			endOffset: zip64.recordOffset,
			entries:   zip64.entries,
			size:      zip64.size,
			offset:    zip64.offset,
		}, true, nil
	}
	info := zipDirectoryEnd{
		endOffset: endOffset,
		entries:   classicEntries,
		size:      classicSize,
		offset:    classicOffset,
	}
	return info, true, nil
}

func checkZipCentralDirectory(r io.ReaderAt, size int64, end zipDirectoryEnd) error {
	if size < 0 {
		return nil
	}
	fileSize := uint64(size)
	if end.offset > fileSize || end.size > fileSize-end.offset {
		return fmt.Errorf("archive central directory offset %d size %d exceeds file size %d", end.offset, end.size, fileSize)
	}
	rawStart := int64(end.offset)
	if rawStart < 0 || rawStart >= size {
		return fmt.Errorf("archive central directory offset %d exceeds file size %d", end.offset, fileSize)
	}
	endAligned := end.endOffset - int64(end.size)
	if endAligned < 0 {
		return fmt.Errorf("archive central directory size %d exceeds file size %d", end.size, fileSize)
	}

	starts := []int64{rawStart}
	if endAligned != rawStart {
		if endAligned >= size {
			return fmt.Errorf("archive central directory offset %d exceeds file size %d", endAligned, fileSize)
		}
		starts = append(starts, endAligned)
	}

	// archive/zip starts either at the recorded offset (including its
	// prepended-data fallback) or at the end-aligned offset. Scan both so a
	// crafted archive cannot hide an oversized directory behind that choice.
	matched := false
	var firstCount uint64
	for i, start := range starts {
		count, err := countZipCentralDirectoryEntries(r, size, start)
		if err != nil {
			return err
		}
		if i == 0 {
			firstCount = count
		}
		if count == end.entries {
			matched = true
		}
	}
	if !matched {
		return fmt.Errorf("archive central directory has %d entries, end record declares %d", firstCount, end.entries)
	}
	return nil
}

// countZipCentralDirectoryEntries mirrors archive/zip's sequential header loop,
// which ignores the declared directory size. The count is bounded at
// MaxArchiveEntries+1 so a forged count cannot hide an unbounded directory.
func countZipCentralDirectoryEntries(r io.ReaderAt, size, start int64) (uint64, error) {
	var count uint64
	offset := start
	for {
		recordSize, ok := zipCentralDirectoryRecordSize(r, size, offset)
		if !ok {
			return count, nil
		}
		count++
		if count > MaxArchiveEntries {
			return count, fmt.Errorf("archive has more than %d entries (limit %d)", MaxArchiveEntries, MaxArchiveEntries)
		}
		offset += recordSize
	}
}

func zipCentralDirectoryRecordSize(r io.ReaderAt, size, offset int64) (int64, bool) {
	if offset < 0 || offset > size-zipDirectoryHeaderSize {
		return 0, false
	}
	var header [zipDirectoryHeaderSize]byte
	if got, _ := r.ReadAt(header[:], offset); got != len(header) {
		return 0, false
	}
	if binary.LittleEndian.Uint32(header[0:4]) != zipDirectoryHeaderSig {
		return 0, false
	}
	tail := int64(binary.LittleEndian.Uint16(header[28:30])) +
		int64(binary.LittleEndian.Uint16(header[30:32])) +
		int64(binary.LittleEndian.Uint16(header[32:34]))
	recordSize := int64(zipDirectoryHeaderSize) + tail
	if recordSize > size-offset {
		return 0, false
	}
	return recordSize, true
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

func readZip64DirectoryEnd(r io.ReaderAt, size, endOffset int64) (zip64DirectoryEnd, bool, error) {
	locatorOffset := endOffset - zip64LocatorSize
	if locatorOffset < 0 {
		return zip64DirectoryEnd{}, false, nil
	}
	var locator [zip64LocatorSize]byte
	if got, _ := r.ReadAt(locator[:], locatorOffset); got != len(locator) {
		return zip64DirectoryEnd{}, false, nil
	}
	if binary.LittleEndian.Uint32(locator[0:4]) != zip64LocatorSignature {
		return zip64DirectoryEnd{}, false, nil
	}
	if binary.LittleEndian.Uint32(locator[4:8]) != 0 ||
		binary.LittleEndian.Uint32(locator[16:20]) != 1 {
		return zip64DirectoryEnd{}, true, fmt.Errorf("ZIP64 locator has invalid disk fields")
	}
	offset := binary.LittleEndian.Uint64(locator[8:16])
	if size < zip64EndRecordSize || offset > uint64(size-zip64EndRecordSize) {
		return zip64DirectoryEnd{}, true, fmt.Errorf("ZIP64 end record offset %d exceeds file size %d", offset, size)
	}
	var record [zip64EndRecordSize]byte
	if got, _ := r.ReadAt(record[:], int64(offset)); got != len(record) {
		return zip64DirectoryEnd{}, true, fmt.Errorf("ZIP64 end record cannot be read")
	}
	if binary.LittleEndian.Uint32(record[0:4]) != zip64EndSignature {
		return zip64DirectoryEnd{}, true, fmt.Errorf("ZIP64 end record has invalid signature")
	}
	return zip64DirectoryEnd{
		recordOffset: int64(offset),
		entries:      binary.LittleEndian.Uint64(record[zip64TotalEntriesAt : zip64TotalEntriesAt+8]),
		size:         binary.LittleEndian.Uint64(record[zip64DirectorySizeAt : zip64DirectorySizeAt+8]),
		offset:       binary.LittleEndian.Uint64(record[zip64DirectoryOffsetAt : zip64DirectoryOffsetAt+8]),
	}, true, nil
}
