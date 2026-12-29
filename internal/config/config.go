// Package config loads Colophon's optional strict JSON configuration file.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// Reading requires explicit exposure independently of source paths.
type Reading struct {
	HistoryCSV, ShortlistCSV, SetAsideCSV, RatingsCSV, AliasesJSON, ExposeReading string
}

func (r Reading) Enabled(name string) bool {
	return strings.Contains(","+r.ExposeReading+",", ","+name+",")
}

// Active discards paths unrelated to the explicitly exposed views.
func (r Reading) Active() Reading {
	if !r.Enabled("shortlist") {
		r.ShortlistCSV = ""
	}
	if !r.Enabled("ratings") {
		r.RatingsCSV = ""
	}
	if !r.Enabled("read") && !r.Enabled("unread") && !r.Enabled("uncertain") && !r.Enabled("history") {
		r.HistoryCSV = ""
	}
	if !r.Enabled("set-aside") && !r.Enabled("uncertain") {
		r.SetAsideCSV = ""
	}
	if r.HistoryCSV == "" && r.SetAsideCSV == "" && r.RatingsCSV == "" {
		r.AliasesJSON = ""
	}
	return r
}

// Config holds the optional settings from a configuration file. A zero value
// means the setting was omitted; an empty LibraryCSV disables the book-agent
// CSV source.
type Config struct {
	Reading

	Listen         string
	CacheDir       string
	RescanInterval time.Duration
	LibraryCSV     string
}

// IsNotExist reports whether err indicates that the configuration path is
// absent, including when one of its parent components is not a directory.
func IsNotExist(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// Load reads and validates the configuration file at path. An empty path
// returns the zero Config. All paths resolve relative to the configuration file.
func Load(path string) (Config, error) {
	if path == "" {
		return Config{}, nil
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: resolve path: %w", sanitizePathError(err))
	}
	const maxSize = 64 << 10
	info, err := os.Stat(absPath)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", sanitizePathError(err))
	}
	if !info.Mode().IsRegular() || info.Size() > maxSize {
		return Config{}, errors.New("config must be a regular file of at most 64 KiB")
	}
	f, err := os.Open(absPath)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", sanitizePathError(err))
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if len(data) > maxSize {
		return Config{}, errors.New("config exceeds 64 KiB")
	}
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", sanitizePathError(err))
	}
	cfg, err := parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	baseDir := filepath.Dir(absPath)
	if cfg.CacheDir != "" {
		cfg.CacheDir = resolvePath(baseDir, cfg.CacheDir)
	}
	if cfg.LibraryCSV != "" {
		cfg.LibraryCSV = resolvePath(baseDir, cfg.LibraryCSV)
	}
	for _, path := range []*string{&cfg.HistoryCSV, &cfg.ShortlistCSV, &cfg.SetAsideCSV, &cfg.RatingsCSV, &cfg.AliasesJSON} {
		if *path != "" {
			*path = resolvePath(baseDir, *path)
		}
	}
	return cfg, nil
}

// DefaultPath returns the per-user configuration file path,
// $XDG_CONFIG_HOME/colophon/colophon.json when XDG_CONFIG_HOME is absolute
// and ~/.config/colophon/colophon.json otherwise, on every platform. It
// returns an empty string when the home directory cannot be determined.
func DefaultPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" || !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "colophon", "colophon.json")
}

func parse(data []byte) (Config, error) {
	if !utf8.Valid(data) {
		return Config{}, errors.New("file is not valid UTF-8")
	}
	if !json.Valid(data) {
		return Config{}, errors.New("malformed JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return Config{}, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return Config{}, errors.New("expected a JSON object")
	}
	var cfg Config
	seen := make(map[string]bool)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return Config{}, err
		}
		key, ok := tok.(string)
		if !ok {
			return Config{}, errors.New("expected an object key")
		}
		switch key {
		case "listen", "cacheDir", "rescanInterval", "libraryCSV", "historyCSV", "shortlistCSV", "setAsideCSV", "ratingsCSV", "aliasesJSON", "exposeReading":
		default:
			return Config{}, fmt.Errorf("unknown key %q", key)
		}
		if seen[key] {
			return Config{}, fmt.Errorf("duplicate key %q", key)
		}
		seen[key] = true
		tok, err = dec.Token()
		if err != nil {
			return Config{}, err
		}
		value, ok := tok.(string)
		if !ok {
			return Config{}, fmt.Errorf("key %q must be a string", key)
		}
		if strings.TrimSpace(value) == "" {
			return Config{}, fmt.Errorf("key %q must not be blank", key)
		}
		switch key {
		case "listen":
			cfg.Listen = value
		case "cacheDir":
			cfg.CacheDir = value
		case "rescanInterval":
			interval, err := time.ParseDuration(value)
			if err != nil {
				return Config{}, fmt.Errorf("key %q has invalid duration %q: %w", key, value, err)
			}
			if interval <= 0 {
				return Config{}, fmt.Errorf("key %q must be positive", key)
			}
			cfg.RescanInterval = interval
		case "historyCSV":
			cfg.HistoryCSV = value
		case "shortlistCSV":
			cfg.ShortlistCSV = value
		case "setAsideCSV":
			cfg.SetAsideCSV = value
		case "ratingsCSV":
			cfg.RatingsCSV = value
		case "aliasesJSON":
			cfg.AliasesJSON = value
		case "exposeReading":
			names := strings.Split(value, ",")
			for i, name := range names {
				name = strings.TrimSpace(name)
				switch name {
				case "read", "unread", "uncertain", "history", "shortlist", "set-aside", "ratings":
				default:
					return Config{}, errors.New("invalid reading view")
				}
				if seen["view:"+name] {
					return Config{}, errors.New("duplicate reading view")
				}
				seen["view:"+name] = true
				names[i] = name
			}
			cfg.ExposeReading = strings.Join(names, ",")
		case "libraryCSV":
			cfg.LibraryCSV = value
		}
	}
	tok, err = dec.Token()
	if err != nil {
		return Config{}, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '}' {
		return Config{}, errors.New("expected end of JSON object")
	}
	if _, err = dec.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			return Config{}, errors.New("unexpected trailing data")
		}
		return Config{}, fmt.Errorf("unexpected trailing data: %w", err)
	}
	return cfg, nil
}

func resolvePath(baseDir, value string) string {
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}
	return filepath.Join(baseDir, value)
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
