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

var errSkipped = errors.New("not a regular file")

type candidate struct {
	name          string
	source        sourceRef
	pub           epub.Publication
	titleFallback bool
	warnings      []string
}

// Open resolves dir once, loads the last committed generation and reconciles
// it with the directory. Unchanged files reuse cached metadata without opening
// their EPUB contents. Changes are committed as one transactional generation.
func Open(dir string, opts ...Option) (*Library, error) {
	cfg := defaultOpenConfig()
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	paths, err := resolveCachePaths(dir, cfg.cacheBase)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(paths.root)
	if err != nil {
		return nil, err
	}
	rootID, err := rootIdentity(root)
	if err != nil {
		root.Close()
		return nil, err
	}
	lock, err := acquireCacheLock(paths)
	if err != nil {
		root.Close()
		return nil, err
	}
	store, err := openCacheStore(paths.dir)
	if err != nil {
		lock.Close()
		root.Close()
		return nil, err
	}
	prev, err := store.loadCurrent()
	if canRebuildCache(err) {
		// Valid schema but unreadable or inconsistent rows: rebuild from sources.
		store.Close()
		if clearErr := clearManagedCache(paths.dir); clearErr != nil {
			lock.Close()
			root.Close()
			return nil, clearErr
		}
		store, err = openCacheStore(paths.dir)
		if err != nil {
			lock.Close()
			root.Close()
			return nil, err
		}
		prev, err = store.loadCurrent()
	}
	if err != nil && !errors.Is(err, errNoGeneration) {
		store.Close()
		lock.Close()
		root.Close()
		return nil, err
	}
	if errors.Is(err, errNoGeneration) {
		prev = nil
	}

	l := &Library{
		root:   root,
		byID:   make(map[string]int),
		cache:  store,
		lock:   lock,
		config: cfg,
	}
	books, updated, generation, err := l.reconcile(prev, rootID)
	if err != nil {
		l.Close()
		return nil, err
	}
	l.books = books
	l.catalogUpdated = updated
	l.generation = generation
	for i := range books {
		if _, exists := l.byID[books[i].pub.ID]; exists {
			l.Close()
			return nil, fmt.Errorf("duplicate edition identifier %q", books[i].pub.ID)
		}
		l.byID[books[i].pub.ID] = i
	}
	return l, nil
}

func rootIdentity(root *os.Root) (fileIdentityValue, error) {
	info, err := root.Stat(".")
	if err != nil {
		return fileIdentityValue{}, err
	}
	return fileIdentity(info), nil
}

func (l *Library) addWarning(name, message string) {
	l.warnings = append(l.warnings, Warning{Name: name, Message: message})
}

type scanItem struct {
	name          string
	source        sourceRef
	digest        [32]byte
	primary       string
	titleFallback bool
	warnings      []string
	epubPub       epub.Publication
	pub           Publication

	reused       bool
	preserved    bool
	extracted    bool
	sameNamePrev *cachedEdition
	identityPrev *cachedEdition
	catalogSame  bool
	id           string
}

func (l *Library) reconcile(prev *cachedGeneration, rootID fileIdentityValue) ([]entry, time.Time, int64, error) {
	l.warnings = nil

	names, err := candidateNames(l.root)
	if err != nil {
		return nil, time.Time{}, 0, err
	}
	if len(names) == 0 && prev != nil && len(prev.editions) > 0 {
		// An empty directory that was populated before is suspect when the root
		// identity changed (for example a disconnected or swapped mount). Require
		// a same-root confirmation before committing removal of the catalog.
		if !sameRootIdentity(prev.rootIdentity, rootID) {
			return nil, time.Time{}, 0, errors.New("library root changed and now appears empty; refusing to remove cached catalog")
		}
		confirmed, err := candidateNames(l.root)
		if err != nil {
			return nil, time.Time{}, 0, err
		}
		names = confirmed
	}

	prevByName := make(map[string]*cachedEdition)
	if prev != nil {
		for i := range prev.editions {
			prevByName[prev.editions[i].pub.Filename] = &prev.editions[i]
		}
	}
	prevConsumed := make(map[*cachedEdition]bool)

	var items []*scanItem
	for _, name := range names {
		cur, err := statCandidate(l.root, name)
		if errors.Is(err, errSkipped) {
			continue
		}
		if err != nil {
			l.addWarning(name, err.Error())
			if pe := prevByName[name]; pe != nil {
				item := preservedItem(pe)
				l.addPreservedWarnings(name, item)
				prevConsumed[pe] = true
				items = append(items, item)
			}
			continue
		}
		pe := prevByName[name]
		if pe != nil && fingerprintMatches(pe.source, cur) {
			item := &scanItem{
				name:         name,
				source:       pe.source,
				digest:       pe.source.digest,
				primary:      pe.pub.PrimaryIdentifier,
				pub:          clonePublication(pe.pub),
				reused:       true,
				sameNamePrev: pe,
			}
			// Matching the previously indexed fingerprint means any former stale
			// marker is resolved and the cached source is usable again.
			item.pub.Stale = false
			prevConsumed[pe] = true
			for _, warning := range item.pub.Warnings {
				l.addWarning(name, warning)
			}
			items = append(items, item)
			continue
		}

		cand, warnings, err := inspectCandidateWithHook(l.root, name, func() {
			l.sourceOpens.Add(1)
		})
		if err != nil {
			l.addWarning(name, err.Error())
			if pe != nil {
				item := preservedItem(pe)
				l.addPreservedWarnings(name, item)
				prevConsumed[pe] = true
				items = append(items, item)
			}
			continue
		}
		item := &scanItem{
			name:          name,
			source:        cand.source,
			digest:        cand.source.digest,
			primary:       cand.pub.PrimaryIdentifier,
			titleFallback: cand.titleFallback,
			warnings:      append([]string(nil), warnings...),
			epubPub:       cand.pub,
			extracted:     true,
			sameNamePrev:  pe,
		}
		for _, warning := range warnings {
			l.addWarning(name, warning)
		}
		if pe != nil {
			prevConsumed[pe] = true
		}
		items = append(items, item)
	}

	// Identity pass 1: preserve IDs for unchanged files and same-path edits
	// confirmed by an identical primary identifier.
	usedIDs := make(map[string]bool)
	for _, item := range items {
		if item.reused || item.preserved {
			item.id = item.pub.ID
			item.identityPrev = item.sameNamePrev
			if usedIDs[item.id] {
				return nil, time.Time{}, 0, fmt.Errorf("duplicate edition identifier %q", item.id)
			}
			usedIDs[item.id] = true
			continue
		}
		pe := item.sameNamePrev
		if pe == nil {
			continue
		}
		sameDigest := pe.source.digest == item.digest
		samePrimary := pe.pub.PrimaryIdentifier != "" && pe.pub.PrimaryIdentifier == item.primary
		if sameDigest || samePrimary {
			item.id = pe.pub.ID
			item.identityPrev = pe
			if usedIDs[item.id] {
				return nil, time.Time{}, 0, fmt.Errorf("duplicate edition identifier %q", item.id)
			}
			usedIDs[item.id] = true
		}
	}

	// Identity pass 2: preserve an unambiguous rename by digest. Only a single
	// disappeared edition and a single new file may share the digest.
	missingByDigest := make(map[[32]byte][]*cachedEdition)
	if prev != nil {
		for i := range prev.editions {
			pe := &prev.editions[i]
			if prevConsumed[pe] {
				continue
			}
			missingByDigest[pe.source.digest] = append(missingByDigest[pe.source.digest], pe)
		}
	}
	newByDigest := make(map[[32]byte][]*scanItem)
	for _, item := range items {
		if item.id != "" || item.sameNamePrev != nil {
			continue
		}
		newByDigest[item.digest] = append(newByDigest[item.digest], item)
	}
	for digest, freshItems := range newByDigest {
		missing := missingByDigest[digest]
		if len(missing) != 1 || len(freshItems) != 1 {
			continue
		}
		item := freshItems[0]
		pe := missing[0]
		item.id = pe.pub.ID
		item.identityPrev = pe
		if usedIDs[item.id] {
			return nil, time.Time{}, 0, fmt.Errorf("duplicate edition identifier %q", item.id)
		}
		usedIDs[item.id] = true
	}

	avoidIDs := make(map[string]bool)
	if prev != nil {
		for i := range prev.editions {
			avoidIDs[prev.editions[i].pub.ID] = true
		}
	}

	// Build publications and assign fresh IDs to remaining replacements and new
	// files. Fresh IDs never reuse an ID already present in this generation or
	// one retired from the previous generation.
	for _, item := range items {
		if item.id == "" {
			id, err := l.newEditionID(item.digest, item.name, usedIDs, avoidIDs)
			if err != nil {
				return nil, time.Time{}, 0, err
			}
			if id == "" {
				return nil, time.Time{}, 0, errors.New("empty edition identifier")
			}
			if usedIDs[id] {
				return nil, time.Time{}, 0, fmt.Errorf("duplicate edition identifier %q", id)
			}
			usedIDs[id] = true
			item.id = id
		}
		if item.extracted {
			cand := candidate{
				name:          item.name,
				source:        item.source,
				pub:           item.epubPub,
				titleFallback: item.titleFallback,
				warnings:      item.warnings,
			}
			item.pub = libraryPublication(cand, item.id)
			if item.identityPrev != nil {
				item.pub.Added = item.identityPrev.pub.Added
				item.pub.Updated = item.identityPrev.pub.Updated
			}
		}
		if item.identityPrev != nil {
			item.catalogSame = item.digest == item.identityPrev.source.digest &&
				item.name == item.identityPrev.pub.Filename &&
				publicationMetadataEqual(item.pub, item.identityPrev.pub)
		}
	}

	catalogChanged := prev == nil
	if prev != nil {
		finalByID := make(map[string]*scanItem, len(items))
		for _, item := range items {
			finalByID[item.id] = item
		}
		if len(items) != len(prev.editions) {
			catalogChanged = true
		}
		if !catalogChanged {
			for i := range prev.editions {
				pe := &prev.editions[i]
				item := finalByID[pe.pub.ID]
				if item == nil || !item.catalogSame || item.identityPrev == nil || item.identityPrev.pub.ID != pe.pub.ID {
					catalogChanged = true
					break
				}
			}
		}
		if !catalogChanged {
			for _, item := range items {
				if item.identityPrev == nil || item.identityPrev.pub.ID != item.id || !item.catalogSame {
					catalogChanged = true
					break
				}
			}
		}
	}

	rawNow := l.config.now().UTC()
	var catalogUpdated time.Time
	switch {
	case prev == nil:
		catalogUpdated = nextChangeTime(time.Time{}, rawNow)
	case catalogChanged:
		catalogUpdated = nextChangeTime(prev.catalogUpdated, rawNow)
	default:
		catalogUpdated = prev.catalogUpdated
	}
	for _, item := range items {
		if item.reused || item.preserved {
			if item.pub.Added.IsZero() {
				item.pub.Added = catalogUpdated
			}
			if item.pub.Updated.IsZero() {
				item.pub.Updated = catalogUpdated
			}
			continue
		}
		if item.catalogSame && item.identityPrev != nil {
			item.pub.Added = item.identityPrev.pub.Added
			item.pub.Updated = item.identityPrev.pub.Updated
			continue
		}
		if item.identityPrev != nil {
			item.pub.Added = item.identityPrev.pub.Added
			if item.pub.Added.IsZero() {
				item.pub.Added = catalogUpdated
			}
		} else {
			item.pub.Added = catalogUpdated
		}
		item.pub.Updated = catalogUpdated
	}

	needsCommit := prev == nil || catalogChanged || !sameRootIdentity(prev.rootIdentity, rootID)
	if !needsCommit {
		prevByID := make(map[string]*cachedEdition, len(prev.editions))
		for i := range prev.editions {
			prevByID[prev.editions[i].pub.ID] = &prev.editions[i]
		}
		if len(items) != len(prev.editions) {
			needsCommit = true
		} else {
			for _, item := range items {
				pe := prevByID[item.id]
				if pe == nil || !sourceFingerprintEqual(pe.source, item.source) || pe.pub.Stale != item.pub.Stale {
					needsCommit = true
					break
				}
			}
		}
	}

	entries := make([]entry, len(items))
	for i, item := range items {
		entries[i] = entry{pub: item.pub, source: item.source}
	}
	sortEntries(entries)
	if err := validateUniqueIDs(entries); err != nil {
		return nil, time.Time{}, 0, err
	}

	generation := int64(0)
	if prev != nil {
		generation = prev.number
	}
	if needsCommit {
		newGen, err := l.cache.commitGeneration(generationData{
			catalogUpdated: catalogUpdated,
			committed:      rawNow,
			rootIdentity:   rootID,
			entries:        entries,
		})
		if err != nil {
			return nil, time.Time{}, 0, err
		}
		generation = newGen
	}
	return entries, catalogUpdated, generation, nil
}

func nextChangeTime(prev, now time.Time) time.Time {
	if now.IsZero() {
		now = time.Unix(0, 0).UTC()
	}
	if prev.IsZero() {
		return now
	}
	if !now.After(prev) {
		return prev.Add(time.Nanosecond)
	}
	return now
}

func preservedItem(pe *cachedEdition) *scanItem {
	item := &scanItem{
		name:         pe.pub.Filename,
		source:       pe.source,
		digest:       pe.source.digest,
		primary:      pe.pub.PrimaryIdentifier,
		pub:          clonePublication(pe.pub),
		preserved:    true,
		reused:       true,
		sameNamePrev: pe,
		identityPrev: pe,
	}
	item.pub.Stale = true
	return item
}

func (l *Library) addPreservedWarnings(name string, item *scanItem) {
	for _, warning := range item.pub.Warnings {
		l.addWarning(name, warning)
	}
}

func (l *Library) newEditionID(digest [32]byte, name string, used, avoid map[string]bool) (string, error) {
	if l.config.newEditionID != nil {
		return l.config.newEditionID(digest, name, used), nil
	}
	blocked := func(id string) bool { return used[id] || avoid[id] }
	base := editionPrefix + hex.EncodeToString(digest[:16])
	if !blocked(base) {
		return base, nil
	}
	nameSum := sha256.Sum256([]byte(name))
	id := base + "-" + hex.EncodeToString(nameSum[:8])
	if !blocked(id) {
		return id, nil
	}
	id = base + "-" + hex.EncodeToString(nameSum[:])
	if !blocked(id) {
		return id, nil
	}
	return "", fmt.Errorf("could not derive unique edition identifier for %q", name)
}

func sortEntries(entries []entry) {
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].pub.TitleSort != entries[j].pub.TitleSort {
			return entries[i].pub.TitleSort < entries[j].pub.TitleSort
		}
		return entries[i].pub.ID < entries[j].pub.ID
	})
}

func validateUniqueIDs(entries []entry) error {
	seen := make(map[string]bool, len(entries))
	for i := range entries {
		id := entries[i].pub.ID
		if id == "" {
			return errors.New("empty edition identifier")
		}
		if seen[id] {
			return fmt.Errorf("duplicate edition identifier %q", id)
		}
		seen[id] = true
	}
	return nil
}

func sameRootIdentity(a, b fileIdentityValue) bool {
	switch {
	case a.Known && b.Known:
		return a.Device == b.Device && a.Inode == b.Inode
	case a.Known != b.Known:
		return false
	default:
		return true
	}
}

func sourceFingerprintEqual(a, b sourceRef) bool {
	return a.name == b.name &&
		a.identity == b.identity &&
		a.size == b.size &&
		a.modTime.Equal(b.modTime) &&
		a.changeTime.Equal(b.changeTime) &&
		a.changeKnown == b.changeKnown &&
		a.digest == b.digest
}

func fingerprintMatches(cached, current sourceRef) bool {
	if cached.name != current.name ||
		cached.size != current.size ||
		!cached.modTime.Equal(current.modTime) {
		return false
	}
	if cached.identity.Known || current.identity.Known {
		if !cached.identity.Known || !current.identity.Known || cached.identity != current.identity {
			return false
		}
	}
	if cached.changeKnown || current.changeKnown {
		if !cached.changeKnown || !current.changeKnown || !cached.changeTime.Equal(current.changeTime) {
			return false
		}
	}
	return true
}

func statCandidate(root *os.Root, name string) (sourceRef, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return sourceRef{}, err
	}
	if !info.Mode().IsRegular() {
		return sourceRef{}, errSkipped
	}
	changeTime, changeKnown := fileChangeTime(info)
	return sourceRef{
		name:        name,
		identity:    fileIdentity(info),
		size:        info.Size(),
		modTime:     info.ModTime(),
		changeTime:  changeTime,
		changeKnown: changeKnown,
	}, nil
}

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

func libraryPublication(c candidate, id string) Publication {
	pub := Publication{
		ID:                     id,
		Title:                  c.pub.Title,
		Creators:               append([]string(nil), c.pub.Creators...),
		Modified:               c.source.modTime,
		Filename:               c.name,
		Size:                   c.source.size,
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
	return inspectCandidateWithHook(root, name, nil)
}

func inspectCandidateWithHook(root *os.Root, name string, onOpen func()) (candidate, []string, error) {
	lstat, err := root.Lstat(name)
	if err != nil {
		return candidate{}, nil, err
	}
	if !lstat.Mode().IsRegular() {
		return candidate{}, nil, errSkipped
	}
	if onOpen != nil {
		onOpen()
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
	src := sourceRef{
		name:        name,
		identity:    fileIdentity(info),
		size:        size,
		modTime:     info.ModTime(),
		changeTime:  changeTime,
		changeKnown: changeKnown,
		digest:      digest,
	}
	return candidate{
		name:          name,
		source:        src,
		pub:           pub,
		titleFallback: titleFallback,
	}, warnings, nil
}
