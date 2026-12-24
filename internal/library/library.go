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

// Publication is one edition in the library snapshot. The first fields are
// display values; the structured fields preserve the ordered source metadata
// and normalized search inputs.
type Publication struct {
	ID            string
	Title         string
	Creators      []string
	Modified      time.Time
	Filename      string
	Size          int64
	MediaType     string
	TitleFallback bool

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
	warnings      []string
}

var errSkipped = errors.New("not a regular file")

func candidateNames(root *os.Root) ([]string, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if !strings.EqualFold(filepath.Ext(name), ".epub") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func (l *Library) scan() error {
	names, err := candidateNames(l.root)
	if err != nil {
		return err
	}

	var candidates []candidate
	for _, name := range names {
		c, warnings, err := inspectCandidate(l.root, name)
		if errors.Is(err, errSkipped) {
			continue
		}
		if err != nil {
			l.warnings = append(l.warnings, Warning{Name: name, Message: err.Error()})
			continue
		}
		c.warnings = append([]string(nil), warnings...)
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
		pub := libraryPublication(c, id)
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
		ti := books[i].pub.TitleSort
		tj := books[j].pub.TitleSort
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

func libraryPublication(c candidate, id string) Publication {
	pub := Publication{
		ID:                     id,
		Title:                  c.pub.Title,
		Creators:               append([]string(nil), c.pub.Creators...),
		Modified:               c.modTime,
		Filename:               c.name,
		Size:                   c.size,
		MediaType:              EPUBMediaType,
		TitleFallback:          c.titleFallback,
		Titles:                 cloneTitles(c.pub.Titles),
		Contributors:           append([]string(nil), c.pub.Contributors...),
		People:                 clonePeople(c.pub.People),
		Dates:                  append([]epub.Date(nil), c.pub.Dates...),
		PublicationDate:        cloneDatePointer(c.pub.PublicationDate),
		Identifiers:            append([]epub.Identifier(nil), c.pub.Identifiers...),
		PrimaryIdentifier:      c.pub.PrimaryIdentifier,
		WorkReferences:         append([]string(nil), c.pub.WorkReferences...),
		Series:                 append([]epub.Series(nil), c.pub.Series...),
		Publisher:              c.pub.Publisher,
		Publishers:             append([]string(nil), c.pub.Publishers...),
		Language:               c.pub.Language,
		Languages:              append([]string(nil), c.pub.Languages...),
		Rights:                 append([]string(nil), c.pub.Rights...),
		Subjects:               append([]string(nil), c.pub.Subjects...),
		Description:            c.pub.Description,
		Descriptions:           append([]string(nil), c.pub.Descriptions...),
		Cover:                  cloneCover(c.pub.Cover),
		PackageVersion:         c.pub.PackageVersion,
		PackageModified:        c.pub.PackageModified,
		PackageModifiedTime:    c.pub.PackageModifiedTime,
		HasPackageModifiedTime: c.pub.HasPackageModifiedTime,
		Warnings:               append([]string(nil), c.warnings...),
	}
	if !c.titleFallback && c.pub.TitleSort != "" {
		pub.TitleSort = NormalizeText(c.pub.TitleSort)
	}
	if pub.TitleSort == "" {
		pub.TitleSort = NormalizeText(pub.Title)
	}
	pub.Search = buildSearchInputs(&pub)
	return pub
}

func inspectCandidate(root *os.Root, name string) (candidate, []string, error) {
	lstat, err := root.Lstat(name)
	if err != nil {
		return candidate{}, nil, err
	}
	if !lstat.Mode().IsRegular() {
		return candidate{}, nil, errSkipped
	}
	f, err := openNoFollow(root, name)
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
