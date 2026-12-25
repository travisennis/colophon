package library

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/travisennis/colophon/internal/epub"
	"golang.org/x/image/draw"
)

// Bump independently of the metadata extractor when encoding changes.
const (
	thumbnailEdge = 160
	coverEdge     = 720
	jpegQuality   = 85
)

var imageRecipe = fmt.Sprintf("jpeg-v1-%d-%d-q%d", thumbnailEdge, coverEdge, jpegQuality)

type ImageKind string

const (
	CoverImage ImageKind = "cover"
	Thumbnail  ImageKind = "thumbnail"
)

type imageCache struct {
	dir      string
	parent   os.FileInfo
	activity sync.RWMutex
	ready    func() bool
	gate     chan struct{}
	broken   sync.Map // source digest -> bool, shared across live snapshots
}

func newImageCache(dir string) *imageCache {
	parent, _ := os.Lstat(dir)
	dir = filepath.Join(dir, cacheThumbsDirName)
	return &imageCache{
		dir:    dir,
		parent: parent,
		ready:  sync.OnceValue(func() bool { return ensurePrivateDir(dir) == nil }),
		gate:   make(chan struct{}, 1),
	}
}

func (c *imageCache) path(digest [32]byte, kind ImageKind) string {
	return filepath.Join(c.dir, fmt.Sprintf("%x-%s-%s.jpg", digest, imageRecipe, kind))
}

func cachedJPEG(name string) []byte {
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return nil
	}
	f, err := os.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 2<<20))
	if err != nil || !bytes.HasPrefix(b, []byte{0xff, 0xd8}) || !bytes.HasSuffix(b, []byte{0xff, 0xd9}) {
		return nil
	}
	return b
}

// A cache write failure must not prevent delivery of a usable JPEG.
func saveJPEG(name string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".image-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), name)
}

func renderJPEG(src image.Image, edge int) ([]byte, error) {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if longest := max(w, h); longest > edge {
		w = max(1, (w*edge+longest/2)/longest)
		h = max(1, (h*edge+longest/2)/longest)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.BiLinear.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)
	var b bytes.Buffer
	err := jpeg.Encode(&b, dst, &jpeg.Options{Quality: jpegQuality})
	return b.Bytes(), err
}

// Image serves immutable cached bytes even if the original is temporarily
// offline. A miss must pass the same source checks as a download.
func (l *Library) Image(ctx context.Context, id string, kind ImageKind) ([]byte, string, error) {
	i, ok := l.byID[id]
	if !ok || l.books[i].pub.Cover == nil || (kind != CoverImage && kind != Thumbnail) {
		return nil, "", ErrNotFound
	}
	e := &l.books[i]
	digest := e.source.digest
	c := l.images
	c.activity.RLock()
	defer c.activity.RUnlock()
	name := c.path(digest, kind)
	tag := fmt.Sprintf(`"%x-%s-%s"`, digest, imageRecipe, kind)
	disk := c.ready()
	if info, err := os.Lstat(c.dir); err != nil || !info.IsDir() {
		disk = false
	}
	if disk {
		if b := cachedJPEG(name); b != nil {
			return b, tag, nil
		}
	}
	// Limit peak raster memory to a single decode. Recheck after waiting:
	// the first request populates both sizes for all concurrent readers.
	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	if disk {
		if b := cachedJPEG(name); b != nil {
			return b, tag, nil
		}
	}
	if _, bad := c.broken.Load(digest); bad {
		return nil, "", ErrNotFound
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	src, err := l.OpenSource(id)
	if err != nil {
		return nil, "", err
	}
	defer src.Close()
	data, readErr := epub.CoverData(src.File, src.Size, *e.pub.Cover)
	info, err := src.File.Stat()
	if err != nil || !sourceMatches(e.source, info) {
		return nil, "", ErrUnavailable
	}
	if readErr != nil {
		c.broken.Store(digest, true)
		return nil, "", ErrNotFound
	}
	raster, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		c.broken.Store(digest, true)
		return nil, "", ErrNotFound
	}
	var result []byte
	for _, spec := range []struct {
		kind ImageKind
		edge int
	}{{Thumbnail, thumbnailEdge}, {CoverImage, coverEdge}} {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		target := c.path(digest, spec.kind)
		if spec.kind != kind && (!disk || cachedJPEG(target) != nil) {
			continue
		}
		b, err := renderJPEG(raster, spec.edge)
		if err != nil {
			return nil, "", err
		}
		if disk {
			_ = saveJPEG(target, b)
		}
		if spec.kind == kind {
			result = b
		}
	}
	return result, tag, nil
}

// Late decode failures can occur even after a valid header at scan time.
// Suppress the links on response copies, never mutate the snapshot.
func (l *Library) visiblePublication(i int) Publication {
	p := clonePublication(l.books[i].pub)
	if p.Cover != nil && l.images != nil {
		if _, bad := l.images.broken.Load(l.books[i].source.digest); bad {
			p.Cover = nil
		}
	}
	return p
}
