package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func agedFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * imageGrace)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkFiles(t *testing.T, want bool, paths ...string) {
	t.Helper()
	for _, p := range paths {
		_, err := os.Lstat(p)
		if want && err != nil || !want && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("want present=%t for %s, got %v", want, p, err)
		}
	}
}

func cleanupLibrary(t *testing.T) *Library {
	t.Helper()
	l, err := Open(t.TempDir(), WithCacheDir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	if !l.images.ready() {
		t.Fatal("no image directory")
	}
	return l
}

func TestSweepOnlyOldManagedFiles(t *testing.T) {
	l := cleanupLibrary(t)
	var sweep imageSweep
	defer sweep.close()
	dir := l.images.dir
	path := func(n string) string { return filepath.Join(dir, n) }
	orphan := agedFile(t, l.images.path([32]byte{1}, CoverImage))
	temp := agedFile(t, path(".image-123456789"))
	recent := path(".image-999")
	if err := os.WriteFile(recent, nil, 0600); err != nil {
		t.Fatal(err)
	}
	other := cleanupLibrary(t)
	outside := agedFile(t, other.images.path([32]byte{2}, Thumbnail))
	link := l.images.path([32]byte{3}, Thumbnail)
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	sub := path(".image-42")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	keep := []string{outside, link, sub, recent, agedFile(t, path(".image-notes")), agedFile(t, path("cover.jpg")), agedFile(t, orphan+".bak"), agedFile(t, path(strings.Repeat("f", 64)+"-jpeg-v1-notes-cover.jpg"))}
	var log bytes.Buffer
	sweep.run(t.Context(), l, &log)
	checkFiles(t, false, orphan, temp)
	checkFiles(t, true, keep...)
	if log.String() != "image cleanup: 2 files, 8 bytes reclaimed, 0 failures\n" {
		t.Fatal(log.String())
	}
	if err := os.Rename(dir, dir+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other.images.dir, dir); err != nil {
		t.Fatal(err)
	}
	sweep.run(t.Context(), l, &log)
	checkFiles(t, true, outside)
	if strings.Contains(log.String(), dir) {
		t.Fatal("leaked path")
	}
}

func TestSweepBoundedAndRetries(t *testing.T) {
	l := cleanupLibrary(t)
	var sweep imageSweep
	defer sweep.close()
	dir := l.images.dir
	run := func() { sweep.run(t.Context(), l, io.Discard) }
	count := func() int {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}
	for i := range sweepBatch + 5 {
		agedFile(t, filepath.Join(dir, fmt.Sprintf(".image-%d", i)))
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	run()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 && count() != sweepBatch+5 {
		t.Fatal("removed files without write permission")
	}
	sweep.close()
	run()
	if count() != 5 {
		t.Fatalf("expected 5 remaining, got %d", count())
	}
	for range 4 {
		run()
	}
	if count() != 0 {
		t.Fatal("stopped at first batch")
	}
}

func TestSweepProtectsActiveAndIncompleteScans(t *testing.T) {
	l := cleanupLibrary(t)
	var sweep imageSweep
	defer sweep.close()
	run := func() { sweep.run(t.Context(), l, io.Discard) }
	orphan := agedFile(t, l.images.path([32]byte{1}, Thumbnail))
	if err := os.Rename(l.rootPath, l.rootPath+".offline"); err != nil {
		t.Fatal(err)
	}
	run()
	checkFiles(t, true, orphan)
	if err := os.Rename(l.rootPath+".offline", l.rootPath); err != nil {
		t.Fatal(err)
	}
	broken := agedFile(t, filepath.Join(l.rootPath, "broken.epub"))
	if err := l.scan(t.Context(), l.cached(), scanMode{}); err != nil {
		t.Fatal(err)
	}
	run()
	checkFiles(t, true, orphan)
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if err := l.scan(t.Context(), l.cached(), scanMode{}); err != nil {
		t.Fatal(err)
	}
	l.images.activity.RLock()
	run()
	l.images.activity.RUnlock()
	checkFiles(t, true, orphan)
	run()
	checkFiles(t, false, orphan)
}

func TestLiveSweepDuplicatesReplacementAndRestart(t *testing.T) {
	dir, base := t.TempDir(), t.TempDir()
	opt := WithCacheDir(base)
	data := writeInternalBook(t, dir, "one.epub", internalRichBook())
	two := filepath.Join(dir, "two.epub")
	if err := os.WriteFile(two, data, 0600); err != nil {
		t.Fatal(err)
	}
	l, err := Open(dir, opt)
	if err != nil {
		t.Fatal(err)
	}
	if !l.images.ready() {
		t.Fatal("no cache")
	}
	digest := l.books[0].source.digest
	if _, _, err := l.Image(t.Context(), l.books[0].pub.ID, CoverImage); err != nil {
		t.Fatal(err)
	}
	cover := l.images.path(digest, CoverImage)
	thumb := l.images.path(digest, Thumbnail)
	for _, path := range []string{cover, thumb} {
		old := time.Now().Add(-2 * imageGrace)
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	obsolete := agedFile(t, strings.Replace(cover, imageRecipe, "jpeg-v1-80-400-q50", 1))
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(two); err != nil {
		t.Fatal(err)
	}
	live := NewLive()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- live.Run(ctx, dir, time.Hour, io.Discard, opt) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	waitRemoved := func(path string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("image not reclaimed")
	}
	waitRemoved(obsolete)
	checkFiles(t, true, cover, thumb)
	snapshot := live.Current()
	if snapshot.SourceOpens() != 0 || snapshot.Count() != 1 {
		t.Fatal("unexpected source read or duplicate count")
	}
	// Block an actual request on the previous snapshot during replacement.
	started, release := make(chan struct{}), make(chan struct{})
	ready := snapshot.images.ready
	snapshot.images.ready = func() bool {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return ready()
	}
	served := make(chan error, 1)
	go func() {
		_, _, err := snapshot.Image(ctx, snapshot.books[0].pub.ID, CoverImage)
		served <- err
	}()
	select {
	case <-started:
	case err := <-served:
		t.Fatalf("image request returned early: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("image request blocked")
	}
	book := internalRichBook()
	book.Description = "Updated"
	writeInternalBook(t, dir, "one.epub", book)
	live.Verify()
	next := awaitSnapshot(t, live, snapshot)
	live.Verify()
	awaitSnapshot(t, live, next)
	checkFiles(t, true, cover, thumb)
	close(release)
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	live.Verify()
	waitRemoved(cover)
	waitRemoved(thumb)
}

func TestSweepSkipsFailedCommit(t *testing.T) {
	dir, base := t.TempDir(), t.TempDir()
	opt := WithCacheDir(base)
	l, err := Open(dir, opt)
	if err != nil {
		t.Fatal(err)
	}
	if !l.images.ready() {
		t.Fatal("no cache")
	}
	orphan := agedFile(t, l.images.path([32]byte{1}, Thumbnail))
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t, dir, base)
	if _, err := db.Exec("CREATE TRIGGER block BEFORE INSERT ON generations BEGIN SELECT RAISE(ABORT, 'test failure'); END"); err != nil {
		t.Fatal(err)
	}
	writeInternalBook(t, dir, "new.epub", internalRichBook())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	reader, writer := io.Pipe()
	defer func() { _ = reader.Close() }()
	done := make(chan error, 1)
	go func() { done <- NewLive().Run(ctx, dir, time.Hour, writer, opt); _ = writer.Close() }()
	var buf [512]byte
	n, err := reader.Read(buf[:])
	cancel()
	_ = reader.Close()
	if runErr := <-done; runErr != nil {
		t.Fatal(runErr)
	}
	if err != nil || !strings.Contains(string(buf[:n]), "test failure") {
		t.Fatalf("expected failed commit: %q %v", buf[:n], err)
	}
	checkFiles(t, true, orphan)
}
