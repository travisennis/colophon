package bookagent

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Keep private free text out of the parsed records entirely.
type Event struct {
	Work   Identity
	Date   string
	Rating int
}

type Records struct {
	History, Stopped, Ratings []Event
	Shortlist                 map[string]bool
	Aliases                   Aliases
}

var errReading = errors.New("invalid reading data")

func (r *Records) Parse(kind string, data []byte) error {
	if len(data) > maxBytes || !utf8.Valid(data) {
		return errReading
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if kind == "aliases" {
		aliases, err := ParseAliases(data)
		if err != nil {
			return errReading
		}
		r.Aliases = aliases
		return nil
	}
	required := map[string]string{
		"history":   "title author publication_year isbn date_read",
		"set-aside": "title author isbn date_stopped reason",
		"shortlist": "filename note",
		"ratings":   "title author rating rated_on",
	}[kind]
	if required == "" {
		return errReading
	}
	reader := csv.NewReader(bytes.NewReader(data))
	header, err := reader.Read()
	if err != nil {
		return errReading
	}
	cols := map[string]int{}
	for i, h := range header {
		if h == "" && kind == "history" {
			continue
		}
		if _, ok := cols[h]; ok {
			return errReading
		}
		cols[h] = i
	}
	for _, key := range strings.Fields(required) {
		if _, ok := cols[key]; !ok {
			return errReading
		}
	}
	var events []Event
	seen := map[string]bool{}
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errReading
		}
		get := func(k string) string {
			if i, ok := cols[k]; ok {
				return row[i]
			}
			return ""
		}
		if kind == "shortlist" {
			name := get("filename")
			if !strings.EqualFold(filepath.Ext(name), ".epub") || strings.ContainsAny(name, "/\\") || seen[name] {
				return errReading
			}
			seen[strings.Clone(name)] = true
			continue
		}
		title, author, id := get("title"), get("author"), get("isbn")
		if strings.TrimSpace(title) == "" && strings.TrimSpace(id) == "" {
			return errReading
		}
		e := Event{Work: NewIdentity([]string{title}, []string{author}, []string{id})}
		date := get("date_read")
		switch kind {
		case "set-aside":
			date = get("date_stopped")
		case "ratings":
			date = get("rated_on")
			key := title + "\x00" + author
			e.Rating, err = strconv.Atoi(get("rating"))
			if err != nil || e.Rating < 1 || e.Rating > 5 || seen[key] {
				return errReading
			}
			seen[key] = true
		}
		if date != "" {
			d, err := time.Parse("1/2/2006", date)
			if err != nil {
				return errReading
			}
			e.Date = d.Format(time.DateOnly)
		}
		events = append(events, e)
	}
	switch kind {
	case "shortlist":
		r.Shortlist = seen
	case "history":
		r.History = events
	case "set-aside":
		r.Stopped = events
	case "ratings":
		r.Ratings = events
	}
	return nil
}
