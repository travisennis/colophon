package library

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub"
	"github.com/travisennis/colophon/internal/epub/epubtest"
)

func TestScanCoverAttemptsBoundedForManyCandidates(t *testing.T) {
	const candidateCount = 2000
	covers := make([]epubtest.CoverSpec, candidateCount)
	for i := range covers {
		covers[i] = epubtest.CoverSpec{
			ID:     fmt.Sprintf("cover-%d", i),
			Path:   fmt.Sprintf("images/cover-%d.jpg", i),
			Method: "cover-image",
			Body:   "not an image",
		}
	}
	data, err := epubtest.Build(epubtest.Book{
		Title:  "Many Covers",
		Covers: covers,
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "many.epub"), data, 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()

	attempts := 0
	cand, warnings, err := inspectCandidateWithHooks(context.Background(), root, "many.epub", nil, func() {
		attempts++
	})
	if err != nil {
		t.Fatal(err)
	}
	if attempts != epub.MaxCoverCandidates {
		t.Fatalf("cover attempts = %d, want %d", attempts, epub.MaxCoverCandidates)
	}
	if cand.pub.Cover != nil {
		t.Fatalf("cover = %+v, want nil", cand.pub.Cover)
	}
	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "cover candidates truncated") {
		t.Fatalf("warnings = %v, want cover truncation warning", warnings)
	}
	if !strings.Contains(joined, "invalid, unsupported or oversized cover") {
		t.Fatalf("warnings = %v, want invalid cover warning", warnings)
	}
}
