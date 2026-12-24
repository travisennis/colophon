// Package library owns the scanned book list and verified access to source
// files. The snapshot built by Open is immutable for the lifetime of the
// Library.
package library

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/travisennis/colophon/internal/epub"
)

// Errors returned by Library lookups and source opens.
var (
	ErrNotFound    = errors.New("book not found")
	ErrUnavailable = errors.New("book unavailable")
)

const (
	// EPUBMediaType is the media type of an original EPUB download.
	EPUBMediaType = "application/epub+zip"
	editionPrefix = "urn:colophon:edition:"
)

// Publication is one edition in the library snapshot.
type Publication struct {
	ID            string
	Title         string
	Creators      []string
	Modified      time.Time
	Filename      string
	Size          int64
	MediaType     string
	TitleFallback bool
}

// Warning describes a recoverable problem found while building the snapshot.
type Warning struct {
	Name    string
	Message string
}

// Library is an immutable snapshot of the EPUBs in one root directory.
type Library struct {
	root     *os.Root
	books    []entry
	byID     map[string]int
	warnings []Warning
}

type entry struct {
	pub    Publication
	source sourceRef
}

type sourceRef struct {
	name        string
	info        os.FileInfo
	size        int64
	modTime     time.Time
	changeTime  time.Time
	changeKnown bool
	digest      [32]byte
}

// Source is a verified open handle to one book's original bytes.
type Source struct {
	File    *os.File
	Name    string
	Size    int64
	ModTime time.Time
	ETag    string
}

// Close releases the underlying file handle.
func (s *Source) Close() error {
	if s == nil || s.File == nil {
		return nil
	}
	return s.File.Close()
}

// Open resolves dir once and builds the startup snapshot.
func Open(dir string) (*Library, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	l := &Library{root: root, byID: make(map[string]int)}
	if err := l.scan(); err != nil {
		root.Close()
		return nil, err
	}
	return l, nil
}

// Close releases the root directory handle.
func (l *Library) Close() error {
	if l == nil || l.root == nil {
		return nil
	}
	return l.root.Close()
}

type candidate struct {
	name          string
	info          os.FileInfo
	size          int64
	modTime       time.Time
	changeTime    time.Time
	changeKnown   bool
	digest        [32]byte
	pub           epub.Publication
	titleFallback bool
}

var errSkipped = errors.New("not a regular file")

func (l *Library) scan() error {
	dir, err := l.root.Open(".")
	if err != nil {
		return err
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return err
	}

	var names []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if !strings.EqualFold(filepath.Ext(name), ".epub") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)

	var candidates []candidate
	for _, name := range names {
		c, warnings, err := l.inspect(name)
		if errors.Is(err, errSkipped) {
			continue
		}
		if err != nil {
			l.warnings = append(l.warnings, Warning{Name: name, Message: err.Error()})
			continue
		}
		for _, message := range warnings {
			l.warnings = append(l.warnings, Warning{Name: name, Message: message})
		}
		candidates = append(candidates, c)
	}

	counts := make(map[[32]byte]int, len(candidates))
	for _, c := range candidates {
		counts[c.digest]++
	}
	books := make([]entry, 0, len(candidates))
	for _, c := range candidates {
		id := editionID(c.digest, c.name, counts[c.digest] > 1)
		if _, exists := l.byID[id]; exists {
			return fmt.Errorf("duplicate edition identifier for %q", c.name)
		}
		pub := Publication{
			ID:            id,
			Title:         c.pub.Title,
			Creators:      append([]string(nil), c.pub.Creators...),
			Modified:      c.modTime,
			Filename:      c.name,
			Size:          c.size,
			MediaType:     EPUBMediaType,
			TitleFallback: c.titleFallback,
		}
		books = append(books, entry{
			pub: pub,
			source: sourceRef{
				name:        c.name,
				info:        c.info,
				size:        c.size,
				modTime:     c.modTime,
				changeTime:  c.changeTime,
				changeKnown: c.changeKnown,
				digest:      c.digest,
			},
		})
	}
	sort.Slice(books, func(i, j int) bool {
		ti := strings.ToLower(books[i].pub.Title)
		tj := strings.ToLower(books[j].pub.Title)
		if ti != tj {
			return ti < tj
		}
		return books[i].pub.ID < books[j].pub.ID
	})
	for i := range books {
		l.byID[books[i].pub.ID] = i
	}
	l.books = books
	return nil
}

func (l *Library) inspect(name string) (candidate, []string, error) {
	lstat, err := l.root.Lstat(name)
	if err != nil {
		return candidate{}, nil, err
	}
	if !lstat.Mode().IsRegular() {
		return candidate{}, nil, errSkipped
	}
	f, err := openNoFollow(l.root, name)
	if err != nil {
		return candidate{}, nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return candidate{}, nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(lstat, info) {
		return candidate{}, nil, errors.New("file changed during scan")
	}
	size := info.Size()
	changeTime, changeKnown := fileChangeTime(info)

	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return candidate{}, nil, err
	}
	var digest [32]byte
	copy(digest[:], hasher.Sum(nil))

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return candidate{}, nil, err
	}
	pub, warnings, err := epub.Read(f, size)
	if err != nil {
		return candidate{}, nil, err
	}

	after, err := f.Stat()
	if err != nil {
		return candidate{}, nil, err
	}
	afterChange, afterChangeKnown := fileChangeTime(after)
	if after.Size() != size || !after.ModTime().Equal(info.ModTime()) || !os.SameFile(info, after) ||
		afterChangeKnown != changeKnown || (changeKnown && !afterChange.Equal(changeTime)) {
		return candidate{}, nil, errors.New("file changed during scan")
	}

	titleFallback := false
	if pub.Title == "" {
		titleFallback = true
		pub.Title = fallbackTitle(name)
		warnings = append(warnings, "missing title; using filename")
	}
	return candidate{
		name:          name,
		info:          info,
		size:          size,
		modTime:       info.ModTime(),
		changeTime:    changeTime,
		changeKnown:   changeKnown,
		digest:        digest,
		pub:           pub,
		titleFallback: titleFallback,
	}, warnings, nil
}

// editionID derives the opaque public edition identifier from the content
// digest. Identical copies are disambiguated by relative filename.
func editionID(digest [32]byte, name string, duplicate bool) string {
	id := editionPrefix + hex.EncodeToString(digest[:16])
	if duplicate {
		nameDigest := sha256.Sum256([]byte(name))
		id += "-" + hex.EncodeToString(nameDigest[:4])
	}
	return id
}

func fallbackTitle(name string) string {
	title := strings.TrimSuffix(name, filepath.Ext(name))
	if title == "" {
		return name
	}
	return title
}

// List returns the snapshot in deterministic title then ID order.
func (l *Library) List() []Publication {
	out := make([]Publication, len(l.books))
	for i := range l.books {
		out[i] = clonePublication(l.books[i].pub)
	}
	return out
}

// Get returns one publication by public edition ID.
func (l *Library) Get(id string) (Publication, bool) {
	i, ok := l.byID[id]
	if !ok {
		return Publication{}, false
	}
	return clonePublication(l.books[i].pub), true
}

// Warnings returns problems found while building the snapshot.
func (l *Library) Warnings() []Warning {
	return append([]Warning(nil), l.warnings...)
}

func clonePublication(p Publication) Publication {
	p.Creators = append([]string(nil), p.Creators...)
	return p
}

// OpenSource opens the original file for an edition after verifying that the
// path still names the same regular file with the same size, modification time
// and change time. When the platform cannot report a change time, it also
// verifies the content digest in bounded memory. A replaced, missing, symlinked
// or edited path is reported as unavailable.
func (l *Library) OpenSource(id string) (*Source, error) {
	i, ok := l.byID[id]
	if !ok {
		return nil, ErrNotFound
	}
	src := l.books[i].source

	lstat, err := l.root.Lstat(src.name)
	if err != nil {
		return nil, ErrUnavailable
	}
	if !sourceMatches(src, lstat) {
		return nil, ErrUnavailable
	}

	f, err := openNoFollow(l.root, src.name)
	if err != nil {
		return nil, ErrUnavailable
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, ErrUnavailable
	}
	if !sourceMatches(src, info) {
		f.Close()
		return nil, ErrUnavailable
	}
	// Whole-second timestamps may come from a coarse filesystem where edits
	// within the same second leave the change time untouched.
	if !src.changeKnown || src.changeTime.Nanosecond() == 0 {
		if err := verifySourceDigest(f, src); err != nil {
			f.Close()
			return nil, ErrUnavailable
		}
	}
	return &Source{
		File:    f,
		Name:    src.name,
		Size:    src.size,
		ModTime: src.modTime,
		ETag:    `"` + hex.EncodeToString(src.digest[:]) + `"`,
	}, nil
}

func sourceMatches(src sourceRef, info os.FileInfo) bool {
	if !info.Mode().IsRegular() || !os.SameFile(src.info, info) ||
		info.Size() != src.size || !info.ModTime().Equal(src.modTime) {
		return false
	}
	if src.changeKnown {
		changeTime, ok := fileChangeTime(info)
		return ok && changeTime.Equal(src.changeTime)
	}
	return true
}

const digestBufferSize = 32 * 1024

// verifySourceDigest checks the opened file against the indexed digest using
// a fixed-size buffer, then rewinds it for serving.
func verifySourceDigest(f *os.File, src sourceRef) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	hasher := sha256.New()
	buf := make([]byte, digestBufferSize)
	n, err := io.CopyBuffer(hasher, io.LimitReader(f, src.size+1), buf)
	if err != nil {
		return err
	}
	if n != src.size {
		return errors.New("source size changed")
	}
	var digest [32]byte
	copy(digest[:], hasher.Sum(nil))
	if digest != src.digest {
		return errors.New("source content changed")
	}
	after, err := f.Stat()
	if err != nil {
		return err
	}
	if !after.Mode().IsRegular() || !os.SameFile(src.info, after) ||
		after.Size() != src.size || !after.ModTime().Equal(src.modTime) {
		return errors.New("source changed during verification")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return nil
}
