package library

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/travisennis/colophon/internal/bookagent"
	"github.com/travisennis/colophon/internal/config"
	"github.com/travisennis/colophon/internal/epub"
)

const (
	Shortlist Shelf = "shortlist"
	Read      Shelf = "read"
	Unread    Shelf = "unread"
	Uncertain Shelf = "uncertain"
	SetAside  Shelf = "set-aside"
	History   Shelf = "history"
)

var personal = []Shelf{Shortlist, Read, Unread, Uncertain, SetAside, History}

func (s Shelf) Personal() bool             { return slices.Contains(personal, s) }
func (l *Library) ReadingShelves() []Shelf { return slices.Clone(l.readingShelves) }

type readingSource struct {
	// Reuse the permitted projection across unchanged EPUB scans. Series
	// counts depend on the classification overlay as well as the generation.
	projected           *readingProjection
	stats               map[string]os.FileInfo
	cfg                 config.Reading
	records             *bookagent.Records
	history             bookagent.EventIndex
	stopped             bookagent.EventIndex
	ratings             bookagent.EventIndex
	accepted, candidate [32]byte
	failed              bool
}

func (s *readingSource) refresh(cfg config.Reading, initial bool) error {
	cfg = cfg.Active()
	if s.cfg != cfg {
		// Fail closed before any I/O on a changed source or visibility policy.
		*s = readingSource{cfg: cfg}
	}
	if cfg.ExposeReading == "" {
		return nil
	}
	files := []struct{ kind, path string }{
		{"history", cfg.HistoryCSV}, {"set-aside", cfg.SetAsideCSV}, {"shortlist", cfg.ShortlistCSV}, {"ratings", cfg.RatingsCSV}, {"aliases", cfg.AliasesJSON},
	}
	stats := make(map[string]os.FileInfo)
	changed := false
	for _, f := range files {
		if f.path == "" {
			continue
		}
		info, err := os.Stat(f.path)
		if err != nil {
			return errors.New("reading source unavailable")
		}
		stats[f.kind] = info
		if !unchangedOverlay(s.stats[f.kind], info) {
			changed = true
		}
	}
	if !changed {
		s.candidate = [32]byte{}
		return nil
	}
	contents := map[string][]byte{}
	h := sha256.New()
	for _, f := range files {
		if f.path == "" {
			continue
		}
		b, err := bookagent.Read(f.path)
		if err != nil {
			return errors.New("reading source unavailable")
		}
		contents[f.kind] = b
		_, _ = fmt.Fprintf(h, "%s:%x", f.kind, sha256.Sum256(b))
	}
	digest := [32]byte(h.Sum(nil))
	if digest == s.accepted {
		s.candidate = [32]byte{}
		s.stats = stats
		return nil
	}
	if !initial && digest != s.candidate {
		s.candidate = digest
		return nil
	}
	records := new(bookagent.Records)
	for kind, data := range contents {
		if err := records.Parse(kind, data); err != nil {
			return errors.New("invalid reading source")
		}
	}
	s.records = records
	s.history = bookagent.NewEventIndex(records.History)
	s.stopped = bookagent.NewEventIndex(records.Stopped)
	s.ratings = bookagent.NewEventIndex(records.Ratings)
	s.projected = nil
	s.stats = stats
	s.accepted = digest
	s.candidate = [32]byte{}
	return nil
}

// CheckReading validates enabled files offline without exposing any records.
func CheckReading(c config.Reading) error {
	var s readingSource
	return s.refresh(c, true)
}

func (s *readingSource) poll(cfg config.Reading, initial bool, out io.Writer) bool {
	old := s.records
	if err := s.refresh(cfg, initial); err != nil {
		s.candidate = [32]byte{}
		if !s.failed {
			_, _ = fmt.Fprintln(out, "reading refresh deferred")
		}
		s.failed = true
	} else if s.candidate == ([32]byte{}) {
		s.failed = false
	}
	return old != s.records
}

// Reading is the complete allowlisted projection for both presentations.
// A completion with an unknown date is represented by an empty string.
type Reading struct {
	Shortlisted  bool     `json:"shortlisted,omitempty"`
	Status       Shelf    `json:"status,omitempty"`
	Stopped      bool     `json:"setAside,omitempty"`
	PossibleStop bool     `json:"possibleSetAside,omitempty"`
	Dates        []string `json:"dates,omitempty"`
	Rating       int      `json:"rating,omitempty"`
	Series       []string `json:"series,omitempty"`
}

func (r *Reading) Has(s Shelf) bool {
	if r == nil {
		return false
	}
	switch s {
	case Shortlist:
		return r.Shortlisted
	case SetAside:
		return r.Stopped
	case History:
		return len(r.Dates) > 0
	case Uncertain:
		return r.Status == Uncertain || (r.PossibleStop && !r.Stopped)
	default:
		return r.Status == s
	}
}

func (r *Reading) Summary() string {
	if r == nil {
		return ""
	}
	var parts []string
	if r.Shortlisted {
		parts = append(parts, "Shortlist")
	}
	if r.Status != "" {
		parts = append(parts, r.Status.Label())
	}
	if r.Stopped {
		parts = append(parts, "Set aside")
	}
	if r.PossibleStop && !r.Stopped {
		parts = append(parts, "Possible set-aside")
	}
	if len(r.Dates) > 0 {
		dates := slices.Clone(r.Dates)
		for i, d := range dates {
			if d == "" {
				dates[i] = "undated"
			}
		}
		parts = append(parts, "Completed "+strings.Join(dates, ", "))
	}
	if r.Rating > 0 {
		parts = append(parts, fmt.Sprintf("%d/5 stars", r.Rating))
	}
	return strings.Join(parts, " · ")
}

func identity(p *Publication) bookagent.Identity {
	var titles, ids []string
	for _, t := range p.Titles {
		titles = append(titles, t.Text)
	}
	if len(titles) == 0 && !p.TitleFallback {
		titles = append(titles, p.Title)
	}
	for _, id := range p.Identifiers {
		ids = append(ids, id.Value)
	}
	return bookagent.NewIdentity(titles, p.Creators, ids)
}

func (s *readingSource) project(p *Publication) *Reading {
	c, t := s.cfg, s.records
	r := Reading{Shortlisted: t.Shortlist[p.Filename]}
	work := identity(p)
	status := Unread
	for _, position := range s.history.Candidates(work, t.Aliases) {
		event := t.History[position]
		switch bookagent.Match(work, event.Work, t.Aliases) {
		case bookagent.Confirmed:
			status = Read
			if c.Enabled("history") {
				r.Dates = append(r.Dates, event.Date)
			}
		case bookagent.Possible:
			if status != Read {
				status = Uncertain
			}
		}
	}
	slices.Sort(r.Dates)
	slices.Reverse(r.Dates)
	if c.HistoryCSV != "" && c.Enabled(string(status)) {
		r.Status = status
	}
	confirmedStop, possibleStop := false, false
	for _, position := range s.stopped.Candidates(work, t.Aliases) {
		event := t.Stopped[position]
		switch bookagent.Match(work, event.Work, t.Aliases) {
		case bookagent.Confirmed:
			confirmedStop = true
		case bookagent.Possible:
			possibleStop = true
		}
	}
	r.Stopped = confirmedStop && c.Enabled("set-aside")
	r.PossibleStop = !confirmedStop && possibleStop && c.Enabled("uncertain")
	for _, position := range s.ratings.Candidates(work, t.Aliases) {
		event := t.Ratings[position]
		if bookagent.Match(work, event.Work, t.Aliases) == bookagent.Confirmed {
			if r.Rating != 0 {
				r.Rating = 0
				break
			}
			r.Rating = event.Rating
		}
	}
	if !r.Shortlisted && r.Status == "" && !r.Stopped && !r.PossibleStop && len(r.Dates) == 0 && r.Rating == 0 {
		return nil
	}
	return &r
}

type readingProjection struct {
	generation             int64
	classification, digest [32]byte
	shelves                []Shelf
	visible                bool
	books                  []*Reading
}

func (s *readingSource) apply(l *Library) {
	if s.records == nil {
		return
	}
	if cached := s.projected; cached != nil && cached.generation == l.generation && cached.classification == l.overlayDigest && len(cached.books) == len(l.books) {
		l.readingShelves, l.hasReading, l.overlayDigest = cached.shelves, cached.visible, cached.digest
		for i, item := range cached.books {
			l.books[i].pub.Reading = item
		}
		return
	}
	projection := &readingProjection{generation: l.generation, classification: l.overlayDigest, books: make([]*Reading, len(l.books))}
	c := s.cfg
	for _, shelf := range personal {
		if !c.Enabled(string(shelf)) {
			continue
		}
		available := c.HistoryCSV != ""
		switch shelf {
		case Shortlist:
			available = c.ShortlistCSV != ""
		case SetAside:
			available = c.SetAsideCSV != ""
		case Uncertain:
			available = available || c.SetAsideCSV != ""
		}
		if available {
			l.readingShelves = append(l.readingShelves, shelf)
		}
	}
	type count struct{ owned, read int }
	counts := map[string]count{}
	for i := range l.books {
		p := &l.books[i].pub
		p.Reading = s.project(p)
		if c.Enabled("read") && c.HistoryCSV != "" {
			seen := map[string]bool{}
			memberships(p, Series, func(name string, _ epub.Series) {
				key := GroupID(Series, name)
				if seen[key] {
					return
				}
				seen[key] = true
				n := counts[key]
				n.owned++
				if p.Reading.Has(Read) {
					n.read++
				}
				counts[key] = n
			})
		}
	}
	// Validators must depend only on what clients can see, never raw input.
	h := sha256.New()
	h.Write(l.overlayDigest[:])
	enc := json.NewEncoder(h)
	_ = enc.Encode(l.readingShelves)
	visible := len(l.readingShelves) > 0
	for i := range l.books {
		p := &l.books[i].pub
		if len(counts) > 0 {
			memberships(p, Series, func(name string, _ epub.Series) {
				n := counts[GroupID(Series, name)]
				if p.Reading == nil {
					p.Reading = &Reading{}
				}
				line := fmt.Sprintf("%s · %d owned · %d read", name, n.owned, n.read)
				if !slices.Contains(p.Reading.Series, line) {
					p.Reading.Series = append(p.Reading.Series, line)
				}
			})
		}
		projection.books[i] = p.Reading
		if p.Reading != nil {
			visible = true
			_ = enc.Encode(p.ID)
			_ = enc.Encode(p.Reading)
		}
	}
	if visible {
		l.hasReading = true
		copy(l.overlayDigest[:], h.Sum(nil))
	}
	projection.shelves, projection.visible, projection.digest = l.readingShelves, visible, l.overlayDigest
	s.projected = projection
}

// HasReading includes ratings-only configurations with no navigation links.
func (l *Library) HasReading() bool { return l.hasReading }
