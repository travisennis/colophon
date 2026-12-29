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

// ImageInfo reports whether an image can be served without decoding or
// rendering the cover. Cached is true only when a complete cached JPEG exists,
// in which case Size is its byte length. A non-nil error has the same meaning
// as Image: ErrNotFound for an unknown book, missing cover, or known-broken
// cover, and ErrUnavailable for an unavailable or mismatched source without a
// cached JPEG.
type ImageInfo struct {
	ETag   string
	Cached bool
	Size   int64
}

type imageTarget struct {
	entry  *entry
	digest [32]byte
	path   string
	tag    string
}

func (l *Library) imageTarget(id string, kind ImageKind) (imageTarget, bool) {
	i, ok := l.byID[id]
	if !ok || l.books[i].pub.Cover == nil || (kind != CoverImage && kind != Thumbnail) {
		return imageTarget{}, false
	}
	e := &l.books[i]
	digest := e.source.digest
	return imageTarget{
		entry:  e,
		digest: digest,
		path:   l.images.path(digest, kind),
		tag:    fmt.Sprintf(`"%x-%s-%s"`, digest, imageRecipe, kind),
	}, true
}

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

func (c *imageCache) diskReady() bool {
	disk := c.ready()
	if info, err := os.Lstat(c.dir); err != nil || !info.IsDir() {
		return false
	}
	return disk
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
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, 2<<20))
	if err != nil || !bytes.HasPrefix(b, []byte{0xff, 0xd8}) || !bytes.HasSuffix(b, []byte{0xff, 0xd9}) {
		return nil
	}
	return b
}

// cachedJPEGSize validates the same cached-file frame as cachedJPEG without
// reading the JPEG payload.
func cachedJPEGSize(name string) (int64, bool) {
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 4 || info.Size() > 2<<20 {
		return 0, false
	}
	f, err := os.Open(name)
	if err != nil {
		return 0, false
	}
	defer func() { _ = f.Close() }()
	var frame [4]byte
	if _, err := f.ReadAt(frame[:2], 0); err != nil {
		return 0, false
	}
	if _, err := f.ReadAt(frame[2:], info.Size()-2); err != nil {
		return 0, false
	}
	if !bytes.Equal(frame[:2], []byte{0xff, 0xd8}) || !bytes.Equal(frame[2:], []byte{0xff, 0xd9}) {
		return 0, false
	}
	return info.Size(), true
}

// A cache write failure must not prevent delivery of a usable JPEG.
func saveJPEG(name string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".image-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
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

// ImageWork reports how many cover decode attempts and JPEG render attempts
// this Library has performed. Cached-image hits and metadata-only checks do not
// increment either count.
func (l *Library) ImageWork() (decodes, renders int64) {
	if l == nil || l.imageWork == nil {
		return 0, 0
	}
	return l.imageWork.decodes.Load(), l.imageWork.renders.Load()
}

func (l *Library) noteImageDecode() {
	if l.imageWork != nil {
		l.imageWork.decodes.Add(1)
	}
}

func (l *Library) noteImageRender() {
	if l.imageWork != nil {
		l.imageWork.renders.Add(1)
	}
}

// ImageInfo resolves the current image validator and cache/availability state
// without decoding, resizing, or encoding the cover.
func (l *Library) ImageInfo(ctx context.Context, id string, kind ImageKind) (ImageInfo, error) {
	target, ok := l.imageTarget(id, kind)
	if !ok {
		return ImageInfo{}, ErrNotFound
	}
	c := l.images
	c.activity.RLock()
	defer c.activity.RUnlock()
	disk := c.diskReady()
	if disk {
		if size, ok := cachedJPEGSize(target.path); ok {
			return ImageInfo{ETag: target.tag, Cached: true, Size: size}, nil
		}
	}
	if _, bad := c.broken.Load(target.digest); bad {
		return ImageInfo{}, ErrNotFound
	}
	if err := ctx.Err(); err != nil {
		return ImageInfo{}, err
	}
	if target.entry.pub.Stale {
		return ImageInfo{}, ErrUnavailable
	}
	if err := l.checkSourceMetadata(target.entry.source); err != nil {
		return ImageInfo{}, err
	}
	if src := target.entry.source; !src.changeKnown || src.changeTime.Nanosecond() == 0 {
		opened, err := l.OpenSource(target.entry.pub.ID)
		if err != nil {
			return ImageInfo{}, err
		}
		if err := opened.Close(); err != nil {
			return ImageInfo{}, ErrUnavailable
		}
	}
	return ImageInfo{ETag: target.tag}, nil
}

// ValidateImage confirms that an uncached image's cover is decodable without
// resizing or encoding either JPEG size. It is used for conditional and HEAD
// requests that need the image's 404/503 contract but not its bytes.
func (l *Library) ValidateImage(ctx context.Context, id string, kind ImageKind) (string, error) {
	target, ok := l.imageTarget(id, kind)
	if !ok {
		return "", ErrNotFound
	}
	c := l.images
	c.activity.RLock()
	defer c.activity.RUnlock()
	disk := c.diskReady()
	if disk {
		if _, ok := cachedJPEGSize(target.path); ok {
			return target.tag, nil
		}
	}
	if _, bad := c.broken.Load(target.digest); bad {
		return "", ErrNotFound
	}
	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if disk {
		if _, ok := cachedJPEGSize(target.path); ok {
			return target.tag, nil
		}
	}
	if _, bad := c.broken.Load(target.digest); bad {
		return "", ErrNotFound
	}
	if _, err := l.loadCoverRaster(ctx, target.entry, target.digest, c); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return target.tag, nil
}

func (l *Library) loadCoverRaster(ctx context.Context, e *entry, digest [32]byte, c *imageCache) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	src, err := l.OpenSource(e.pub.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = src.Close() }()
	data, readErr := epub.CoverData(src.File, src.Size, *e.pub.Cover)
	info, err := src.File.Stat()
	if err != nil || !sourceMatches(e.source, info) {
		return nil, ErrUnavailable
	}
	if readErr != nil {
		c.broken.Store(digest, true)
		return nil, ErrNotFound
	}
	l.noteImageDecode()
	raster, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		c.broken.Store(digest, true)
		return nil, ErrNotFound
	}
	return raster, nil
}

// Image serves immutable cached bytes even if the original is temporarily
// offline. A miss must pass the same source checks as a download.
func (l *Library) Image(ctx context.Context, id string, kind ImageKind) ([]byte, string, error) {
	target, ok := l.imageTarget(id, kind)
	if !ok {
		return nil, "", ErrNotFound
	}
	c := l.images
	c.activity.RLock()
	defer c.activity.RUnlock()
	disk := c.diskReady()
	if disk {
		if b := cachedJPEG(target.path); b != nil {
			return b, target.tag, nil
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
		if b := cachedJPEG(target.path); b != nil {
			return b, target.tag, nil
		}
	}
	if _, bad := c.broken.Load(target.digest); bad {
		return nil, "", ErrNotFound
	}
	raster, err := l.loadCoverRaster(ctx, target.entry, target.digest, c)
	if err != nil {
		return nil, "", err
	}
	var result []byte
	for _, spec := range []struct {
		kind ImageKind
		edge int
	}{{Thumbnail, thumbnailEdge}, {CoverImage, coverEdge}} {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		outPath := c.path(target.digest, spec.kind)
		if spec.kind != kind && (!disk || cachedJPEG(outPath) != nil) {
			continue
		}
		l.noteImageRender()
		b, err := renderJPEG(raster, spec.edge)
		if err != nil {
			return nil, "", err
		}
		if disk {
			_ = saveJPEG(outPath, b)
		}
		if spec.kind == kind {
			result = b
		}
	}
	return result, target.tag, nil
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
