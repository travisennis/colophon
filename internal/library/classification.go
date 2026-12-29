package library

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/travisennis/colophon/internal/bookagent"
	"github.com/travisennis/colophon/internal/config"
	"github.com/travisennis/colophon/internal/epub"
)

// WithConfigFile enables optional book-agent data sources. Source paths
// and reading visibility are live. Server settings are resolved by the CLI at startup.
func WithConfigFile(path string) Option {
	return func(c *openConfig) { c.configFile = path }
}

// overlayState is the private cache metadata needed to preserve the visible
// overlay projection's timestamps across warm starts. It never contains
// classification rows or reading records; those remain sourced from live files.
type overlayState struct {
	Generation     int64
	Digest         [32]byte
	CatalogUpdated time.Time
	Books          map[string]overlayBookState
}

type overlayBookState struct {
	Digest  [32]byte
	Updated time.Time
}

type classifications struct {
	reading          readingSource
	configFile, path string
	table            *bookagent.Table
	accepted         os.FileInfo
	candidate        [32]byte
	lastError        string
	baseline, saved  *overlayState
	metadataDeferred bool
	applied          *appliedOverlay
}

// appliedOverlay records the sources and visible projection of the last slow
// apply so an unchanged rescan can reuse its book slice and overlay fields.
type appliedOverlay struct {
	generation         int64
	baseCatalogUpdated time.Time
	table              *bookagent.Table
	readingCfg         config.Reading
	readingRecords     *bookagent.Records
	readingProjected   *readingProjection
	bookCount          int
	catalogUpdated     time.Time
	overlayDigest      [32]byte
	readingShelves     []Shelf
	hasReading         bool
	classified         bool
	pendingState       *overlayState
}

func newClassifications(configFile string, baseline *overlayState) classifications {
	return classifications{configFile: configFile, baseline: baseline, saved: baseline}
}

// Read two identical copies on successive polls before accepting edits.
// Explicitly disabling or switching a source never retains the old table.
func (s *classifications) poll(initial bool, out io.Writer) bool {
	if s.configFile == "" {
		return false
	}
	old := s.table
	cfg, err := config.Load(s.configFile)
	if config.IsNotExist(err) {
		err = nil
	}
	readingChanged := s.reading.poll(cfg.Reading, initial, out)
	if err == nil {
		err = s.refresh(cfg, initial)
	} else {
		err = errors.New("invalid configuration")
	}
	message := ""
	if err != nil {
		s.candidate = [32]byte{}
		message = err.Error()
	}
	if err == nil && s.candidate != ([32]byte{}) {
		return readingChanged || old != s.table
	}
	if message != s.lastError {
		if message != "" {
			_, _ = fmt.Fprintf(out, "classifications deferred: %s\n", message)
		} else {
			_, _ = fmt.Fprintln(out, "classification source recovered")
		}
		s.lastError = message
	}
	return readingChanged || old != s.table
}

func (s *classifications) refresh(cfg config.Config, initial bool) error {
	if s.path != cfg.LibraryCSV {
		s.path = cfg.LibraryCSV
		s.table = nil
		s.accepted = nil
		s.candidate = [32]byte{}
	}
	if s.path == "" {
		return nil
	}
	info, err := os.Stat(s.path)
	if err != nil {
		return errors.New("classification file unavailable")
	}
	// Skip unchanged contents when the filesystem supplies high-resolution
	// change times. An edit can preserve the file length and modification time.
	if unchangedOverlay(s.accepted, info) {
		s.candidate = [32]byte{}
		return nil
	}
	data, err := bookagent.Read(s.path)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	if s.table != nil && digest == s.table.Digest {
		s.accepted = info
		s.candidate = [32]byte{}
		return nil
	}
	if !initial && digest != s.candidate {
		s.candidate = digest
		return nil
	}
	next, err := bookagent.Parse(data)
	if err != nil {
		return err
	}
	s.table = next
	s.accepted = info
	s.candidate = [32]byte{}
	return nil
}

// Build a presentation snapshot from the unmodified EPUB generation. Never
// feed classified rows back into the SQLite cache or source reconciliation.
func (s *classifications) apply(base, previous *Library, out io.Writer) *Library {
	if base == nil || s.configFile == "" {
		return base
	}
	if view := s.reuse(base, previous, out); view != nil {
		return view
	}
	view := *base
	view.books = slices.Clone(base.books)
	matched, conflicts := 0, 0
	for i := range view.books {
		p := &view.books[i].pub
		if s.table != nil {
			if c, ok := s.table.Rows[p.Filename]; ok {
				matched++
				p.Classification = &c
				p.Search.Text += "\n" + NormalizeText(strings.Join([]string{c.Kind, strings.Join(c.Genres, " "), c.Form, c.LengthClass, c.Series, c.WorkKey}, " "))
				if len(p.Conflicts()) != 0 {
					conflicts++
				}
			}
		}
	}
	view.overlayDigest = visibleClassificationDigest(view.books)
	s.reading.apply(&view)

	var baseline overlayState
	hasBaseline := false
	if previous != nil {
		baseline = overlayState{
			Generation:     previous.generation,
			Digest:         previous.overlayDigest,
			CatalogUpdated: previous.catalogUpdated,
		}
		hasBaseline = true
	} else if s.baseline != nil {
		baseline = *s.baseline
		hasBaseline = true
	}
	overlayChanged := hasBaseline && baseline.Digest != view.overlayDigest
	changed := !hasBaseline || overlayChanged || baseline.Generation != base.generation

	// Overlay freshness follows the scan clock, never classification or reading
	// source timestamps. Only a visible projection change advances it.
	when := base.catalogUpdated
	if hasBaseline && baseline.CatalogUpdated.After(when) {
		when = baseline.CatalogUpdated
	}
	if overlayChanged {
		var now time.Time
		if base.config.now != nil {
			now = base.config.now().UTC()
		}
		when = nextChangeTime(when, now)
	}
	if hasBaseline && changed && !when.After(baseline.CatalogUpdated) {
		when = baseline.CatalogUpdated.Add(time.Nanosecond)
	}
	view.catalogUpdated = when

	for i := range view.books {
		p := &view.books[i].pub
		if previous != nil {
			if j, ok := previous.byID[p.ID]; ok {
				prior := &previous.books[j].pub
				if !reflect.DeepEqual(p.Classification, prior.Classification) || !reflect.DeepEqual(p.Reading, prior.Reading) {
					p.Updated = when
				} else if prior.Updated.After(p.Updated) {
					p.Updated = prior.Updated
				}
				continue
			}
		} else if s.baseline != nil {
			digest := overlayBookDigest(p)
			if prior, ok := s.baseline.Books[p.ID]; ok {
				if prior.Digest == digest {
					if prior.Updated.After(p.Updated) {
						p.Updated = prior.Updated
					}
				} else {
					p.Updated = when
				}
			} else if digest != ([32]byte{}) {
				p.Updated = when
			}
			continue
		}
		if p.Classification != nil || p.Reading != nil {
			p.Updated = when
		}
	}
	view.classified = matched > 0

	state := &overlayState{
		Generation:     base.generation,
		Digest:         view.overlayDigest,
		CatalogUpdated: view.catalogUpdated,
	}
	for i := range view.books {
		p := &view.books[i].pub
		digest := overlayBookDigest(p)
		if digest == ([32]byte{}) && p.Updated.Equal(base.books[i].pub.Updated) {
			continue
		}
		if state.Books == nil {
			state.Books = make(map[string]overlayBookState)
		}
		state.Books[p.ID] = overlayBookState{Digest: digest, Updated: p.Updated}
	}
	persisted := true
	if base.cache != nil {
		if reflect.DeepEqual(s.saved, state) {
			s.saved = state
		} else {
			persisted = s.persistOverlayState(base, state, out)
		}
	}
	s.applied = &appliedOverlay{
		generation:         base.generation,
		baseCatalogUpdated: base.catalogUpdated,
		table:              s.table,
		readingCfg:         s.reading.cfg,
		readingRecords:     s.reading.records,
		readingProjected:   s.reading.projected,
		bookCount:          len(base.books),
		catalogUpdated:     view.catalogUpdated,
		overlayDigest:      view.overlayDigest,
		readingShelves:     slices.Clone(view.readingShelves),
		hasReading:         view.hasReading,
		classified:         view.classified,
	}
	if !persisted {
		s.applied.pendingState = state
	}

	if changed && s.table != nil {
		_, _ = fmt.Fprintf(out, "classifications: %d matched, %d unmatched rows, %d books with conflicts\n", matched, len(s.table.Rows)-matched, conflicts)
	}
	return &view
}

// reuse returns a new snapshot wrapper around the previous overlay projection
// when neither the committed EPUB generation nor the accepted overlay sources
// or view-visible projection have changed. This preserves watchers seeing a
// publication for each completed scan while avoiding book cloning, digesting,
// reading projection work, and per-book overlay comparisons.
func (s *classifications) reuse(base, previous *Library, out io.Writer) *Library {
	a := s.applied
	if a == nil || previous == nil || base.generation != a.generation || previous.generation != a.generation {
		return nil
	}
	if !base.catalogUpdated.Equal(a.baseCatalogUpdated) || len(base.books) != a.bookCount || len(previous.books) != a.bookCount {
		return nil
	}
	if s.table != a.table || s.reading.cfg != a.readingCfg || s.reading.records != a.readingRecords || s.reading.projected != a.readingProjected {
		return nil
	}
	if previous.overlayDigest != a.overlayDigest || previous.hasReading != a.hasReading || previous.classified != a.classified || !previous.catalogUpdated.Equal(a.catalogUpdated) {
		return nil
	}
	if !slices.Equal(previous.readingShelves, a.readingShelves) {
		return nil
	}
	if a.pendingState != nil && base.cache != nil {
		if s.persistOverlayState(base, a.pendingState, out) {
			a.pendingState = nil
		}
	}
	view := *base
	view.books = previous.books
	view.overlayDigest = previous.overlayDigest
	view.readingShelves = previous.readingShelves
	view.hasReading = previous.hasReading
	view.classified = previous.classified
	view.catalogUpdated = previous.catalogUpdated
	return &view
}

func (s *classifications) persistOverlayState(base *Library, state *overlayState, out io.Writer) bool {
	if err := base.cache.saveOverlayState(state); err != nil {
		if !s.metadataDeferred && out != nil {
			_, _ = fmt.Fprintln(out, "overlay metadata deferred")
		}
		s.metadataDeferred = true
		return false
	}
	if s.metadataDeferred && out != nil {
		_, _ = fmt.Fprintln(out, "overlay metadata recovered")
	}
	s.metadataDeferred = false
	s.saved = state
	return true
}

func overlayBookDigest(p *Publication) [32]byte {
	if p.Classification == nil && p.Reading == nil {
		return [32]byte{}
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(p.Classification)
	_ = enc.Encode(p.Reading)
	var digest [32]byte
	copy(digest[:], h.Sum(nil))
	return digest
}

// visibleClassificationDigest hashes the parsed classifications matched to
// visible books only. Raw CSV formatting, row order, and unmatched rows do not
// affect catalog validators or change timestamps.
func visibleClassificationDigest(books []entry) [32]byte {
	h := sha256.New()
	enc := json.NewEncoder(h)
	matched := false
	for i := range books {
		p := &books[i].pub
		if p.Classification == nil {
			continue
		}
		matched = true
		_ = enc.Encode(p.ID)
		_ = enc.Encode(p.Classification)
	}
	if !matched {
		return [32]byte{}
	}
	var digest [32]byte
	copy(digest[:], h.Sum(nil))
	return digest
}

// ClassificationDigest includes classification data and only the visible
// projection of reading records, independent of source file timestamps.
func (l *Library) ClassificationDigest() [32]byte { return l.overlayDigest }

func (l *Library) Classified() bool { return l.classified }

// ShelfSeries preserves the embedded values on Publication.Series. An
// explicit index applies to its named series or the primary EPUB series.
func (p *Publication) ShelfSeries() []epub.Series {
	c := p.Classification
	if c == nil || c.Series == "" && c.SeriesIndex == "" {
		return p.Series
	}
	m := epub.Series{Name: c.Series, Type: "series", Source: "book-agent"}
	for _, embedded := range p.Series {
		if embedded.Type != "" && !strings.EqualFold(embedded.Type, "series") {
			continue
		}
		if c.Series == "" || strings.EqualFold(embedded.Name, c.Series) {
			m = embedded
			break
		}
	}
	if m.Name == "" {
		return p.Series
	}
	if c.SeriesIndex != "" {
		m.PositionRaw = c.SeriesIndex
		m.Position, _ = strconv.ParseFloat(c.SeriesIndex, 64)
		m.HasPosition = true
	}
	return []epub.Series{m}
}

func (p *Publication) Conflicts() []string {
	c := p.Classification
	if c == nil {
		return nil
	}
	var result []string
	if d := p.PublicationDate; d != nil && d.Year > 0 && c.FirstPublishYear > 0 && d.Year != c.FirstPublishYear {
		result = append(result, fmt.Sprintf("Publication year · EPUB %d, book-agent %d", d.Year, c.FirstPublishYear))
	}
	selected := p.ShelfSeries()
	if len(selected) == 0 || c.Series == "" && c.SeriesIndex == "" {
		return result
	}
	m := selected[0]
	var original string
	for _, e := range p.Series {
		if e.Type != "" && !strings.EqualFold(e.Type, "series") {
			continue
		}
		if original == "" {
			original = e.Name
		}
		if strings.EqualFold(e.Name, m.Name) {
			if e.HasPosition && m.HasPosition && e.Position != m.Position {
				result = append(result, fmt.Sprintf("Series position · EPUB %s, book-agent %s", e.PositionRaw, m.PositionRaw))
			}
			return result
		}
	}
	if original != "" {
		result = append(result, fmt.Sprintf("Series · EPUB %s, book-agent %s", original, m.Name))
	}
	return result
}

func unchangedOverlay(prior, info os.FileInfo) bool {
	if prior == nil || info == nil || !os.SameFile(info, prior) || info.Size() != prior.Size() || !info.ModTime().Equal(prior.ModTime()) {
		return false
	}
	before, _ := fileChangeTime(prior)
	after, known := fileChangeTime(info)
	return known && after.Nanosecond() != 0 && before.Equal(after)
}
