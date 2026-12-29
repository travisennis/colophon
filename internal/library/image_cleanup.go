package library

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	imageGrace = 24 * time.Hour
	sweepBatch = 256
)

var (
	managedJPEG = regexp.MustCompile(`^([0-9a-f]{64})-(jpeg-v[1-9][0-9]*-[1-9][0-9]*-[1-9][0-9]*-q[1-9][0-9]*)-(cover|thumbnail)\.jpg$`)
	// saveJPEG uses os.CreateTemp with a decimal uint32 suffix.
	managedTemp = regexp.MustCompile(`^\.image-[0-9]{1,10}$`)
)

func (l *Library) obsoleteImage(name string) bool {
	if managedTemp.MatchString(name) {
		return true
	}
	m := managedJPEG.FindStringSubmatch(name)
	if m == nil {
		return false
	}
	var digest [32]byte
	// The managed name pattern guarantees exact lowercase hex.
	if _, err := hex.Decode(digest[:], []byte(m[1])); err != nil {
		return false
	}
	_, live := l.imageDigests[digest]
	return !live || m[2] != imageRecipe
}

// Retain the directory cursor between scans, including when a batch
// contains only live images. Never retain a previous generation's keep set.
type imageSweep struct {
	root   *os.Root
	cursor *os.File
}

func (s *imageSweep) close() {
	if s.cursor != nil {
		_ = s.cursor.Close()
	}
	if s.root != nil {
		_ = s.root.Close()
	}
	*s = imageSweep{}
}

func (s *imageSweep) open(c *imageCache) error {
	parent, err := os.Lstat(filepath.Dir(c.dir))
	if err != nil {
		return err
	}
	if c.parent == nil || !parent.IsDir() || !os.SameFile(c.parent, parent) {
		return os.ErrInvalid
	}
	info, err := os.Lstat(c.dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return os.ErrInvalid
	}
	if s.cursor != nil {
		if current, err := s.cursor.Stat(); err == nil && os.SameFile(info, current) {
			return nil
		}
		s.close()
	}
	// Verify the opened directory against Lstat before any enumeration or
	// removal. All child operations are relative to this pinned directory.
	s.root, err = os.OpenRoot(c.dir)
	if err != nil {
		return err
	}
	s.cursor, err = s.root.Open(".")
	if err != nil {
		return err
	}
	current, err := s.cursor.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) {
		return os.ErrInvalid
	}
	return nil
}

func (s *imageSweep) run(ctx context.Context, l *Library, out io.Writer) {
	if l.incomplete || ctx.Err() != nil || !l.rootAvailable() {
		return
	}
	if err := s.open(l.images); err != nil {
		s.close()
		if !errors.Is(err, os.ErrNotExist) {
			_, _ = fmt.Fprintln(out, "image cleanup deferred: cache unavailable")
		}
		return
	}
	names, err := s.cursor.Readdirnames(sweepBatch)
	if err != nil || len(names) < sweepBatch {
		defer s.close()
	}
	if err != nil && !errors.Is(err, io.EOF) {
		_, _ = fmt.Fprintln(out, "image cleanup deferred: directory read failed")
		return
	}
	cutoff := time.Now().Add(-imageGrace)
	var files, failed int
	var bytes int64
	for _, name := range names {
		if ctx.Err() != nil {
			break
		}
		if !l.obsoleteImage(name) {
			continue
		}
		// Older snapshots share this guard. Never wait for an active read
		// or decode, and check age only while writers are excluded.
		if !l.images.activity.TryLock() {
			continue
		}
		n, removed, err := s.removeOld(name, cutoff)
		l.images.activity.Unlock()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			failed++
		}
		if removed {
			files++
			bytes += n
		}
	}
	if files+failed > 0 {
		_, _ = fmt.Fprintf(out, "image cleanup: %d files, %d bytes reclaimed, %d failures\n", files, bytes, failed)
	}
}

func (s *imageSweep) removeOld(name string, cutoff time.Time) (int64, bool, error) {
	info, err := s.root.Lstat(name)
	if err != nil {
		return 0, false, err
	}
	if !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
		return 0, false, nil
	}
	if err := s.root.Remove(name); err != nil {
		return 0, false, err
	}
	return info.Size(), true, nil
}
