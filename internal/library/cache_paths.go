package library

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultCacheDirName = "colophon"
	cacheDatabaseName   = "catalog.sqlite"
	cacheLockName       = "lock"
	cacheThumbsDirName  = "thumbs"
)

// Errors returned by cache management and source access.
var (
	ErrNotFound           = errors.New("book not found")
	ErrUnavailable        = errors.New("book unavailable")
	ErrCacheLocked        = errors.New("cache is locked by another process")
	ErrCacheInsideLibrary = errors.New("cache directory is inside the library")
)

// errPathComponentNotFound reports a directory entry that could not be matched
// during path-case resolution. It wraps os.ErrNotExist so callers can still
// detect a missing path component with errors.Is.
var errPathComponentNotFound = fmt.Errorf("path component not found: %w", os.ErrNotExist)

// Option configures Open.
type Option func(*openConfig)

type openConfig struct {
	configFile   string
	cacheBase    string
	now          func() time.Time
	newEditionID func(digest [32]byte, name string, used map[string]bool) string
}

func defaultOpenConfig() openConfig {
	return openConfig{now: time.Now}
}

// WithCacheDir selects the base directory that holds per-root caches. An empty
// value uses the OS user cache directory. The directory must stay outside the
// library root.
func WithCacheDir(dir string) Option {
	return func(c *openConfig) { c.cacheBase = dir }
}

// WithClock overrides the clock used for committed catalog and edition change
// timestamps. It is primarily useful for deterministic tests and controlled
// freshness checks.
func WithClock(now func() time.Time) Option {
	return func(c *openConfig) {
		if now != nil {
			c.now = now
		}
	}
}

// withFreshEditionID is an internal seam that lets package tests force a
// duplicate public identifier and verify that generation publication rejects it.
func withFreshEditionID(fn func(digest [32]byte, name string, used map[string]bool) string) Option {
	return func(c *openConfig) { c.newEditionID = fn }
}

type cachePaths struct {
	root string // resolved library root
	base string // resolved cache base
	dir  string // private per-root cache directory
}

// CacheDir returns the private per-root cache directory for root under
// cacheBase. When cacheBase is empty, the OS user cache directory is used.
// CacheDir does not create directories.
func CacheDir(root, cacheBase string) (string, error) {
	paths, err := resolveCachePaths(root, cacheBase)
	if err != nil {
		return "", err
	}
	return paths.dir, nil
}

func resolveCachePaths(rootDir, cacheBase string) (cachePaths, error) {
	if strings.TrimSpace(rootDir) == "" {
		return cachePaths{}, errors.New("library directory is required")
	}
	root, err := resolveExistingPath(rootDir)
	if err != nil {
		return cachePaths{}, sanitizePathError(err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return cachePaths{}, sanitizePathError(err)
	}
	if !info.IsDir() {
		return cachePaths{}, errors.New("library root is not a directory")
	}

	var base string
	if strings.TrimSpace(cacheBase) == "" {
		userCache, err := os.UserCacheDir()
		if err != nil {
			return cachePaths{}, fmt.Errorf("locate user cache directory: %w", sanitizePathError(err))
		}
		base, err = resolvePath(filepath.Join(userCache, defaultCacheDirName))
		if err != nil {
			return cachePaths{}, sanitizePathError(err)
		}
	} else {
		base, err = resolvePath(cacheBase)
		if err != nil {
			return cachePaths{}, sanitizePathError(err)
		}
	}
	if pathInside(base, root) {
		return cachePaths{}, fmt.Errorf("%w: choose -cache-dir outside the library", ErrCacheInsideLibrary)
	}
	dir := filepath.Join(base, hashRoot(root))
	if pathInside(dir, root) {
		return cachePaths{}, fmt.Errorf("%w: choose -cache-dir outside the library", ErrCacheInsideLibrary)
	}
	return cachePaths{root: root, base: base, dir: dir}, nil
}

// sanitizePathError removes filesystem locations from *os.PathError values
// while preserving the underlying error for errors.Is checks.
func sanitizePathError(err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

func rootKey(root string) string {
	if canonical, err := resolveExistingPath(root); err == nil {
		root = canonical
	}
	return hashRoot(root)
}

// hashRoot derives the cache key for an already-resolved root path.
func hashRoot(root string) string {
	sum := sha256.Sum256([]byte(root))
	return hex.EncodeToString(sum[:16])
}

// resolveExistingPath resolves an existing path to its canonical form,
// including the actual on-disk spelling of each existing component.
func resolveExistingPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", sanitizePathError(err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", sanitizePathError(err)
	}
	return canonicalPathCase(resolved)
}

// resolvePath resolves the existing prefix of path. Components that do not
// exist yet are appended unchanged so comparisons still use canonical paths.
func resolvePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", sanitizePathError(err)
	}
	cur := abs
	var missing []string
	for {
		if _, err := os.Lstat(cur); err == nil {
			resolved, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", sanitizePathError(err)
			}
			resolved, err = canonicalPathCase(resolved)
			if err != nil {
				return "", sanitizePathError(err)
			}
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return resolved, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", sanitizePathError(err)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		missing = append(missing, filepath.Base(cur))
		cur = parent
	}
}

// canonicalPathCase replaces every existing component of an absolute,
// symlink-resolved path with the directory entry name reported by the
// filesystem. On case-insensitive filesystems this maps differently cased
// spellings of the same directory to one stable path.
func canonicalPathCase(path string) (string, error) {
	volume := filepath.VolumeName(path)
	rest := strings.TrimPrefix(path, volume)
	if !filepath.IsAbs(path) {
		return path, nil
	}
	separator := string(filepath.Separator)
	current := volume + separator
	rest = strings.TrimPrefix(filepath.Clean(rest), separator)
	if rest == "." || rest == "" {
		return current, nil
	}
	for _, name := range strings.Split(rest, separator) {
		if name == "" || name == "." {
			continue
		}
		candidate := filepath.Join(current, name)
		actual, err := actualPathComponent(current, name, candidate)
		if err != nil {
			return "", err
		}
		current = filepath.Join(current, actual)
	}
	return current, nil
}

func actualPathComponent(dir, name, path string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", sanitizePathError(err)
	}
	for _, entry := range entries {
		if entry.Name() == name {
			return name, nil
		}
	}
	target, err := os.Lstat(path)
	if err != nil {
		return "", sanitizePathError(err)
	}
	for _, entry := range entries {
		if !strings.EqualFold(entry.Name(), name) {
			continue
		}
		info, err := entry.Info()
		if err == nil && os.SameFile(target, info) {
			return entry.Name(), nil
		}
	}
	// Also cover filesystems that normalize Unicode spellings rather than
	// comparing them case-insensitively.
	for _, entry := range entries {
		if entry.Name() == name {
			return name, nil
		}
		info, err := entry.Info()
		if err == nil && os.SameFile(target, info) {
			return entry.Name(), nil
		}
	}
	return "", errPathComponentNotFound
}

func pathInside(child, parent string) bool {
	if pathLexicallyInside(child, parent) {
		return true
	}
	// Existing paths can also alias the same directory through a
	// case-insensitive name or another filesystem alias. Compare identities
	// while walking up from child so missing descendants are still checked.
	parentInfo, err := os.Stat(parent)
	if err != nil {
		return false
	}
	for current := filepath.Clean(child); ; {
		if info, err := os.Stat(current); err == nil && os.SameFile(info, parentInfo) {
			return true
		}
		next := filepath.Dir(current)
		if next == current {
			return false
		}
		current = next
	}
}

func pathLexicallyInside(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

type cacheLock struct {
	file *os.File
}

func (l *cacheLock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	unlockCacheFile(l.file)
	err := l.file.Close()
	l.file = nil
	return err
}

// prepareCacheDir creates the base and private per-root cache directories with
// owner-only permissions for the per-root directory.
func prepareCacheDir(paths cachePaths) error {
	if err := ensureBaseDir(paths.base); err != nil {
		return err
	}
	return ensurePrivateDir(paths.dir)
}

func ensureBaseDir(base string) error {
	info, err := os.Lstat(base)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("cache base is a symlink")
		}
		if !info.IsDir() {
			return errors.New("cache base is not a directory")
		}
		return nil
	case errors.Is(err, os.ErrNotExist):
		if err := os.MkdirAll(base, 0700); err != nil {
			return err
		}
		return os.Chmod(base, 0700)
	default:
		return err
	}
}

func ensurePrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("cache directory is a symlink")
		}
		if !info.IsDir() {
			return errors.New("cache path is not a directory")
		}
		return os.Chmod(dir, 0700)
	case errors.Is(err, os.ErrNotExist):
		if err := os.Mkdir(dir, 0700); err != nil {
			return err
		}
		return os.Chmod(dir, 0700)
	default:
		return err
	}
}

func acquireCacheLock(paths cachePaths) (*cacheLock, error) {
	if err := prepareCacheDir(paths); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(paths.dir, cacheLockName)
	if info, err := os.Lstat(lockPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, errors.New("cache lock path is not a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := lockCacheFile(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &cacheLock{file: f}, nil
}

// ResetCache removes only Colophon's derived cache files for root under the
// explicit cacheBase. It never removes cacheBase itself, never follows
// symlinks and refuses to change a cache inside the library root. Unknown
// files in the per-root directory are left untouched.
func ResetCache(root, cacheBase string) (err error) {
	defer func() { err = sanitizePathError(err) }()
	paths, err := resolveCachePaths(root, cacheBase)
	if err != nil {
		return err
	}
	info, err := os.Lstat(paths.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("cache directory is a symlink")
	}
	if !info.IsDir() {
		return errors.New("cache path is not a directory")
	}
	lock, err := acquireCacheLock(paths)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	return clearManagedCache(paths.dir)
}

// managedCacheNames lists the only entries ResetCache and cache recovery may
// remove inside a private per-root directory.
var managedCacheNames = []string{
	cacheDatabaseName,
	cacheDatabaseName + "-journal",
	cacheDatabaseName + "-wal",
	cacheDatabaseName + "-shm",
	cacheDatabaseName + ".new",
	cacheDatabaseName + ".new-journal",
	cacheThumbsDirName,
}

func clearManagedCache(dir string) error {
	for _, name := range managedCacheNames {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		// Cache database files cannot be directories. Refuse to traverse
		// unexpected data, even under a managed basename.
		if info.IsDir() {
			if name != cacheThumbsDirName {
				return fmt.Errorf("unexpected directory at cache file %q", name)
			}
			if err := os.RemoveAll(path); err != nil {
				return err
			}
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
