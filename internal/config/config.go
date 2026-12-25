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
	"time"
	"unicode/utf8"
)

// Config holds the optional settings from a configuration file. A zero value
// means the setting was omitted; an empty LibraryCSV disables the book-agent
// CSV source.
type Config struct {
	Listen         string
	CacheDir       string
	RescanInterval time.Duration
	LibraryCSV     string
}

// Load reads and validates the configuration file at path. An empty path
// returns the zero Config. Relative CacheDir and LibraryCSV values resolve
// against the directory containing the configuration file, so both are always
// absolute when set.
func Load(path string) (Config, error) {
	if path == "" {
		return Config{}, nil
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: resolve path: %w", err)
	}
	const maxSize = 64 << 10
	info, err := os.Stat(absPath)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxSize {
		return Config{}, errors.New("config must be a regular file of at most 64 KiB")
	}
	f, err := os.Open(absPath)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if len(data) > maxSize {
		return Config{}, errors.New("config exceeds 64 KiB")
	}
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	cfg, err := parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	baseDir := filepath.Dir(absPath)
	if cfg.CacheDir != "" {
		cfg.CacheDir = resolvePath(baseDir, cfg.CacheDir)
	}
	if cfg.LibraryCSV != "" {
		cfg.LibraryCSV = resolvePath(baseDir, cfg.LibraryCSV)
	}
	return cfg, nil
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
		case "listen", "cacheDir", "rescanInterval", "libraryCSV":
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
