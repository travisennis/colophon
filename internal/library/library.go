// Package library owns the scanned book list, verified access to source
// files, and the private cache that backs warm startups. The snapshot exposed
// by a Library is immutable for its lifetime.
package library

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/travisennis/colophon/internal/bookagent"
	"github.com/travisennis/colophon/internal/epub"
)

const (
	// EPUBMediaType is the media type of an original EPUB download.
	EPUBMediaType = "application/epub+zip"
	editionPrefix = "urn:colophon:edition:"
)

// Publication is one edition in the library snapshot. The first fields are
// display values; the structured fields preserve the ordered source metadata
// and normalized search inputs.
type Publication struct {
	Reading        *Reading `json:"-"`
	Classification *bookagent.Classification
	ID             string
	Title          string
	Creators       []string
	Modified       time.Time
	Filename       string
	Size           int64
	MediaType      string
	TitleFallback  bool

	// Added estimates arrival from file dates for the initial library, then
	// records when this cache first observes each new edition.
	// Updated is the edition's actual catalog change time. Both are persisted
	// with the generation and reset when the cache is rebuilt.
	Added   time.Time
	Updated time.Time
	Stale   bool

	Titles                 []epub.Title
	Contributors           []string
	People                 []epub.Person
	Dates                  []epub.Date
	PublicationDate        *epub.Date
	Identifiers            []epub.Identifier
	PrimaryIdentifier      string
	WorkReferences         []string
	Series                 []epub.Series
	Publisher              string
	Publishers             []string
	Language               string
	Languages              []string
	Rights                 []string
	Subjects               []string
	Description            string
	Descriptions           []string
	Cover                  *epub.Cover
	PackageVersion         string
	PackageModified        string
	PackageModifiedTime    time.Time
	HasPackageModifiedTime bool
	TitleSort              string
	Search                 SearchInputs
	Warnings               []string
}

// Warning describes a recoverable problem found while building the snapshot.
type Warning struct {
	Name    string
	Message string
}

type imageWorkCounters struct {
	decodes atomic.Int64
	renders atomic.Int64
}

// Library is an immutable snapshot of the EPUBs in one root directory.
type Library struct {
	root            *os.Root
	rootPath        string
	rootID          fileIdentityValue
	books           []entry
	byID            map[string]int
	imageDigests    map[[32]byte]struct{}
	incomplete      bool
	warnings        []Warning
	catalogUpdated  time.Time
	generation      int64
	images          *imageCache
	cache           *cacheStore
	lock            *cacheLock
	config          openConfig
	sourceOpens     *atomic.Int64
	imageWork       *imageWorkCounters
	readingShelves  []Shelf
	hasReading      bool
	classified      bool
	overlayDigest   [32]byte
	overlayBaseline *overlayState

	// browsePageBuildHook is an internal test seam invoked when Browse is
	// about to build a page. It is nil in production.
	browsePageBuildHook func()
}

type entry struct {
	pub    Publication
	source sourceRef
}

type fileIdentityValue struct {
	Device uint64
	Inode  uint64
	Known  bool
}

type sourceRef struct {
	name        string
	identity    fileIdentityValue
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

// Close releases the root handle, cache database and cache writer lock.
func (l *Library) Close() error {
	if l == nil {
		return nil
	}
	var first error
	if l.cache != nil {
		if err := l.cache.Close(); err != nil {
			first = err
		}
		l.cache = nil
	}
	if l.lock != nil {
		if err := l.lock.Close(); err != nil && first == nil {
			first = err
		}
		l.lock = nil
	}
	if l.root != nil {
		if err := l.root.Close(); err != nil && first == nil {
			first = err
		}
		l.root = nil
	}
	return first
}

// CatalogUpdated returns the persisted committed catalog change time.
func (l *Library) CatalogUpdated() time.Time {
	if l == nil {
		return time.Time{}
	}
	return l.catalogUpdated
}

// SourceOpens reports how many EPUB source contents this Library has opened,
// including startup reconciliation and verified downloads. A warm startup for
// unchanged files performs zero opens.
func (l *Library) SourceOpens() int64 {
	if l == nil {
		return 0
	}
	return l.sourceOpens.Load()
}

// List returns the snapshot in deterministic title then ID order.
func (l *Library) List() []Publication {
	out := make([]Publication, len(l.books))
	for i := range l.books {
		out[i] = l.visiblePublication(i)
	}
	return out
}

// Get returns one publication by public edition ID.
func (l *Library) Get(id string) (Publication, bool) {
	i, ok := l.byID[id]
	if !ok {
		return Publication{}, false
	}
	return l.visiblePublication(i), true
}

// Warnings returns problems found while building the snapshot.
func (l *Library) Warnings() []Warning {
	return append([]Warning(nil), l.warnings...)
}

func clonePublication(p Publication) Publication {
	if p.Reading != nil {
		r := *p.Reading
		r.Dates = append([]string(nil), r.Dates...)
		r.Series = append([]string(nil), r.Series...)
		p.Reading = &r
	}
	if p.Classification != nil {
		c := *p.Classification
		c.Genres = append([]string(nil), c.Genres...)
		p.Classification = &c
	}
	p.Creators = append([]string(nil), p.Creators...)
	p.Titles = cloneTitles(p.Titles)
	p.Contributors = append([]string(nil), p.Contributors...)
	p.People = clonePeople(p.People)
	p.Dates = append([]epub.Date(nil), p.Dates...)
	p.PublicationDate = cloneDatePointer(p.PublicationDate)
	p.Identifiers = append([]epub.Identifier(nil), p.Identifiers...)
	p.WorkReferences = append([]string(nil), p.WorkReferences...)
	p.Series = append([]epub.Series(nil), p.Series...)
	p.Publishers = append([]string(nil), p.Publishers...)
	p.Languages = append([]string(nil), p.Languages...)
	p.Rights = append([]string(nil), p.Rights...)
	p.Subjects = append([]string(nil), p.Subjects...)
	p.Descriptions = append([]string(nil), p.Descriptions...)
	p.Cover = cloneCover(p.Cover)
	p.Warnings = append([]string(nil), p.Warnings...)
	p.Search = cloneSearchInputs(p.Search)
	return p
}

func cloneTitles(titles []epub.Title) []epub.Title {
	if titles == nil {
		return nil
	}
	out := make([]epub.Title, len(titles))
	for i, title := range titles {
		out[i] = title
		out[i].AlternateScripts = append([]epub.LocalizedText(nil), title.AlternateScripts...)
	}
	return out
}

func clonePeople(people []epub.Person) []epub.Person {
	if people == nil {
		return nil
	}
	out := make([]epub.Person, len(people))
	for i, person := range people {
		out[i] = person
		out[i].AlternateNames = append([]epub.LocalizedText(nil), person.AlternateNames...)
	}
	return out
}

func cloneDatePointer(date *epub.Date) *epub.Date {
	if date == nil {
		return nil
	}
	copy := *date
	return &copy
}

func cloneCover(cover *epub.Cover) *epub.Cover {
	if cover == nil {
		return nil
	}
	copy := *cover
	return &copy
}

func cloneSearchInputs(in SearchInputs) SearchInputs {
	return SearchInputs{
		Titles:      append([]string(nil), in.Titles...),
		People:      append([]string(nil), in.People...),
		Series:      append([]string(nil), in.Series...),
		Identifiers: append([]string(nil), in.Identifiers...),
		Subjects:    append([]string(nil), in.Subjects...),
		Filename:    in.Filename,
		Text:        in.Text,
	}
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
	if l.books[i].pub.Stale {
		return nil, ErrUnavailable
	}
	src := l.books[i].source
	if err := l.checkSourceMetadata(src); err != nil {
		return nil, err
	}

	l.sourceOpens.Add(1)
	f, err := openNoFollow(l.root, src.name)
	if err != nil {
		return nil, ErrUnavailable
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, ErrUnavailable
	}
	if !sourceMatches(src, info) {
		_ = f.Close()
		return nil, ErrUnavailable
	}
	// Whole-second timestamps may come from a coarse filesystem where edits
	// within the same second leave the change time untouched.
	if !src.changeKnown || src.changeTime.Nanosecond() == 0 {
		if err := verifySourceDigest(f, src); err != nil {
			_ = f.Close()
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

func (l *Library) checkSourceMetadata(src sourceRef) error {
	if !l.rootAvailable() {
		return ErrUnavailable
	}
	lstat, err := l.root.Lstat(src.name)
	if err != nil || !sourceMatches(src, lstat) {
		return ErrUnavailable
	}
	return nil
}

func sourceMatches(src sourceRef, info os.FileInfo) bool {
	if isPlaceholder(info) || !info.Mode().IsRegular() ||
		info.Size() != src.size || !info.ModTime().Equal(src.modTime) {
		return false
	}
	currentID := fileIdentity(info)
	if src.identity.Known {
		if !currentID.Known || currentID != src.identity {
			return false
		}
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
	if !after.Mode().IsRegular() ||
		after.Size() != src.size || !after.ModTime().Equal(src.modTime) {
		return errors.New("source changed during verification")
	}
	afterID := fileIdentity(after)
	if src.identity.Known {
		if !afterID.Known || afterID != src.identity {
			return errors.New("source identity changed during verification")
		}
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return nil
}

func fallbackTitle(name string) string {
	title := strings.TrimSuffix(name, filepath.Ext(name))
	if title == "" {
		return name
	}
	return title
}
