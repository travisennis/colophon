package bookagent

import (
	"bytes"
	"encoding/csv"
	"errors"
	"io"
	"path/filepath"
	"slices"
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

// maxReadingEvents bounds rows parsed from each history, set-aside, ratings
// and shortlist source so event projection and shortlist lookup work stays
// bounded.
const maxReadingEvents = 10_000

// EventIndex maps normalized event identities to positions in an event slice.
type EventIndex struct {
	byISBN       map[string][]int
	byTitle      map[string][]int
	byLooseTitle map[string][]int
	byEndpoint   map[identityKey][]int
}

// NewEventIndex builds a read-only identity index for events.
func NewEventIndex(events []Event) EventIndex {
	index := EventIndex{
		byISBN:       make(map[string][]int),
		byTitle:      make(map[string][]int),
		byLooseTitle: make(map[string][]int),
		byEndpoint:   make(map[identityKey][]int),
	}
	for position := range events {
		work := events[position].Work
		for key := range work.isbns {
			index.byISBN[key] = append(index.byISBN[key], position)
		}
		for key := range work.titleKeys {
			index.byTitle[key] = append(index.byTitle[key], position)
		}
		for key := range work.looseTitleKeys {
			index.byLooseTitle[key] = append(index.byLooseTitle[key], position)
		}
		for title := range work.titleKeys {
			for author := range work.authorKeys {
				endpoint := identityKey{title: title, author: author}
				index.byEndpoint[endpoint] = append(index.byEndpoint[endpoint], position)
			}
		}
	}
	return index
}

// Candidates returns sorted event positions that can match work under Match.
// Callers still need to confirm each returned event with Match.
func (index EventIndex) Candidates(work Identity, aliases Aliases) []int {
	if len(work.isbns)+len(work.titleKeys)+len(work.looseTitleKeys) == 0 {
		return nil
	}
	if len(index.byISBN)+len(index.byTitle)+len(index.byLooseTitle)+len(index.byEndpoint) == 0 {
		return nil
	}

	var positions []int
	bucketCount := 0
	add := func(bucket []int) {
		if len(bucket) == 0 {
			return
		}
		switch bucketCount {
		case 0:
			// The sole bucket is already sorted and deduplicated.
			positions = bucket
		case 1:
			combined := make([]int, 0, len(positions)+len(bucket))
			combined = append(combined, positions...)
			combined = append(combined, bucket...)
			positions = combined
		default:
			positions = append(positions, bucket...)
		}
		bucketCount++
	}
	for key := range work.isbns {
		add(index.byISBN[key])
	}
	for key := range work.titleKeys {
		add(index.byTitle[key])
	}
	for key := range work.looseTitleKeys {
		add(index.byLooseTitle[key])
	}
	if len(index.byEndpoint) > 0 && aliases.count > 0 {
		aliases.visitNeighbors(work, func(endpoint identityKey) bool {
			add(index.byEndpoint[endpoint])
			return false
		})
	}
	if bucketCount <= 1 {
		return positions
	}
	slices.Sort(positions)
	return slices.Compact(positions)
}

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
	rows := 0
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errReading
		}
		if rows >= maxReadingEvents {
			return errReading
		}
		rows++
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
			key := titleKey(title) + "\x00" + authorKey(author)
			e.Rating, err = strconv.Atoi(get("rating"))
			if err != nil || e.Rating < 1 || e.Rating > 5 || seen[key] {
				return errReading
			}
			seen[key] = true
		}
		if date != "" {
			d, err := time.Parse("1/2/2006", date)
			if err != nil || d.Year() < 1 || d.Year() > 9999 {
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
