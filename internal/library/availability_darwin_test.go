//go:build darwin

package library

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// fakeFileInfo lets Darwin flag and mode cases be tested without constructing
// real cloud files.
type fakeFileInfo struct {
	size int64
	mode os.FileMode
	sys  any
}

func (f fakeFileInfo) Name() string       { return "synthetic.epub" }
func (f fakeFileInfo) Size() int64        { return f.size }
func (f fakeFileInfo) Mode() os.FileMode  { return f.mode }
func (f fakeFileInfo) ModTime() time.Time { return time.Unix(0, 0) }
func (f fakeFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeFileInfo) Sys() any           { return f.sys }

func TestIsPlaceholderDarwinFlagsAndFallback(t *testing.T) {
	const sfDataLess = 0x40000000
	const unrelatedFlag = 0x20000000

	statInfo := func(size, blocks int64, flags uint32) os.FileInfo {
		return fakeFileInfo{
			size: size,
			sys: &syscall.Stat_t{
				Size:   size,
				Blocks: blocks,
				Flags:  flags,
			},
		}
	}

	tests := []struct {
		name string
		info os.FileInfo
		want bool
	}{
		{
			name: "ordinary regular file",
			info: statInfo(2048, 8, 0),
			want: false,
		},
		{
			name: "dataless flag with allocated blocks",
			info: statInfo(2048, 8, sfDataLess),
			want: true,
		},
		{
			name: "dataless flag on empty file",
			info: statInfo(0, 0, sfDataLess),
			want: true,
		},
		{
			name: "dataless flag combined with another flag",
			info: statInfo(1024, 8, sfDataLess|unrelatedFlag),
			want: true,
		},
		{
			name: "unrelated flag does not classify",
			info: statInfo(2048, 8, unrelatedFlag),
			want: false,
		},
		{
			name: "regular file with nonzero size and zero blocks",
			info: statInfo(4096, 0, 0),
			want: true,
		},
		{
			name: "empty regular file with zero blocks",
			info: statInfo(0, 0, 0),
			want: false,
		},
		{
			name: "regular file with zero size and allocated blocks",
			info: statInfo(0, 8, 0),
			want: false,
		},
		{
			name: "directory with nonzero size and zero blocks",
			info: fakeFileInfo{
				size: 64,
				mode: os.ModeDir | 0o755,
				sys:  &syscall.Stat_t{Size: 64, Blocks: 0},
			},
			want: false,
		},
		{
			name: "directory with dataless flag",
			info: fakeFileInfo{
				size: 64,
				mode: os.ModeDir | 0o755,
				sys:  &syscall.Stat_t{Size: 64, Blocks: 0, Flags: sfDataLess},
			},
			want: true,
		},
		{
			name: "symlink with nonzero size and zero blocks",
			info: fakeFileInfo{
				size: 12,
				mode: os.ModeSymlink | 0o777,
				sys:  &syscall.Stat_t{Size: 12, Blocks: 0},
			},
			want: false,
		},
		{
			name: "unexpected Sys type",
			info: fakeFileInfo{size: 4096, sys: "not a stat"},
			want: false,
		},
		{
			name: "nil Sys",
			info: fakeFileInfo{size: 4096},
			want: false,
		},
		{
			name: "nil FileInfo",
			info: nil,
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isPlaceholder(tt.info); got != tt.want {
				t.Fatalf("isPlaceholder() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsPlaceholderDarwinSyntheticSparseAndOrdinary(t *testing.T) {
	dir := t.TempDir()

	ordinaryPath := filepath.Join(dir, "ordinary.epub")
	if err := os.WriteFile(ordinaryPath, []byte("PK\x03\x04 synthetic epub bytes"), 0o600); err != nil {
		t.Fatalf("write ordinary file: %v", err)
	}
	ordinary, err := os.Stat(ordinaryPath)
	if err != nil {
		t.Fatalf("stat ordinary file: %v", err)
	}
	ordinaryStat, ok := ordinary.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("ordinary file Sys() type = %T, want *syscall.Stat_t", ordinary.Sys())
	}
	if ordinaryStat.Size == 0 {
		t.Fatal("ordinary fixture has zero size")
	}
	if ordinaryStat.Blocks == 0 {
		t.Skip("filesystem reports zero allocated blocks for an ordinary file; fallback cannot distinguish it")
	}
	if isPlaceholder(ordinary) {
		t.Fatal("ordinary synthetic file classified as placeholder")
	}

	sparsePath := filepath.Join(dir, "sparse.epub")
	f, err := os.Create(sparsePath)
	if err != nil {
		t.Fatalf("create sparse file: %v", err)
	}
	if err := f.Truncate(1 << 20); err != nil {
		_ = f.Close()
		t.Fatalf("truncate sparse file: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close sparse file: %v", err)
	}
	sparse, err := os.Stat(sparsePath)
	if err != nil {
		t.Fatalf("stat sparse file: %v", err)
	}
	sparseStat, ok := sparse.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("sparse file Sys() type = %T, want *syscall.Stat_t", sparse.Sys())
	}
	if sparseStat.Size == 0 {
		t.Fatal("sparse fixture has zero logical size")
	}
	if sparseStat.Blocks != 0 {
		t.Skipf("filesystem allocated %d blocks for sparse fixture; sparse fallback unavailable", sparseStat.Blocks)
	}
	if !isPlaceholder(sparse) {
		t.Fatal("synthetic sparse file not classified as placeholder")
	}

	emptyPath := filepath.Join(dir, "empty.epub")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatalf("write empty file: %v", err)
	}
	empty, err := os.Stat(emptyPath)
	if err != nil {
		t.Fatalf("stat empty file: %v", err)
	}
	if isPlaceholder(empty) {
		t.Fatal("synthetic empty file classified as placeholder")
	}

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat temp directory: %v", err)
	}
	if isPlaceholder(dirInfo) {
		t.Fatal("synthetic directory classified as placeholder")
	}
}
