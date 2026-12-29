package library

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func awaitSnapshot(t *testing.T, live *Live, old *Library) *Library {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if current := live.Current(); current != nil && current != old {
			return current
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("snapshot not published")
	return nil
}

func TestWarmRefreshAndCoalescing(t *testing.T) {
	dir, base := t.TempDir(), t.TempDir()
	opt := WithCacheDir(base)
	writeInternalBook(t, dir, "cached.epub", internalRichBook())
	first, err := Open(dir, opt)
	if err != nil {
		t.Fatal(err)
	}
	timestamp := first.CatalogUpdated()
	_ = first.Close()
	live := NewLive()
	ctx, cancel := context.WithCancel(context.Background())
	gate := make(chan struct{})
	reached := make(chan struct{}, 4)
	clock := func() time.Time {
		reached <- struct{}{}
		select {
		case <-gate:
		case <-ctx.Done():
		}
		return time.Now()
	}
	done := make(chan error, 1)
	go func() { done <- live.Run(ctx, dir, time.Hour, io.Discard, opt, WithClock(clock)) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	wait := func() {
		select {
		case <-reached:
		case <-time.After(5 * time.Second):
			t.Fatal("scan did not reach gate")
		}
	}
	wait()
	warm := live.Current()
	if warm == nil || !warm.CatalogUpdated().Equal(timestamp) || len(warm.List()) != 1 {
		t.Fatal("cached snapshot missing during first scan")
	}
	for range 12 {
		live.Verify()
	}
	gate <- struct{}{}
	wait()
	unchanged := live.Current()
	if unchanged == warm || unchanged.SourceOpens() != 0 {
		t.Fatal("regular restart reread an archive")
	}
	gate <- struct{}{}
	verified := awaitSnapshot(t, live, unchanged)
	if verified.SourceOpens() != 1 || !verified.CatalogUpdated().Equal(timestamp) {
		t.Fatal("full verification failed or changed feed")
	}
	select {
	case <-reached:
		t.Error("verification requests did not coalesce")
	case <-time.After(30 * time.Millisecond):
	}
}

func TestRunPreparedReleasesOnInvalidInterval(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	writeInternalBook(t, dir, "one.epub", internalRichBook())
	for _, interval := range []time.Duration{0, -time.Second} {
		prepared, err := Prepare(dir, WithCacheDir(cache))
		if err != nil {
			t.Fatal(err)
		}
		live := NewLive()
		if err := live.RunPrepared(context.Background(), prepared, interval, io.Discard); err == nil {
			t.Fatalf("RunPrepared accepted interval %v", interval)
		}
		if live.Current() != nil {
			t.Fatal("invalid interval published a snapshot")
		}
		if err := prepared.Close(); err != nil {
			t.Fatalf("Close after RunPrepared error: %v", err)
		}
		reopened, err := Prepare(dir, WithCacheDir(cache))
		if err != nil {
			t.Fatalf("prepared resources were not released after interval %v: %v", interval, err)
		}
		if err := reopened.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCanceledRefreshNeverPublishes(t *testing.T) {
	dir, base := t.TempDir(), t.TempDir()
	opt := WithCacheDir(base)
	writeInternalBook(t, dir, "one.epub", internalRichBook())
	live := NewLive()
	ctx, cancel := context.WithCancel(context.Background())
	err := live.Run(ctx, dir, time.Hour, io.Discard, opt, WithClock(func() time.Time { cancel(); return time.Now() }))
	if err != nil || live.Current() != nil {
		t.Fatal("canceled scan published", err)
	}
	l, err := Open(dir, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if l.SourceOpens() != 1 {
		t.Fatal("canceled generation was persisted")
	}
}

func TestEmptyRequiresConfirmation(t *testing.T) {
	dir := t.TempDir()
	writeInternalBook(t, dir, "one.epub", internalRichBook())
	l, err := Open(dir, WithCacheDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	prev := l.cached()
	if err := os.Remove(filepath.Join(dir, "one.epub")); err != nil {
		t.Fatal(err)
	}
	if err := l.scan(context.Background(), prev, scanMode{background: true}); err != errConfirmEmpty {
		t.Fatal(err)
	}
	if len(l.List()) != 1 {
		t.Fatal("cleared on first empty scan")
	}
	if err := l.scan(context.Background(), prev, scanMode{background: true, confirmEmpty: true}); err != nil {
		t.Fatal(err)
	}
	if len(l.List()) != 0 {
		t.Fatal("expected empty")
	}
}
