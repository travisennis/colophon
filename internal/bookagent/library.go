// Package bookagent reads optional classification data without touching EPUBs.
package bookagent

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxBytes = 32 << 20
const header = "filename,kind,genre,form,word_count,length_class,pages_est,pages_print,first_publish_year,series,series_index,ol_work_key,source"

// Classification contains public bibliographic data only. The join key stays
// outside this struct so returning a classification cannot disclose a filename.
type Classification struct {
	Kind             string   `json:"kind,omitempty"`
	Genres           []string `json:"genres,omitempty"`
	Form             string   `json:"form,omitempty"`
	WordCount        int      `json:"wordCount,omitempty"`
	LengthClass      string   `json:"lengthClass,omitempty"`
	PagesEst         int      `json:"pagesEst,omitempty"`
	PagesPrint       int      `json:"pagesPrint,omitempty"`
	FirstPublishYear int      `json:"firstPublishYear,omitempty"`
	Series           string   `json:"series,omitempty"`
	SeriesIndex      string   `json:"seriesIndex,omitempty"`
	WorkKey          string   `json:"workKey,omitempty"`
	Source           string   `json:"source,omitempty"`
}

type Table struct {
	Rows map[string]Classification
	// Digest hashes the raw CSV bytes for reload detection, not for catalog
	// validators; those derive from the matched projection of Rows.
	Digest [32]byte
}

// Read rejects a file that changes under us, including atomic replacement and
// same-size in-place rewrites that restore the modification time.
func Read(path string) ([]byte, error) {
	return readClassification(path, nil)
}

func readClassification(path string, afterRead func()) ([]byte, error) {
	data, verify, err := readClassificationOnce(path, afterRead)
	if err != nil {
		return nil, err
	}
	if verify {
		again, _, err := readClassificationOnce(path, nil)
		if err != nil || !bytes.Equal(data, again) {
			return nil, errors.New("classification file changed during read")
		}
	}
	return data, nil
}

func readClassificationOnce(path string, afterRead func()) ([]byte, bool, error) {
	before, err := os.Stat(path)
	if err != nil || !before.Mode().IsRegular() {
		return nil, false, errors.New("classification file unavailable")
	}
	if before.Size() > maxBytes {
		return nil, false, errors.New("classification file exceeds 32 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, errors.New("cannot open classification file")
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !sameFileSnapshot(before, opened) {
		return nil, false, errors.New("classification file changed during read")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, false, errors.New("cannot read classification file")
	}
	if afterRead != nil {
		afterRead()
	}
	after, err := f.Stat()
	if err != nil || !sameFileSnapshot(opened, after) || int64(len(b)) != opened.Size() {
		return nil, false, errors.New("classification file changed during read")
	}
	named, err := os.Stat(path)
	if err != nil || !sameFileSnapshot(opened, named) {
		return nil, false, errors.New("classification file changed during read")
	}
	changeTime, changeKnown := fileChangeTime(after)
	// A coarse whole-second change time cannot distinguish edits within one
	// second, and some platforms do not expose one at all.
	return b, !changeKnown || changeTime.Nanosecond() == 0, nil
}

func sameFileSnapshot(a, b os.FileInfo) bool {
	return a.Mode().IsRegular() && b.Mode().IsRegular() &&
		os.SameFile(a, b) && a.Size() == b.Size() &&
		a.ModTime().Equal(b.ModTime()) && sameChangeTime(a, b)
}

func sameChangeTime(a, b os.FileInfo) bool {
	aChange, aKnown := fileChangeTime(a)
	bChange, bKnown := fileChangeTime(b)
	if aKnown != bKnown {
		return false
	}
	return !aKnown || aChange.Equal(bChange)
}

func Parse(data []byte) (*Table, error) {
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, errors.New("invalid classification text")
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	fields, err := r.Read()
	required := strings.Split(header, ",")
	if err != nil || len(fields) != len(required) {
		return nil, errors.New("incomplete classification header")
	}
	col := make(map[string]int, len(fields))
	for i, k := range fields {
		col[k] = i
	}
	for _, k := range required {
		if _, ok := col[k]; !ok {
			return nil, fmt.Errorf("missing or duplicate classification column %s", k)
		}
	}
	t := &Table{Rows: make(map[string]Classification), Digest: sha256.Sum256(data)}
	for n := 2; ; n++ {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("invalid CSV record %d", n)
		}
		name := row[col["filename"]]
		if strings.TrimSpace(name) == "" || strings.ContainsAny(name, "/\\") {
			return nil, fmt.Errorf("invalid filename in record %d", n)
		}
		if _, exists := t.Rows[name]; exists {
			return nil, fmt.Errorf("duplicate filename in record %d", n)
		}
		get := func(k string) string { return strings.TrimSpace(row[col[k]]) }
		c := Classification{Kind: get("kind"), Form: get("form"), LengthClass: get("length_class"), Series: get("series"), SeriesIndex: get("series_index"), WorkKey: get("ol_work_key"), Source: get("source")}
		seen := map[string]bool{}
		for _, g := range strings.Split(get("genre"), ";") {
			g = strings.TrimSpace(g)
			key := strings.ToLower(g)
			if g != "" && !seen[key] {
				c.Genres = append(c.Genres, g)
				seen[key] = true
			}
		}
		for key, dest := range map[string]*int{"word_count": &c.WordCount, "pages_est": &c.PagesEst, "pages_print": &c.PagesPrint, "first_publish_year": &c.FirstPublishYear} {
			if v := get(key); v != "" {
				x, err := strconv.ParseUint(v, 10, 31)
				if err != nil || (key == "first_publish_year" && (x == 0 || x > 9999)) {
					return nil, fmt.Errorf("invalid %s in record %d", key, n)
				}
				*dest = int(x)
			}
		}
		if c.SeriesIndex != "" {
			if !validDecimalNumber(c.SeriesIndex) {
				return nil, fmt.Errorf("invalid series_index in record %d", n)
			}
			pos, err := strconv.ParseFloat(c.SeriesIndex, 64)
			if err != nil || math.IsInf(pos, 0) || math.IsNaN(pos) {
				return nil, fmt.Errorf("invalid series_index in record %d", n)
			}
		}
		t.Rows[name] = c
	}
	if len(t.Rows) == 0 {
		return nil, errors.New("classification file has no records")
	}
	return t, nil
}

// validDecimalNumber accepts an optional sign and a plain base-10 fraction. It
// deliberately excludes Go's hexadecimal floats, digit separators, and
// scientific notation so CSV positions remain ordinary decimal values.
func validDecimalNumber(value string) bool {
	if value == "" {
		return false
	}
	i := 0
	if value[i] == '+' || value[i] == '-' {
		i++
	}
	digits := 0
	for i < len(value) && value[i] >= '0' && value[i] <= '9' {
		i++
		digits++
	}
	if i < len(value) && value[i] == '.' {
		i++
		for i < len(value) && value[i] >= '0' && value[i] <= '9' {
			i++
			digits++
		}
	}
	return digits > 0 && i == len(value)
}
