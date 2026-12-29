package library

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/travisennis/colophon/internal/epub"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	cacheSchemaVersion = 2
	extractorVersion   = 7
)

var errNoGeneration = errors.New("cache has no committed generation")

type cacheStore struct {
	db   *sql.DB
	path string
}

type cachedGeneration struct {
	legacyBatch    time.Time // one-time recovery of pre-file-date caches
	number         int64
	catalogUpdated time.Time
	committed      time.Time
	rootIdentity   fileIdentityValue
	editions       []cachedEdition
	byName         map[string]*cachedEdition
}

type cachedEdition struct {
	pub    Publication
	source sourceRef
}

type generationData struct {
	catalogUpdated time.Time
	committed      time.Time
	rootIdentity   fileIdentityValue
	entries        []entry
}

var schemaStatements = []string{
	`CREATE TABLE cache_meta (
		meta_key TEXT PRIMARY KEY,
		meta_value TEXT NOT NULL
	) WITHOUT ROWID`,
	`CREATE TABLE generations (
		generation INTEGER PRIMARY KEY AUTOINCREMENT,
		catalog_updated_sec INTEGER NOT NULL,
		catalog_updated_nsec INTEGER NOT NULL,
		committed_sec INTEGER NOT NULL,
		committed_nsec INTEGER NOT NULL,
		schema_version INTEGER NOT NULL,
		extractor_version INTEGER NOT NULL,
		root_device INTEGER NOT NULL,
		root_inode INTEGER NOT NULL,
		root_identity_known INTEGER NOT NULL,
		edition_count INTEGER NOT NULL
	)`,
	`CREATE TABLE catalog_state (
		singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
		generation INTEGER NOT NULL REFERENCES generations(generation) ON DELETE RESTRICT
	)`,
	`CREATE TABLE editions (
		generation INTEGER NOT NULL REFERENCES generations(generation) ON DELETE CASCADE,
		edition_id TEXT NOT NULL,
		filename TEXT NOT NULL,
		title TEXT NOT NULL,
		title_sort TEXT NOT NULL,
		title_fallback INTEGER NOT NULL,
		size INTEGER NOT NULL,
		media_type TEXT NOT NULL,
		modified_sec INTEGER NOT NULL,
		modified_nsec INTEGER NOT NULL,
		added_sec INTEGER NOT NULL,
		added_nsec INTEGER NOT NULL,
		updated_sec INTEGER NOT NULL,
		updated_nsec INTEGER NOT NULL,
		stale INTEGER NOT NULL,
		package_version TEXT NOT NULL,
		package_modified TEXT NOT NULL,

		has_package_modified_time INTEGER NOT NULL,
		primary_identifier TEXT NOT NULL,
		publisher TEXT NOT NULL,
		language TEXT NOT NULL,
		description TEXT NOT NULL,
		search_filename TEXT NOT NULL,
		search_text TEXT NOT NULL,
		ord INTEGER NOT NULL,
		PRIMARY KEY (generation, edition_id),
		UNIQUE (generation, filename)
	)`,
	`CREATE INDEX editions_ord ON editions(generation, ord)`,
	`CREATE TABLE sources (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		filename TEXT NOT NULL,
		device INTEGER NOT NULL,
		inode INTEGER NOT NULL,
		identity_known INTEGER NOT NULL,
		size INTEGER NOT NULL,
		modified_sec INTEGER NOT NULL,
		modified_nsec INTEGER NOT NULL,
		change_sec INTEGER NOT NULL,
		change_nsec INTEGER NOT NULL,
		change_known INTEGER NOT NULL,
		digest BLOB NOT NULL,
		PRIMARY KEY (generation, filename),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE INDEX sources_edition ON sources(generation, edition_id)`,
	`CREATE TABLE titles (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		title_id TEXT NOT NULL,
		text_value TEXT NOT NULL,
		title_type TEXT NOT NULL,
		language TEXT NOT NULL,
		file_as TEXT NOT NULL,
		display_seq INTEGER NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE title_alternate_scripts (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		title_ord INTEGER NOT NULL,
		ord INTEGER NOT NULL,
		text_value TEXT NOT NULL,
		language TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, title_ord, ord),
		FOREIGN KEY (generation, edition_id, title_ord) REFERENCES titles(generation, edition_id, ord) ON DELETE CASCADE
	)`,
	`CREATE TABLE people (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		person_id TEXT NOT NULL,
		kind TEXT NOT NULL,
		name TEXT NOT NULL,
		role TEXT NOT NULL,
		role_scheme TEXT NOT NULL,
		file_as TEXT NOT NULL,
		language TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE person_alternate_names (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		person_ord INTEGER NOT NULL,
		ord INTEGER NOT NULL,
		text_value TEXT NOT NULL,
		language TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, person_ord, ord),
		FOREIGN KEY (generation, edition_id, person_ord) REFERENCES people(generation, edition_id, ord) ON DELETE CASCADE
	)`,
	`CREATE TABLE dates (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		date_id TEXT NOT NULL,
		original_text TEXT NOT NULL,
		year INTEGER NOT NULL,
		month INTEGER NOT NULL,
		day INTEGER NOT NULL,
		precision INTEGER NOT NULL,
		event TEXT NOT NULL,

		has_instant INTEGER NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE publication_dates (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		date_id TEXT NOT NULL,
		original_text TEXT NOT NULL,
		year INTEGER NOT NULL,
		month INTEGER NOT NULL,
		day INTEGER NOT NULL,
		precision INTEGER NOT NULL,
		event TEXT NOT NULL,

		has_instant INTEGER NOT NULL,
		PRIMARY KEY (generation, edition_id),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE identifiers (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		identifier_id TEXT NOT NULL,
		value TEXT NOT NULL,
		scheme TEXT NOT NULL,
		scheme_system TEXT NOT NULL,
		is_primary INTEGER NOT NULL,
		is_work INTEGER NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE series (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		series_id TEXT NOT NULL,
		name TEXT NOT NULL,
		series_type TEXT NOT NULL,
		position_raw TEXT NOT NULL,
		position REAL NOT NULL,
		has_position INTEGER NOT NULL,
		source TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE covers (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		cover_id TEXT NOT NULL,
		path TEXT NOT NULL,
		href TEXT NOT NULL,
		media_type TEXT NOT NULL,
		source TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE creators (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE contributors (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE work_references (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE publishers (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE languages (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE rights (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE subjects (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE descriptions (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE warnings (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		ord INTEGER NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE TABLE search_lists (
		generation INTEGER NOT NULL,
		edition_id TEXT NOT NULL,
		field TEXT NOT NULL,
		ord INTEGER NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (generation, edition_id, field, ord),
		FOREIGN KEY (generation, edition_id) REFERENCES editions(generation, edition_id) ON DELETE CASCADE
	)`,
	`CREATE INDEX search_lists_value ON search_lists(generation, field, value)`,
	`CREATE INDEX subjects_value ON subjects(generation, value)`,
}

// managedCacheTables lists every table required by the cache schema.
var managedCacheTables = []string{
	"cache_meta",
	"generations",
	"catalog_state",
	"editions",
	"sources",
	"titles",
	"title_alternate_scripts",
	"people",
	"person_alternate_names",
	"dates",
	"publication_dates",
	"identifiers",
	"series",
	"covers",
	"creators",
	"contributors",
	"work_references",
	"publishers",
	"languages",
	"rights",
	"subjects",
	"descriptions",
	"warnings",
	"search_lists",
}

// Only confirmed corruption or incompatible metadata warrants discarding
// a generation. Leave the cache alone on I/O errors and lock contention.
func canRebuildCache(err error) bool {
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		switch sqliteErr.Code() & 0xff {
		case sqlite3.SQLITE_CORRUPT, sqlite3.SQLITE_NOTADB:
			return true
		}
		return false
	}
	return errors.Is(err, errInvalidCache) || errors.Is(err, sql.ErrNoRows)
}

var errInvalidCache = errors.New("invalid cache")

func invalidCache(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errInvalidCache, fmt.Sprintf(format, args...))
}

func openCacheStore(cacheDir string) (*cacheStore, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt == 1 {
			if err := clearManagedCache(cacheDir); err != nil {
				return nil, err
			}
		}
		s, err := openCacheStoreOnce(cacheDir)
		if err == nil {
			return s, nil
		}
		if !canRebuildCache(err) {
			return nil, err
		}
		lastErr = err
	}
	return nil, lastErr
}

func openCacheStoreOnce(cacheDir string) (*cacheStore, error) {
	dbPath := filepath.Join(cacheDir, cacheDatabaseName)
	if err := ensurePrivateFile(dbPath, 0600); err != nil {
		return nil, err
	}
	// Escape URI punctuation so the driver opens exactly the file we checked.
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(dbPath)}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &cacheStore{db: db, path: dbPath}
	if err := s.configure(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.ensureSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func ensurePrivateFile(path string, perm os.FileMode) error {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("cache file %q is not a regular file", filepath.Base(path))
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, perm)
	if err != nil {
		return err
	}
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (s *cacheStore) configure() error {
	for _, pragma := range []string{
		"PRAGMA foreign_keys = ON",
		"PRAGMA busy_timeout = 5000",
		"PRAGMA synchronous = FULL",
	} {
		if _, err := s.db.Exec(pragma); err != nil {
			return err
		}
	}
	var mode string
	if err := s.db.QueryRow("PRAGMA journal_mode = DELETE").Scan(&mode); err != nil {
		return err
	}
	return nil
}

func (s *cacheStore) ensureSchema() error {
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	tables, err := s.cacheTables()
	if err != nil {
		return err
	}
	if len(tables) == 0 {
		if version != 0 {
			return invalidCache("cache declares schema version %d without tables", version)
		}
		return s.createSchema()
	}
	if version != cacheSchemaVersion {
		return invalidCache("cache schema version %d, want %d", version, cacheSchemaVersion)
	}
	for _, table := range managedCacheTables {
		if !tables[table] {
			return invalidCache("cache is missing managed table %q", table)
		}
	}
	var schemaValue, extractorValue string
	if err := s.db.QueryRow("SELECT meta_value FROM cache_meta WHERE meta_key = 'schema_version'").Scan(&schemaValue); err != nil {
		return err
	}
	if err := s.db.QueryRow("SELECT meta_value FROM cache_meta WHERE meta_key = 'extractor_version'").Scan(&extractorValue); err != nil {
		return err
	}
	if schemaValue != fmt.Sprint(cacheSchemaVersion) {
		return invalidCache("cache metadata schema version %q", schemaValue)
	}
	if extractorValue != fmt.Sprint(extractorVersion) {
		return invalidCache("cache extractor version %q, want %d", extractorValue, extractorVersion)
	}
	return nil
}

func (s *cacheStore) cacheTables() (map[string]bool, error) {
	rows, err := s.db.Query("SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	tables := make(map[string]bool, len(managedCacheTables))
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return tables, nil
}

func (s *cacheStore) createSchema() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, statement := range schemaStatements {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO cache_meta (meta_key, meta_value) VALUES ('schema_version', ?), ('extractor_version', ?)`,
		fmt.Sprint(cacheSchemaVersion), fmt.Sprint(extractorVersion)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	_, err = s.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", cacheSchemaVersion))
	return err
}

func (s *cacheStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func timeToSecNsec(t time.Time) (int64, int64) {
	return t.Unix(), int64(t.Nanosecond())
}

func secNsecToTime(sec, nsec int64) time.Time {
	return time.Unix(sec, nsec).UTC()
}

const (
	overlayStateMetaKey = "overlay_state"
	overlayStateVersion = 1
)

type overlayStateRecord struct {
	Version            int                          `json:"version"`
	Generation         int64                        `json:"generation"`
	Digest             string                       `json:"digest"`
	CatalogUpdatedSec  int64                        `json:"catalog_updated_sec"`
	CatalogUpdatedNSec int64                        `json:"catalog_updated_nsec"`
	Books              map[string]overlayBookRecord `json:"books,omitempty"`
}

type overlayBookRecord struct {
	Digest      string `json:"digest"`
	UpdatedSec  int64  `json:"updated_sec"`
	UpdatedNSec int64  `json:"updated_nsec"`
}

func decodeOverlayDigest(value string) ([32]byte, bool) {
	var digest [32]byte
	b, err := hex.DecodeString(value)
	if err != nil || len(b) != len(digest) {
		return digest, false
	}
	copy(digest[:], b)
	return digest, true
}

func (s *cacheStore) loadOverlayState() (*overlayState, error) {
	var value string
	err := s.db.QueryRow(`SELECT meta_value FROM cache_meta WHERE meta_key = ?`, overlayStateMetaKey).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var record overlayStateRecord
	if err := json.Unmarshal([]byte(value), &record); err != nil || record.Version != overlayStateVersion || record.Generation <= 0 {
		return nil, nil
	}
	digest, ok := decodeOverlayDigest(record.Digest)
	if !ok {
		return nil, nil
	}
	state := &overlayState{
		Generation:     record.Generation,
		Digest:         digest,
		CatalogUpdated: secNsecToTime(record.CatalogUpdatedSec, record.CatalogUpdatedNSec),
	}
	if len(record.Books) != 0 {
		state.Books = make(map[string]overlayBookState, len(record.Books))
		for id, book := range record.Books {
			bookDigest, ok := decodeOverlayDigest(book.Digest)
			if !ok {
				return nil, nil
			}
			state.Books[id] = overlayBookState{Digest: bookDigest, Updated: secNsecToTime(book.UpdatedSec, book.UpdatedNSec)}
		}
	}
	return state, nil
}

func (s *cacheStore) saveOverlayState(state *overlayState) error {
	if state == nil {
		return nil
	}
	record := overlayStateRecord{
		Version:            overlayStateVersion,
		Generation:         state.Generation,
		Digest:             hex.EncodeToString(state.Digest[:]),
		CatalogUpdatedSec:  state.CatalogUpdated.Unix(),
		CatalogUpdatedNSec: int64(state.CatalogUpdated.Nanosecond()),
	}
	if len(state.Books) != 0 {
		record.Books = make(map[string]overlayBookRecord, len(state.Books))
		for id, book := range state.Books {
			record.Books[id] = overlayBookRecord{
				Digest:      hex.EncodeToString(book.Digest[:]),
				UpdatedSec:  book.Updated.Unix(),
				UpdatedNSec: int64(book.Updated.Nanosecond()),
			}
		}
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO cache_meta (meta_key, meta_value) VALUES (?, ?)
		ON CONFLICT(meta_key) DO UPDATE SET meta_value = excluded.meta_value`, overlayStateMetaKey, string(data))
	return err
}

func (s *cacheStore) loadCurrent() (*cachedGeneration, error) {
	var generation int64
	err := s.db.QueryRow(`SELECT generation FROM catalog_state WHERE singleton = 1`).Scan(&generation)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errNoGeneration
	}
	if err != nil {
		return nil, err
	}
	var updatedSec, updatedNsec, committedSec, committedNsec int64
	var schemaVersion, extractor, rootDev, rootIno, rootKnown, editionCount int64
	err = s.db.QueryRow(`SELECT catalog_updated_sec, catalog_updated_nsec, committed_sec, committed_nsec, schema_version, extractor_version,
		root_device, root_inode, root_identity_known, edition_count
		FROM generations WHERE generation = ?`, generation).Scan(
		&updatedSec, &updatedNsec, &committedSec, &committedNsec, &schemaVersion, &extractor,
		&rootDev, &rootIno, &rootKnown, &editionCount)
	if err != nil {
		return nil, err
	}
	if schemaVersion != cacheSchemaVersion || extractor != extractorVersion {
		return nil, invalidCache("cached generation version mismatch")
	}

	pubs, err := s.loadEditions(generation)
	if err != nil {
		return nil, err
	}
	if int64(len(pubs)) != editionCount {
		return nil, invalidCache("cached edition count mismatch")
	}
	pubByID := make(map[string]*Publication, len(pubs))
	for i := range pubs {
		if _, exists := pubByID[pubs[i].ID]; exists {
			return nil, invalidCache("duplicate cached edition identifier %q", pubs[i].ID)
		}
		pubByID[pubs[i].ID] = &pubs[i]
	}
	sourceByID, err := s.loadSources(generation, pubByID)
	if err != nil {
		return nil, err
	}
	if err := s.loadTitles(generation, pubByID); err != nil {
		return nil, err
	}
	if err := s.loadPeople(generation, pubByID); err != nil {
		return nil, err
	}
	if err := s.loadDates(generation, pubByID); err != nil {
		return nil, err
	}
	if err := s.loadIdentifiers(generation, pubByID); err != nil {
		return nil, err
	}
	if err := s.loadSeries(generation, pubByID); err != nil {
		return nil, err
	}
	if err := s.loadCovers(generation, pubByID); err != nil {
		return nil, err
	}
	if err := s.loadStringLists(generation, pubByID); err != nil {
		return nil, err
	}
	if err := s.loadSearchLists(generation, pubByID); err != nil {
		return nil, err
	}

	gen := &cachedGeneration{
		number:         generation,
		catalogUpdated: secNsecToTime(updatedSec, updatedNsec),
		committed:      secNsecToTime(committedSec, committedNsec),
		rootIdentity: fileIdentityValue{
			Device: uint64(rootDev),
			Inode:  uint64(rootIno),
			Known:  rootKnown != 0,
		},
		editions: make([]cachedEdition, len(pubs)),
		byName:   make(map[string]*cachedEdition, len(pubs)),
	}
	// Older builds gave every edition in the initial import one Added time.
	// Keep the schema compatible so upgrading never discards edition history.
	var seeded bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM cache_meta WHERE meta_key = 'file_date_seeded')").Scan(&seeded); err != nil {
		return nil, err
	}
	if !seeded {
		gen.legacyBatch = initialBatch(generation, gen.catalogUpdated, pubs)
	}
	for i := range pubs {
		src, ok := sourceByID[pubs[i].ID]
		if !ok {
			return nil, invalidCache("cached edition %q has no source fingerprint", pubs[i].ID)
		}
		if src.name != pubs[i].Filename {
			return nil, invalidCache("cached source name mismatch for %q", pubs[i].ID)
		}
		gen.editions[i] = cachedEdition{pub: pubs[i], source: src}
	}
	for i := range gen.editions {
		ed := &gen.editions[i]
		gen.byName[ed.pub.Filename] = ed
	}
	return gen, nil
}

func (s *cacheStore) loadEditions(generation int64) ([]Publication, error) {
	rows, err := s.db.Query(`SELECT edition_id, filename, title, title_sort, title_fallback,
		size, media_type, modified_sec, modified_nsec, added_sec, added_nsec, updated_sec, updated_nsec, stale,
		package_version, package_modified, has_package_modified_time,
		primary_identifier, publisher, language, description, search_filename, search_text
		FROM editions WHERE generation = ? ORDER BY ord, edition_id`, generation)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var pubs []Publication
	for rows.Next() {
		var (
			p                         Publication
			titleFallback             int
			modifiedSec, modifiedNsec int64
			addedSec, addedNsec       int64
			updatedSec, updatedNsec   int64
			stale                     int

			hasPkgModifiedTime int
		)
		if err := rows.Scan(
			&p.ID, &p.Filename, &p.Title, &p.TitleSort, &titleFallback,
			&p.Size, &p.MediaType, &modifiedSec, &modifiedNsec, &addedSec, &addedNsec, &updatedSec, &updatedNsec, &stale,
			&p.PackageVersion, &p.PackageModified, &hasPkgModifiedTime,
			&p.PrimaryIdentifier, &p.Publisher, &p.Language, &p.Description, &p.Search.Filename, &p.Search.Text,
		); err != nil {
			return nil, err
		}
		p.TitleFallback = titleFallback != 0
		p.Modified = secNsecToTime(modifiedSec, modifiedNsec)
		p.Added = secNsecToTime(addedSec, addedNsec)
		p.Updated = secNsecToTime(updatedSec, updatedNsec)
		p.Stale = stale != 0
		p.HasPackageModifiedTime = hasPkgModifiedTime != 0
		if p.HasPackageModifiedTime {
			p.PackageModifiedTime, err = time.Parse(time.RFC3339Nano, p.PackageModified)
			if err != nil {
				return nil, invalidCache("cached package modification time: %v", err)
			}
		}
		pubs = append(pubs, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return pubs, nil
}

func (s *cacheStore) loadSources(generation int64, pubByID map[string]*Publication) (map[string]sourceRef, error) {
	rows, err := s.db.Query(`SELECT edition_id, filename, device, inode, identity_known,
		size, modified_sec, modified_nsec, change_sec, change_nsec, change_known, digest
		FROM sources WHERE generation = ? ORDER BY filename`, generation)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]sourceRef, len(pubByID))
	for rows.Next() {
		var (
			editionID, filename          string
			device, inode, identityKnown int64
			size                         int64
			modifiedSec, modifiedNsec    int64
			changeSec, changeNsec        int64
			changeKnown                  int
			digest                       []byte
		)
		if err := rows.Scan(&editionID, &filename, &device, &inode, &identityKnown,
			&size, &modifiedSec, &modifiedNsec, &changeSec, &changeNsec, &changeKnown, &digest); err != nil {
			return nil, err
		}
		pub, ok := pubByID[editionID]
		if !ok {
			return nil, invalidCache("cached source references unknown edition %q", editionID)
		}
		if filename != pub.Filename {
			return nil, invalidCache("cached source filename mismatch for %q", editionID)
		}
		if len(digest) != 32 {
			return nil, invalidCache("cached source digest has invalid length")
		}
		var d [32]byte
		copy(d[:], digest)
		if _, exists := out[editionID]; exists {
			return nil, invalidCache("duplicate cached source for %q", editionID)
		}
		out[editionID] = sourceRef{
			name:        filename,
			identity:    fileIdentityValue{Device: uint64(device), Inode: uint64(inode), Known: identityKnown != 0},
			size:        size,
			modTime:     secNsecToTime(modifiedSec, modifiedNsec),
			changeTime:  secNsecToTime(changeSec, changeNsec),
			changeKnown: changeKnown != 0,
			digest:      d,
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) != len(pubByID) {
		return nil, invalidCache("cached source count mismatch")
	}
	return out, nil
}

func (s *cacheStore) loadTitles(generation int64, pubByID map[string]*Publication) error {
	rows, err := s.db.Query(`SELECT edition_id, ord, title_id, text_value, title_type, language, file_as, display_seq
		FROM titles WHERE generation = ? ORDER BY edition_id, ord`, generation)
	if err != nil {
		return err
	}
	titleIndex := make(map[string]map[int]int)
	for rows.Next() {
		var editionID, titleID, text, titleType, language, fileAs string
		var ord, displaySeq int
		if err := rows.Scan(&editionID, &ord, &titleID, &text, &titleType, &language, &fileAs, &displaySeq); err != nil {
			_ = rows.Close()
			return err
		}
		pub, ok := pubByID[editionID]
		if !ok {
			_ = rows.Close()
			return invalidCache("cached title references unknown edition %q", editionID)
		}
		idx := len(pub.Titles)
		if idx != ord {
			_ = rows.Close()
			return invalidCache("cached title order is invalid")
		}
		pub.Titles = append(pub.Titles, epub.Title{
			ID: titleID, Text: text, Type: titleType, Language: language,
			FileAs: fileAs, DisplaySeq: displaySeq,
		})
		byOrd := titleIndex[editionID]
		if byOrd == nil {
			byOrd = make(map[int]int)
			titleIndex[editionID] = byOrd
		}
		byOrd[ord] = idx
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	altRows, err := s.db.Query(`SELECT edition_id, title_ord, ord, text_value, language
		FROM title_alternate_scripts WHERE generation = ? ORDER BY edition_id, title_ord, ord`, generation)
	if err != nil {
		return err
	}
	defer func() { _ = altRows.Close() }()
	for altRows.Next() {
		var editionID, text, language string
		var titleOrd, ord int
		if err := altRows.Scan(&editionID, &titleOrd, &ord, &text, &language); err != nil {
			return err
		}
		pub := pubByID[editionID]
		idx, ok := titleIndex[editionID][titleOrd]
		if pub == nil || !ok {
			return invalidCache("cached alternate script references unknown title for %q", editionID)
		}
		if len(pub.Titles[idx].AlternateScripts) != ord {
			return invalidCache("cached alternate title order is invalid")
		}
		pub.Titles[idx].AlternateScripts = append(pub.Titles[idx].AlternateScripts, epub.LocalizedText{
			Text: text, Language: language,
		})
	}
	return altRows.Err()
}

func (s *cacheStore) loadPeople(generation int64, pubByID map[string]*Publication) error {
	rows, err := s.db.Query(`SELECT edition_id, ord, person_id, kind, name, role, role_scheme, file_as, language
		FROM people WHERE generation = ? ORDER BY edition_id, ord`, generation)
	if err != nil {
		return err
	}
	personIndex := make(map[string]map[int]int)
	for rows.Next() {
		var editionID, personID, kind, name, role, roleScheme, fileAs, language string
		var ord int
		if err := rows.Scan(&editionID, &ord, &personID, &kind, &name, &role, &roleScheme, &fileAs, &language); err != nil {
			_ = rows.Close()
			return err
		}
		pub, ok := pubByID[editionID]
		if !ok {
			_ = rows.Close()
			return invalidCache("cached person references unknown edition %q", editionID)
		}
		idx := len(pub.People)
		if idx != ord {
			_ = rows.Close()
			return invalidCache("cached person order is invalid")
		}
		pub.People = append(pub.People, epub.Person{
			ID: personID, Kind: kind, Name: name, Role: role, RoleScheme: roleScheme,
			FileAs: fileAs, Language: language,
		})
		byOrd := personIndex[editionID]
		if byOrd == nil {
			byOrd = make(map[int]int)
			personIndex[editionID] = byOrd
		}
		byOrd[ord] = idx
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	altRows, err := s.db.Query(`SELECT edition_id, person_ord, ord, text_value, language
		FROM person_alternate_names WHERE generation = ? ORDER BY edition_id, person_ord, ord`, generation)
	if err != nil {
		return err
	}
	defer func() { _ = altRows.Close() }()
	for altRows.Next() {
		var editionID, text, language string
		var personOrd, ord int
		if err := altRows.Scan(&editionID, &personOrd, &ord, &text, &language); err != nil {
			return err
		}
		pub := pubByID[editionID]
		idx, ok := personIndex[editionID][personOrd]
		if pub == nil || !ok {
			return invalidCache("cached alternate name references unknown person for %q", editionID)
		}
		if len(pub.People[idx].AlternateNames) != ord {
			return invalidCache("cached alternate name order is invalid")
		}
		pub.People[idx].AlternateNames = append(pub.People[idx].AlternateNames, epub.LocalizedText{
			Text: text, Language: language,
		})
	}
	return altRows.Err()
}

// Parse original RFC3339 text for bibliographic timestamps. Unix nanoseconds
// cannot represent dates before 1678 or after 2262 reliably.
func (s *cacheStore) loadDates(generation int64, pubByID map[string]*Publication) error {
	rows, err := s.db.Query(`SELECT edition_id, ord, date_id, original_text, year, month, day, precision, event, has_instant
		FROM dates WHERE generation = ? ORDER BY edition_id, ord`, generation)
	if err != nil {
		return err
	}
	for rows.Next() {
		var editionID, dateID, original, event string
		var ord, year, month, day, precision, hasInstant int
		if err := rows.Scan(&editionID, &ord, &dateID, &original, &year, &month, &day, &precision, &event, &hasInstant); err != nil {
			_ = rows.Close()
			return err
		}
		pub, ok := pubByID[editionID]
		if !ok {
			_ = rows.Close()
			return invalidCache("cached date references unknown edition %q", editionID)
		}
		if len(pub.Dates) != ord {
			_ = rows.Close()
			return invalidCache("cached date order is invalid")
		}
		date := epub.Date{
			ID: dateID, Original: original, Year: year, Month: month, Day: day,
			Precision: epub.DatePrecision(precision), Event: event,
			HasInstant: hasInstant != 0,
		}
		if date.HasInstant {
			date.Instant, err = time.Parse(time.RFC3339Nano, date.Original)
			if err != nil {
				return invalidCache("cached date: %v", err)
			}
		}
		pub.Dates = append(pub.Dates, date)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	pubRows, err := s.db.Query(`SELECT edition_id, date_id, original_text, year, month, day, precision, event, has_instant
		FROM publication_dates WHERE generation = ?`, generation)
	if err != nil {
		return err
	}
	defer func() { _ = pubRows.Close() }()
	for pubRows.Next() {
		var editionID, dateID, original, event string
		var year, month, day, precision, hasInstant int
		if err := pubRows.Scan(&editionID, &dateID, &original, &year, &month, &day, &precision, &event, &hasInstant); err != nil {
			return err
		}
		pub, ok := pubByID[editionID]
		if !ok {
			return invalidCache("cached publication date references unknown edition %q", editionID)
		}
		date := &epub.Date{
			ID: dateID, Original: original, Year: year, Month: month, Day: day,
			Precision: epub.DatePrecision(precision), Event: event,
			HasInstant: hasInstant != 0,
		}
		if date.HasInstant {
			date.Instant, err = time.Parse(time.RFC3339Nano, date.Original)
			if err != nil {
				return invalidCache("cached date: %v", err)
			}
		}
		pub.PublicationDate = date
	}
	return pubRows.Err()
}

func (s *cacheStore) loadIdentifiers(generation int64, pubByID map[string]*Publication) error {
	rows, err := s.db.Query(`SELECT edition_id, ord, identifier_id, value, scheme, scheme_system, is_primary, is_work
		FROM identifiers WHERE generation = ? ORDER BY edition_id, ord`, generation)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var editionID, id, value, scheme, schemeSystem string
		var ord, isPrimary, isWork int
		if err := rows.Scan(&editionID, &ord, &id, &value, &scheme, &schemeSystem, &isPrimary, &isWork); err != nil {
			return err
		}
		pub, ok := pubByID[editionID]
		if !ok {
			return invalidCache("cached identifier references unknown edition %q", editionID)
		}
		if len(pub.Identifiers) != ord {
			return invalidCache("cached identifier order is invalid")
		}
		pub.Identifiers = append(pub.Identifiers, epub.Identifier{
			ID: id, Value: value, Scheme: scheme, SchemeSystem: schemeSystem,
			Primary: isPrimary != 0, Work: isWork != 0,
		})
	}
	return rows.Err()
}

func (s *cacheStore) loadSeries(generation int64, pubByID map[string]*Publication) error {
	rows, err := s.db.Query(`SELECT edition_id, ord, series_id, name, series_type, position_raw, position, has_position, source
		FROM series WHERE generation = ? ORDER BY edition_id, ord`, generation)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var editionID, id, name, seriesType, positionRaw, source string
		var ord, hasPosition int
		var position float64
		if err := rows.Scan(&editionID, &ord, &id, &name, &seriesType, &positionRaw, &position, &hasPosition, &source); err != nil {
			return err
		}
		pub, ok := pubByID[editionID]
		if !ok {
			return invalidCache("cached series references unknown edition %q", editionID)
		}
		if len(pub.Series) != ord {
			return invalidCache("cached series order is invalid")
		}
		pub.Series = append(pub.Series, epub.Series{
			ID: id, Name: name, Type: seriesType, PositionRaw: positionRaw,
			Position: position, HasPosition: hasPosition != 0, Source: source,
		})
	}
	return rows.Err()
}

func (s *cacheStore) loadCovers(generation int64, pubByID map[string]*Publication) error {
	rows, err := s.db.Query(`SELECT edition_id, cover_id, path, href, media_type, source
		FROM covers WHERE generation = ?`, generation)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var editionID, id, path, href, mediaType, source string
		if err := rows.Scan(&editionID, &id, &path, &href, &mediaType, &source); err != nil {
			return err
		}
		pub, ok := pubByID[editionID]
		if !ok {
			return invalidCache("cached cover references unknown edition %q", editionID)
		}
		if pub.Cover != nil {
			return invalidCache("cached edition has duplicate covers")
		}
		pub.Cover = &epub.Cover{ID: id, Path: path, Href: href, MediaType: mediaType, Source: source}
	}
	return rows.Err()
}

func (s *cacheStore) loadStringLists(generation int64, pubByID map[string]*Publication) error {
	assigners := []struct {
		table string
		set   func(*Publication, string)
	}{
		{"creators", func(p *Publication, v string) { p.Creators = append(p.Creators, v) }},
		{"contributors", func(p *Publication, v string) { p.Contributors = append(p.Contributors, v) }},
		{"work_references", func(p *Publication, v string) { p.WorkReferences = append(p.WorkReferences, v) }},
		{"publishers", func(p *Publication, v string) { p.Publishers = append(p.Publishers, v) }},
		{"languages", func(p *Publication, v string) { p.Languages = append(p.Languages, v) }},
		{"rights", func(p *Publication, v string) { p.Rights = append(p.Rights, v) }},
		{"subjects", func(p *Publication, v string) { p.Subjects = append(p.Subjects, v) }},
		{"descriptions", func(p *Publication, v string) { p.Descriptions = append(p.Descriptions, v) }},
		{"warnings", func(p *Publication, v string) { p.Warnings = append(p.Warnings, v) }},
	}
	for _, assigner := range assigners {
		query := fmt.Sprintf("SELECT edition_id, ord, value FROM %s WHERE generation = ? ORDER BY edition_id, ord", assigner.table)
		rows, err := s.db.Query(query, generation)
		if err != nil {
			return err
		}
		for rows.Next() {
			var editionID, value string
			var ord int
			if err := rows.Scan(&editionID, &ord, &value); err != nil {
				_ = rows.Close()
				return err
			}
			pub, ok := pubByID[editionID]
			if !ok {
				_ = rows.Close()
				return invalidCache("cached %s row references unknown edition %q", assigner.table, editionID)
			}
			assigner.set(pub, value)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
	}
	return nil
}

func (s *cacheStore) loadSearchLists(generation int64, pubByID map[string]*Publication) error {
	rows, err := s.db.Query(`SELECT edition_id, field, ord, value FROM search_lists
		WHERE generation = ? ORDER BY edition_id, field, ord`, generation)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var editionID, field, value string
		var ord int
		if err := rows.Scan(&editionID, &field, &ord, &value); err != nil {
			return err
		}
		pub, ok := pubByID[editionID]
		if !ok {
			return invalidCache("cached search term references unknown edition %q", editionID)
		}
		switch field {
		case "titles":
			pub.Search.Titles = append(pub.Search.Titles, value)
		case "people":
			pub.Search.People = append(pub.Search.People, value)
		case "series":
			pub.Search.Series = append(pub.Search.Series, value)
		case "identifiers":
			pub.Search.Identifiers = append(pub.Search.Identifiers, value)
		case "subjects":
			pub.Search.Subjects = append(pub.Search.Subjects, value)
		default:
			return invalidCache("cached search field %q is unknown", field)
		}
	}
	return rows.Err()
}

func (s *cacheStore) commitGeneration(data generationData) (int64, error) {
	return s.commitContext(context.Background(), data)
}

func (s *cacheStore) commitContext(ctx context.Context, data generationData) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	catalogUpdatedSec, catalogUpdatedNsec := timeToSecNsec(data.catalogUpdated)
	committedSec, committedNsec := timeToSecNsec(data.committed)
	result, err := tx.Exec(`INSERT INTO generations
		(catalog_updated_sec, catalog_updated_nsec, committed_sec, committed_nsec, schema_version, extractor_version,
		 root_device, root_inode, root_identity_known, edition_count)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		catalogUpdatedSec, catalogUpdatedNsec, committedSec, committedNsec, cacheSchemaVersion, extractorVersion,
		int64(data.rootIdentity.Device), int64(data.rootIdentity.Inode), boolToInt(data.rootIdentity.Known), len(data.entries))
	if err != nil {
		return 0, err
	}
	generation, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	for ord := range data.entries {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if err := insertEdition(tx, generation, ord, &data.entries[ord]); err != nil {
			return 0, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO catalog_state (singleton, generation) VALUES (1, ?)
		ON CONFLICT(singleton) DO UPDATE SET generation = excluded.generation`, generation); err != nil {
		return 0, err
	}
	// Commit the marker alongside the first seeded or recovered generation.
	if _, err := tx.Exec("INSERT OR IGNORE INTO cache_meta (meta_key, meta_value) VALUES ('file_date_seeded', '1')"); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM generations WHERE generation <> ?`, generation); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return generation, nil
}

func insertEdition(tx *sql.Tx, generation int64, ord int, e *entry) error {
	pub := &e.pub
	src := &e.source
	modifiedSec, modifiedNsec := timeToSecNsec(pub.Modified)
	addedSec, addedNsec := timeToSecNsec(pub.Added)
	updatedSec, updatedNsec := timeToSecNsec(pub.Updated)
	if _, err := tx.Exec(`INSERT INTO editions
		(generation, edition_id, filename, title, title_sort, title_fallback, size, media_type,
		 modified_sec, modified_nsec, added_sec, added_nsec, updated_sec, updated_nsec, stale, package_version, package_modified,
		 has_package_modified_time, primary_identifier, publisher,
		 language, description, search_filename, search_text, ord)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		generation, pub.ID, pub.Filename, pub.Title, pub.TitleSort, boolToInt(pub.TitleFallback),
		pub.Size, pub.MediaType, modifiedSec, modifiedNsec, addedSec, addedNsec, updatedSec, updatedNsec,
		boolToInt(pub.Stale), pub.PackageVersion, pub.PackageModified,
		boolToInt(pub.HasPackageModifiedTime),
		pub.PrimaryIdentifier, pub.Publisher, pub.Language, pub.Description,
		pub.Search.Filename, pub.Search.Text, ord); err != nil {
		return err
	}
	identityKnown := src.identity.Known
	modifiedSec, modifiedNsec = timeToSecNsec(src.modTime)
	changeSec, changeNsec := timeToSecNsec(src.changeTime)
	if _, err := tx.Exec(`INSERT INTO sources
		(generation, edition_id, filename, device, inode, identity_known, size, modified_sec,
		 modified_nsec, change_sec, change_nsec, change_known, digest)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		generation, pub.ID, src.name, int64(src.identity.Device), int64(src.identity.Inode),
		boolToInt(identityKnown), src.size, modifiedSec, modifiedNsec, changeSec, changeNsec,
		boolToInt(src.changeKnown), src.digest[:]); err != nil {
		return err
	}
	for i, title := range pub.Titles {
		if _, err := tx.Exec(`INSERT INTO titles
			(generation, edition_id, ord, title_id, text_value, title_type, language, file_as, display_seq)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			generation, pub.ID, i, title.ID, title.Text, title.Type, title.Language, title.FileAs, title.DisplaySeq); err != nil {
			return err
		}
		for j, alternate := range title.AlternateScripts {
			if _, err := tx.Exec(`INSERT INTO title_alternate_scripts
				(generation, edition_id, title_ord, ord, text_value, language)
				VALUES (?, ?, ?, ?, ?, ?)`,
				generation, pub.ID, i, j, alternate.Text, alternate.Language); err != nil {
				return err
			}
		}
	}
	for i, person := range pub.People {
		if _, err := tx.Exec(`INSERT INTO people
			(generation, edition_id, ord, person_id, kind, name, role, role_scheme, file_as, language)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			generation, pub.ID, i, person.ID, person.Kind, person.Name, person.Role, person.RoleScheme, person.FileAs, person.Language); err != nil {
			return err
		}
		for j, alternate := range person.AlternateNames {
			if _, err := tx.Exec(`INSERT INTO person_alternate_names
				(generation, edition_id, person_ord, ord, text_value, language)
				VALUES (?, ?, ?, ?, ?, ?)`,
				generation, pub.ID, i, j, alternate.Text, alternate.Language); err != nil {
				return err
			}
		}
	}
	for i, date := range pub.Dates {
		if _, err := tx.Exec(`INSERT INTO dates
			(generation, edition_id, ord, date_id, original_text, year, month, day, precision, event, has_instant)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			generation, pub.ID, i, date.ID, date.Original, date.Year, date.Month, date.Day,
			int(date.Precision), date.Event, boolToInt(date.HasInstant)); err != nil {
			return err
		}
	}
	if date := pub.PublicationDate; date != nil {
		if _, err := tx.Exec(`INSERT INTO publication_dates
			(generation, edition_id, date_id, original_text, year, month, day, precision, event, has_instant)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			generation, pub.ID, date.ID, date.Original, date.Year, date.Month, date.Day,
			int(date.Precision), date.Event, boolToInt(date.HasInstant)); err != nil {
			return err
		}
	}
	for i, identifier := range pub.Identifiers {
		if _, err := tx.Exec(`INSERT INTO identifiers
			(generation, edition_id, ord, identifier_id, value, scheme, scheme_system, is_primary, is_work)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			generation, pub.ID, i, identifier.ID, identifier.Value, identifier.Scheme,
			identifier.SchemeSystem, boolToInt(identifier.Primary), boolToInt(identifier.Work)); err != nil {
			return err
		}
	}
	for i, membership := range pub.Series {
		if _, err := tx.Exec(`INSERT INTO series
			(generation, edition_id, ord, series_id, name, series_type, position_raw, position, has_position, source)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			generation, pub.ID, i, membership.ID, membership.Name, membership.Type,
			membership.PositionRaw, membership.Position, boolToInt(membership.HasPosition), membership.Source); err != nil {
			return err
		}
	}
	if cover := pub.Cover; cover != nil {
		if _, err := tx.Exec(`INSERT INTO covers
			(generation, edition_id, cover_id, path, href, media_type, source)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			generation, pub.ID, cover.ID, cover.Path, cover.Href, cover.MediaType, cover.Source); err != nil {
			return err
		}
	}
	lists := []struct {
		table  string
		values []string
	}{
		{"creators", pub.Creators},
		{"contributors", pub.Contributors},
		{"work_references", pub.WorkReferences},
		{"publishers", pub.Publishers},
		{"languages", pub.Languages},
		{"rights", pub.Rights},
		{"subjects", pub.Subjects},
		{"descriptions", pub.Descriptions},
		{"warnings", pub.Warnings},
	}
	for _, list := range lists {
		statement := fmt.Sprintf("INSERT INTO %s (generation, edition_id, ord, value) VALUES (?, ?, ?, ?)", list.table)
		for i, value := range list.values {
			if _, err := tx.Exec(statement, generation, pub.ID, i, value); err != nil {
				return err
			}
		}
	}
	searchLists := []struct {
		field  string
		values []string
	}{
		{"titles", pub.Search.Titles},
		{"people", pub.Search.People},
		{"series", pub.Search.Series},
		{"identifiers", pub.Search.Identifiers},
		{"subjects", pub.Search.Subjects},
	}
	for _, list := range searchLists {
		for i, value := range list.values {
			if _, err := tx.Exec(`INSERT INTO search_lists (generation, edition_id, field, ord, value)
				VALUES (?, ?, ?, ?, ?)`, generation, pub.ID, list.field, i, value); err != nil {
				return err
			}
		}
	}
	return nil
}

// publicationMetadataEqual compares two publications for catalog semantics,
// ignoring per-edition timestamps and the volatile stale marker. Times are
// normalized to UTC so cached and freshly extracted values compare.
func publicationMetadataEqual(a, b Publication) bool {
	return reflect.DeepEqual(normalizePublication(a), normalizePublication(b))
}

func normalizePublication(p Publication) Publication {
	p.Added = time.Time{}
	p.Updated = time.Time{}
	p.Stale = false
	p.Modified = normalizeTime(p.Modified)
	if p.HasPackageModifiedTime {
		p.PackageModifiedTime = normalizeTime(p.PackageModifiedTime)
	} else {
		p.PackageModifiedTime = time.Time{}
	}
	p.Dates = append([]epub.Date(nil), p.Dates...)
	for i := range p.Dates {
		if p.Dates[i].HasInstant {
			p.Dates[i].Instant = normalizeTime(p.Dates[i].Instant)
		} else {
			p.Dates[i].Instant = time.Time{}
		}
	}
	if p.PublicationDate != nil {
		copy := *p.PublicationDate
		if copy.HasInstant {
			copy.Instant = normalizeTime(copy.Instant)
		} else {
			copy.Instant = time.Time{}
		}
		p.PublicationDate = &copy
	}
	return p
}

func normalizeTime(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return t.UTC()
}
