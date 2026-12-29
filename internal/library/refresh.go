package library

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

var (
	errPlaceholder     = errors.New("file contents are not local; download the book to this device")
	errRootUnavailable = errors.New("library root unavailable or replaced")
	errConfirmEmpty    = errors.New("empty library awaiting a second scan")
)

// Live publishes one immutable snapshot per successful scan. A caller retains
// the same pointer through an entire HTTP request, including timestamp lookup.
type Live struct {
	current atomic.Pointer[Library]
	verify  chan struct{}
}

func NewLive() *Live { return &Live{verify: make(chan struct{}, 1)} }

// Current returns a borrowed snapshot. Run owns its resources. A nil
// result means the first catalog generation is still pending.
func (v *Live) Current() *Library { return v.current.Load() }

// Verify schedules a complete read of local books. Multiple requests while
// a scan is running result in at most one additional verification pass.
func (v *Live) Verify() {
	select {
	case v.verify <- struct{}{}:
	default:
	}
}

type scanMode struct{ background, confirmEmpty, verify bool }

// Prepared owns validated root and cache resources acquired before startup.
// RunPrepared takes ownership, including when it rejects an invalid
// preparation or interval; Close releases an unused preparation.
type Prepared struct {
	owner *Library
	prev  *cachedGeneration
}

// Prepare validates and opens the library root and private cache without
// scanning. It lets callers finish startup preparation before publishing URLs.
func Prepare(dir string, opts ...Option) (*Prepared, error) {
	owner, prev, err := prepare(dir, opts...)
	if err != nil {
		return nil, err
	}
	return &Prepared{owner: owner, prev: prev}, nil
}

// Close releases resources from Prepare that were not passed to RunPrepared.
func (p *Prepared) Close() error {
	if p == nil || p.owner == nil {
		return nil
	}
	owner := p.owner
	p.owner = nil
	p.prev = nil
	return owner.Close()
}

// Run prepares the library and owns the root and cache lock until cancellation.
// Only this goroutine writes the cache. A delayed tick after system sleep
// triggers a single scan.
func (v *Live) Run(ctx context.Context, dir string, interval time.Duration, out io.Writer, opts ...Option) error {
	if interval <= 0 {
		return errors.New("rescan interval must be positive")
	}
	prepared, err := Prepare(dir, opts...)
	if err != nil {
		return err
	}
	return v.RunPrepared(ctx, prepared, interval, out)
}

// RunPrepared owns the resources from Prepare until cancellation. Only this
// goroutine writes the cache. A delayed tick after system sleep triggers a
// single scan.
func (v *Live) RunPrepared(ctx context.Context, prepared *Prepared, interval time.Duration, out io.Writer) error {
	if interval <= 0 {
		if prepared != nil {
			_ = prepared.Close()
		}
		return errors.New("rescan interval must be positive")
	}
	if prepared == nil || prepared.owner == nil {
		return errors.New("prepared library is required")
	}
	owner, prev := prepared.owner, prepared.prev
	prepared.owner, prepared.prev = nil, nil
	defer owner.Close()
	defer v.current.Store(nil)
	snapshot := func() *Library {
		return &Library{
			sourceOpens: new(atomic.Int64),
			imageWork:   new(imageWorkCounters),
			root:        owner.root, rootPath: owner.rootPath, rootID: owner.rootID,
			config: owner.config, cache: owner.cache, images: owner.images,
		}
	}
	// Only base snapshots participate in source reconciliation. The publisher
	// can replace the view while a long verification is still in flight.
	var base *Library
	overlays := newClassifications(owner.config.configFile, owner.overlayBaseline)
	publish := func(next *Library) {
		base = next
		v.current.Store(overlays.apply(base, v.Current(), out))
	}
	var updates <-chan time.Time
	if overlays.configFile != "" {
		overlays.poll(true, out)
		poll := time.NewTicker(min(interval, time.Second))
		defer poll.Stop()
		updates = poll.C
	}
	refresh := func() {
		if overlays.poll(false, out) && base != nil {
			publish(base)
		}
	}
	if prev != nil {
		warm := snapshot()
		entries := make([]entry, len(prev.editions))
		for i, e := range prev.editions {
			entries[i] = entry{pub: e.pub, source: e.source}
		}
		warm.setEntries(entries, prev.catalogUpdated, prev.number)
		publish(warm)
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	mode := scanMode{background: true}
	var cleanup imageSweep
	defer cleanup.close()
	firstScan := true
	var lastError string
	var warnings []Warning
	for ctx.Err() == nil {
		select {
		case <-v.verify:
			mode.verify = true
		default:
		}
		next := snapshot()
		err := scanWithUpdates(ctx, next, prev, mode, updates, refresh)
		if ctx.Err() != nil {
			return nil
		}
		mode.confirmEmpty = errors.Is(err, errConfirmEmpty)
		if err != nil {
			message := err.Error()
			var pathErr *os.PathError
			if errors.As(err, &pathErr) {
				message = pathErr.Err.Error()
			}
			if message != lastError {
				fmt.Fprintf(out, "scan deferred: %s; retrying\n", message)
			}
			lastError = message
		} else {
			changed := prev == nil || next.generation != prev.number
			prev = next.cached()
			publish(next)
			if lastError != "" {
				fmt.Fprintln(out, "scan recovered")
				lastError = ""
			}
			if !slices.Equal(warnings, next.warnings) {
				for _, w := range next.warnings {
					fmt.Fprintf(out, "warning: %s: %s\n", w.Name, w.Message)
				}
				if len(next.warnings) == 0 {
					fmt.Fprintln(out, "book warnings cleared")
				}
				warnings = next.warnings
			}
			if firstScan || changed || mode.verify {
				firstScan = false
				fmt.Fprintf(out, "scan complete: %d books, %d source opens, %d warnings\n", len(next.books), next.SourceOpens(), len(warnings))
			}
			mode.verify = false
			// Run after publication on the background indexer. No newer scan
			// can commit while we are using this generation's digest set.
			cleanup.run(ctx, next, out)
		}
	wait:
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-v.verify:
				mode.verify = true
				break wait
			case <-tick.C:
				break wait
			case <-updates:
				refresh()
			}
		}
	}
	return nil
}

func (l *Library) cached() *cachedGeneration {
	gen := &cachedGeneration{number: l.generation, catalogUpdated: l.catalogUpdated, rootIdentity: l.rootID, editions: make([]cachedEdition, len(l.books))}
	for i, e := range l.books {
		gen.editions[i] = cachedEdition{pub: e.pub, source: e.source}
	}
	return gen
}

// A directory handle can still point at a renamed or unmounted library.
func (l *Library) rootAvailable() bool {
	info, err := os.Lstat(l.rootPath)
	return err == nil && info.IsDir() && sameRootIdentity(l.rootID, fileIdentity(info))
}

type scanResult struct {
	birth    time.Time
	book     candidate
	warnings []string
	reuse    bool
	err      error
}

// Discovery performs only metadata operations. Archive workers own disjoint
// result slots so warnings and ID assignment retain deterministic name order.
func (l *Library) discover(ctx context.Context, names []string, previous map[string]*cachedEdition, verify bool) ([]scanResult, error) {
	results := make([]scanResult, len(names))
	var jobs []int
	for i, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cur, birth, err := statCandidate(l.root, name)
		results[i].birth = birth
		if err != nil {
			results[i].err = err
			continue
		}
		if pe := previous[name]; !verify && pe != nil && !pe.pub.Stale && fingerprintMatches(pe.source, cur) {
			results[i].reuse = true
			continue
		}
		jobs = append(jobs, i)
	}
	var workers sync.WaitGroup
	var cursor atomic.Int64
	for range min(3, len(jobs)) {
		workers.Go(func() {
			for ctx.Err() == nil {
				n := int(cursor.Add(1)) - 1
				if n >= len(jobs) {
					return
				}
				i := jobs[n]
				r := &results[i]
				r.book, r.warnings, r.err = inspectCandidateWithHook(ctx, l.root, names[i], func() { l.sourceOpens.Add(1) })
			}
		})
	}
	workers.Wait()
	return results, ctx.Err()
}

type cancelReader struct {
	ctx context.Context
	src io.Reader
}

func (r cancelReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(b)
}

func scanWithUpdates(ctx context.Context, next *Library, prev *cachedGeneration, mode scanMode, updates <-chan time.Time, refresh func()) error {
	if updates == nil {
		return next.scan(ctx, prev, mode)
	}
	done := make(chan error, 1)
	go func() { done <- next.scan(ctx, prev, mode) }()
	for {
		select {
		case err := <-done:
			return err
		case <-updates:
			refresh()
		}
	}
}
