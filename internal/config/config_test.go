package config_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/config"
)

func writeFile(t *testing.T, path string, content []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func TestLoadEmptyPathReturnsZeroConfig(t *testing.T) {
	got, err := config.Load("")
	if err != nil {
		t.Fatalf("Load(\"\") error: %v", err)
	}
	if got != (config.Config{}) {
		t.Fatalf("Load(\"\") = %+v, want zero Config", got)
	}
}

func TestLoadEmptyObjectReturnsZeroConfig(t *testing.T) {
	path := writeFile(t, filepath.Join(t.TempDir(), "config.json"), []byte("{}\n"))
	got, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got != (config.Config{}) {
		t.Fatalf("Load = %+v, want zero Config", got)
	}
}

func TestLoadAllFieldsWithRelativePaths(t *testing.T) {
	dir := t.TempDir()
	configDir := filepath.Join(dir, "etc", "colophon")
	path := writeFile(t, filepath.Join(configDir, "colophon.json"), []byte(`{
		"listen": "127.0.0.1:9000",
		"cacheDir": "../cache",
		"rescanInterval": "1m30s",
		"libraryCSV": "data/library.csv"
	}`))
	got, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := config.Config{
		Listen:         "127.0.0.1:9000",
		CacheDir:       filepath.Join(configDir, "..", "cache"),
		RescanInterval: 90 * time.Second,
		LibraryCSV:     filepath.Join(configDir, "data", "library.csv"),
	}
	if got != want {
		t.Fatalf("Load = %+v, want %+v", got, want)
	}
	if !filepath.IsAbs(got.CacheDir) || !filepath.IsAbs(got.LibraryCSV) {
		t.Fatalf("paths not absolute: cacheDir=%q libraryCSV=%q", got.CacheDir, got.LibraryCSV)
	}
}

func TestLoadAbsolutePathsStayAbsolute(t *testing.T) {
	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "cache")
	libraryCSV := filepath.Join(dir, "books", "library.csv")
	body := fmt.Sprintf(`{"cacheDir":%q,"libraryCSV":%q}`, cacheDir, libraryCSV)
	path := writeFile(t, filepath.Join(dir, "config.json"), []byte(body))
	got, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.CacheDir != cacheDir {
		t.Errorf("CacheDir = %q, want %q", got.CacheDir, cacheDir)
	}
	if got.LibraryCSV != libraryCSV {
		t.Errorf("LibraryCSV = %q, want %q", got.LibraryCSV, libraryCSV)
	}
}

func TestLoadRelativeConfigPathResolvesAgainstConfigDirectory(t *testing.T) {
	base := t.TempDir()
	configDir := filepath.Join(base, "config")
	writeFile(t, filepath.Join(configDir, "colophon.json"), []byte(`{
		"cacheDir": "state/cache",
		"libraryCSV": "../books/library.csv"
	}`))
	t.Chdir(base)
	got, err := config.Load(filepath.Join("config", "colophon.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	root, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	wantCache := filepath.Join(root, "config", "state", "cache")
	wantCSV := filepath.Join(root, "books", "library.csv")
	if got.CacheDir != wantCache {
		t.Errorf("CacheDir = %q, want %q", got.CacheDir, wantCache)
	}
	if got.LibraryCSV != wantCSV {
		t.Errorf("LibraryCSV = %q, want %q", got.LibraryCSV, wantCSV)
	}
}

func TestLoadOmittedFieldsStayZero(t *testing.T) {
	tests := []struct {
		name string
		body string
		want func(dir string) config.Config
	}{
		{
			name: "listen only",
			body: `{"listen":"0.0.0.0:8766"}`,
			want: func(string) config.Config {
				return config.Config{Listen: "0.0.0.0:8766"}
			},
		},
		{
			name: "rescan interval only",
			body: `{"rescanInterval":"5s"}`,
			want: func(string) config.Config {
				return config.Config{RescanInterval: 5 * time.Second}
			},
		},
		{
			name: "cacheDir only",
			body: `{"cacheDir":"cache"}`,
			want: func(dir string) config.Config {
				return config.Config{CacheDir: filepath.Join(dir, "cache")}
			},
		},
		{
			name: "libraryCSV only",
			body: `{"libraryCSV":"library.csv"}`,
			want: func(dir string) config.Config {
				return config.Config{LibraryCSV: filepath.Join(dir, "library.csv")}
			},
		},
		{
			name: "libraryCSV omitted disables source",
			body: `{"listen":"127.0.0.1:8766","cacheDir":"cache","rescanInterval":"2s"}`,
			want: func(dir string) config.Config {
				return config.Config{
					Listen:         "127.0.0.1:8766",
					CacheDir:       filepath.Join(dir, "cache"),
					RescanInterval: 2 * time.Second,
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeFile(t, filepath.Join(dir, "config.json"), []byte(tc.body))
			got, err := config.Load(path)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			want := tc.want(dir)
			if got != want {
				t.Fatalf("Load = %+v, want %+v", got, want)
			}
			if !strings.Contains(tc.body, "libraryCSV") && got.LibraryCSV != "" {
				t.Fatalf("omitted libraryCSV = %q, want empty", got.LibraryCSV)
			}
		})
	}
}

func TestLoadAcceptsSurroundingWhitespace(t *testing.T) {
	path := writeFile(t, filepath.Join(t.TempDir(), "config.json"), []byte("\n\t {\"listen\": \"127.0.0.1:8766\"} \r\n"))
	got, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Listen != "127.0.0.1:8766" {
		t.Fatalf("Listen = %q, want 127.0.0.1:8766", got.Listen)
	}
}

func TestLoadValidDurations(t *testing.T) {
	tests := []struct {
		value string
		want  time.Duration
	}{
		{"1ns", time.Nanosecond},
		{"250ms", 250 * time.Millisecond},
		{"1µs", time.Microsecond},
		{"1.5s", 1500 * time.Millisecond},
		{"2m", 2 * time.Minute},
		{"1h30m", 90 * time.Minute},
	}
	for _, tc := range tests {
		t.Run(tc.value, func(t *testing.T) {
			path := writeFile(t, filepath.Join(t.TempDir(), "config.json"),
				[]byte(fmt.Sprintf(`{"rescanInterval":%q}`, tc.value)))
			got, err := config.Load(path)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got.RescanInterval != tc.want {
				t.Fatalf("RescanInterval = %v, want %v", got.RescanInterval, tc.want)
			}
		})
	}
}

func TestLoadRejectsMalformedFiles(t *testing.T) {
	tests := []struct {
		name    string
		content []byte
	}{
		{"empty file", nil},
		{"whitespace only", []byte(" \n\t")},
		{"truncated object", []byte(`{"listen":"x"`)},
		{"unterminated string", []byte(`{"listen":"x}`)},
		{"trailing comma", []byte(`{"listen":"x",}`)},
		{"missing comma", []byte(`{"listen":"x" "cacheDir":"y"}`)},
		{"missing colon", []byte(`{"listen" "x"}`)},
		{"unquoted key", []byte(`{listen:"x"}`)},
		{"comment", []byte("// comment\n{}")},
		{"top-level array", []byte(`[]`)},
		{"top-level string", []byte(`"listen"`)},
		{"top-level number", []byte(`123`)},
		{"top-level null", []byte(`null`)},
		{"two objects", []byte(`{} {}`)},
		{"object then null", []byte(`{} null`)},
		{"trailing garbage", []byte(`{} garbage`)},
		{"two documents", []byte(`{"listen":"a"} {"listen":"b"}`)},
		{"invalid utf8", []byte{'{', '"', 'l', 'i', 's', 't', 'e', 'n', '"', ':', '"', 0xff, '"', '}'}},
		{"utf8 bom", append([]byte{0xef, 0xbb, 0xbf}, []byte(`{}`)...)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := writeFile(t, filepath.Join(t.TempDir(), "config.json"), tc.content)
			got, err := config.Load(path)
			if err == nil {
				t.Fatalf("Load = %+v, want error", got)
			}
			if got != (config.Config{}) {
				t.Fatalf("Load returned %+v on error, want zero Config", got)
			}
		})
	}
}

func TestLoadRejectsUnknownAndCaseVariantKeys(t *testing.T) {
	bodies := []string{
		`{"extra":"x"}`,
		`{"Listen":"127.0.0.1:8766"}`,
		`{"listen":"127.0.0.1:8766","Listen":"0.0.0.0:8766"}`,
		`{"CACHEDIR":"cache"}`,
		`{"CacheDir":"cache"}`,
		`{"RESCANINTERVAL":"1s"}`,
		`{"RescanInterval":"1s"}`,
		`{"LIBRARYCSV":"library.csv"}`,
		`{"LibraryCSV":"library.csv"}`,
		`{"libraryCsv":"library.csv"}`,
		`{"cache_dir":"cache"}`,
		`{"listen ":"x"}`,
		`{" listen":"x"}`,
		`{"":"x"}`,
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			path := writeFile(t, filepath.Join(t.TempDir(), "config.json"), []byte(body))
			got, err := config.Load(path)
			if err == nil {
				t.Fatalf("Load = %+v, want error", got)
			}
			if got != (config.Config{}) {
				t.Fatalf("Load returned %+v on error, want zero Config", got)
			}
		})
	}
}

func TestLoadRejectsDuplicateKeys(t *testing.T) {
	bodies := []string{
		`{"listen":"a","listen":"b"}`,
		`{"cacheDir":"a","cacheDir":"a"}`,
		`{"rescanInterval":"1s","rescanInterval":"2s"}`,
		`{"libraryCSV":"a","libraryCSV":"b"}`,
		`{"libraryCSV":"a","\u006cibraryCSV":"b"}`,
		`{"listen":"a","li\u0073ten":"b"}`,
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			path := writeFile(t, filepath.Join(t.TempDir(), "config.json"), []byte(body))
			got, err := config.Load(path)
			if err == nil {
				t.Fatalf("Load = %+v, want error", got)
			}
			if got != (config.Config{}) {
				t.Fatalf("Load returned %+v on error, want zero Config", got)
			}
		})
	}
}

func TestLoadRejectsNullValues(t *testing.T) {
	keys := []string{"listen", "cacheDir", "rescanInterval", "libraryCSV"}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			body := fmt.Sprintf(`{%q:null}`, key)
			path := writeFile(t, filepath.Join(t.TempDir(), "config.json"), []byte(body))
			got, err := config.Load(path)
			if err == nil {
				t.Fatalf("Load = %+v, want error", got)
			}
			if got != (config.Config{}) {
				t.Fatalf("Load returned %+v on error, want zero Config", got)
			}
		})
	}
	t.Run("after valid key", func(t *testing.T) {
		path := writeFile(t, filepath.Join(t.TempDir(), "config.json"),
			[]byte(`{"listen":"127.0.0.1:8766","libraryCSV":null}`))
		got, err := config.Load(path)
		if err == nil {
			t.Fatalf("Load = %+v, want error", got)
		}
		if got != (config.Config{}) {
			t.Fatalf("Load returned %+v on error, want zero Config", got)
		}
	})
}

func TestLoadRejectsBlankValues(t *testing.T) {
	keys := []string{"listen", "cacheDir", "rescanInterval", "libraryCSV"}
	values := []string{"", " ", "   ", "\t", "\n", " \t\r\n "}
	for _, key := range keys {
		for _, value := range values {
			t.Run(fmt.Sprintf("%s=%q", key, value), func(t *testing.T) {
				body := fmt.Sprintf(`{%q:%q}`, key, value)
				path := writeFile(t, filepath.Join(t.TempDir(), "config.json"), []byte(body))
				got, err := config.Load(path)
				if err == nil {
					t.Fatalf("Load = %+v, want error", got)
				}
				if got != (config.Config{}) {
					t.Fatalf("Load returned %+v on error, want zero Config", got)
				}
			})
		}
	}
}

func TestLoadRejectsNonStringValues(t *testing.T) {
	keys := []string{"listen", "cacheDir", "rescanInterval", "libraryCSV"}
	values := []string{`0`, `123`, `-1.5`, `true`, `false`, `[]`, `["x"]`, `{}`, `{"value":"x"}`}
	for _, key := range keys {
		for _, value := range values {
			t.Run(key+"="+value, func(t *testing.T) {
				body := fmt.Sprintf(`{%q:%s}`, key, value)
				path := writeFile(t, filepath.Join(t.TempDir(), "config.json"), []byte(body))
				got, err := config.Load(path)
				if err == nil {
					t.Fatalf("Load = %+v, want error", got)
				}
				if got != (config.Config{}) {
					t.Fatalf("Load returned %+v on error, want zero Config", got)
				}
			})
		}
	}
}

func TestLoadRejectsInvalidDurations(t *testing.T) {
	values := []string{
		"soon", "0s", "0", "-0s", "-1s", "1", "1s extra", " 1s", "1s ", "1d", "1h30", "NaN", "1e3s",
		"100000000000000000000h",
	}
	for _, value := range values {
		t.Run(value, func(t *testing.T) {
			body := fmt.Sprintf(`{"rescanInterval":%q}`, value)
			path := writeFile(t, filepath.Join(t.TempDir(), "config.json"), []byte(body))
			got, err := config.Load(path)
			if err == nil {
				t.Fatalf("Load = %+v, want error", got)
			}
			if got != (config.Config{}) {
				t.Fatalf("Load returned %+v on error, want zero Config", got)
			}
		})
	}
}

func TestLoadMissingFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.json")
	got, err := config.Load(missing)
	if err == nil {
		t.Fatalf("Load = %+v, want error", got)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("error = %v, want os.ErrNotExist", err)
	}
	if got != (config.Config{}) {
		t.Fatalf("Load returned %+v on error, want zero Config", got)
	}
}

func assertErrorOmitsPath(t *testing.T, err error, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if strings.Contains(err.Error(), path) {
			t.Fatalf("error leaked path %q: %v", path, err)
		}
	}
}

func TestLoadErrorsOmitPaths(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "missing.json")
		_, err := config.Load(path)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("error = %v, want os.ErrNotExist", err)
		}
		assertErrorOmitsPath(t, err, dir, path)
	})
	t.Run("non-directory parent", func(t *testing.T) {
		dir := t.TempDir()
		parent := filepath.Join(dir, "colophon")
		if err := os.WriteFile(parent, []byte("not a directory"), 0600); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(parent, "colophon.json")
		_, err := config.Load(path)
		if !errors.Is(err, syscall.ENOTDIR) {
			t.Fatalf("error = %v, want syscall.ENOTDIR", err)
		}
		if !config.IsNotExist(err) {
			t.Fatalf("IsNotExist(%v) = false, want true", err)
		}
		assertErrorOmitsPath(t, err, dir, parent, path)
	})
	t.Run("permission", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root bypasses file permissions")
		}
		dir := t.TempDir()
		path := writeFile(t, filepath.Join(dir, "config.json"), []byte("{}"))
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
		_, err := config.Load(path)
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("error = %v, want os.ErrPermission", err)
		}
		assertErrorOmitsPath(t, err, dir, path)
	})
	t.Run("parse", func(t *testing.T) {
		dir := t.TempDir()
		path := writeFile(t, filepath.Join(dir, "config.json"), []byte(`{"extra":"x"}`))
		_, err := config.Load(path)
		if err == nil || err.Error() != `config: unknown key "extra"` {
			t.Fatalf("error = %v, want parse error without path", err)
		}
		assertErrorOmitsPath(t, err, dir, path)
	})
	t.Run("malformed parse", func(t *testing.T) {
		dir := t.TempDir()
		path := writeFile(t, filepath.Join(dir, "config.json"), []byte("{"))
		_, err := config.Load(path)
		if err == nil || err.Error() != "config: malformed JSON" {
			t.Fatalf("error = %v, want malformed JSON without path", err)
		}
		assertErrorOmitsPath(t, err, dir, path)
	})
}

func TestDefaultPathUsesHomeDotConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	want := filepath.Join(home, ".config", "colophon", "colophon.json")
	if got := config.DefaultPath(); got != want {
		t.Fatalf("DefaultPath() = %q, want %q", got, want)
	}
}

func TestDefaultPathPrefersAbsoluteXDGConfigHome(t *testing.T) {
	home, xdg := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	want := filepath.Join(xdg, "colophon", "colophon.json")
	if got := config.DefaultPath(); got != want {
		t.Fatalf("DefaultPath() = %q, want %q", got, want)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join("relative", "config"))
	want = filepath.Join(home, ".config", "colophon", "colophon.json")
	if got := config.DefaultPath(); got != want {
		t.Fatalf("DefaultPath() with relative XDG_CONFIG_HOME = %q, want %q", got, want)
	}
}

func TestDefaultPathWithoutHome(t *testing.T) {
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "USERPROFILE", "home"} {
		t.Setenv(key, "")
	}
	if got := config.DefaultPath(); got != "" {
		t.Fatalf("DefaultPath() = %q, want empty", got)
	}
}

func TestReadingRequiresExplicitExposure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	load := func(text string) (config.Config, error) { return config.Load(writeFile(t, path, []byte(text))) }
	c, err := load(`{"historyCSV":"log","ratingsCSV":"ratings","shortlistCSV":"short","aliasesJSON":"aliases"}`)
	if err != nil || c.Reading.Active() != (config.Reading{}) {
		t.Fatal(c, err)
	}
	c, err = load(`{"historyCSV":"log","ratingsCSV":"ratings","shortlistCSV":"short","aliasesJSON":"aliases","exposeReading":"read, shortlist"}`)
	got := c.Reading.Active()
	if err != nil || got.HistoryCSV != filepath.Join(dir, "log") || got.ShortlistCSV != filepath.Join(dir, "short") || got.AliasesJSON != filepath.Join(dir, "aliases") || got.RatingsCSV != "" || got.Enabled("unread") {
		t.Fatal(got, err)
	}
	for _, v := range []string{"read,read", "all", "Read", "ratings,", "shortlist,,read"} {
		if _, err := load(`{"exposeReading":"` + v + `"}`); err == nil {
			t.Fatal(v)
		}
	}
}
