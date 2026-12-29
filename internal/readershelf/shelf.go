// Package readershelf creates a deterministic, entirely fictional OPDS shelf.
package readershelf

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"path/filepath"

	"github.com/travisennis/colophon/internal/epub/epubtest"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Write creates the first two pages or adds a single book for live refresh.
// Link a complete file into place without replacing any existing book.
func Write(dir string, added bool) error {
	first, last := 1, 32
	if added {
		first, last = 33, 33
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	for n := first; n <= last; n++ {
		title := fmt.Sprintf("Beacon %02d", n)
		art, err := cover(title)
		if err != nil {
			return err
		}
		data, err := epubtest.Build(epubtest.Book{
			ReaderFixture: true, Title: title, Creators: []string{"Zoë Marin"},
			Identifier:      fmt.Sprintf("urn:uuid:b66c9c46-f2d4-4ffa-9894-%012d", n),
			PackageModified: "2026-01-01T00:00:00Z",
			Subjects:        []string{"Ships & Signals"}, Description: "A short harbor story for testing a reader.",
			Covers: []epubtest.CoverSpec{{Path: "cover.jpg", MediaType: "image/jpeg", Body: art}},
		})
		if err != nil {
			return err
		}
		if err := publish(dir, fmt.Sprintf("beacon-%02d.epub", n), data); err != nil {
			return err
		}
	}
	return nil
}

func publish(dir, name string, data []byte) error {
	f, err := os.CreateTemp(dir, ".beacon-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Link(f.Name(), filepath.Join(dir, name))
}

func cover(title string) (string, error) {
	// A numbered high-contrast lighthouse remains recognizable on e-ink.
	src := image.NewRGBA(image.Rect(0, 0, 100, 150))
	navy := image.NewUniform(color.RGBA{16, 34, 55, 255})
	gold := image.NewUniform(color.RGBA{255, 193, 66, 255})
	box := func(x, y, w, h int, c image.Image) {
		draw.Draw(src, image.Rect(x, y, x+w, y+h), c, image.Point{}, draw.Src)
	}
	box(0, 0, 100, 150, navy)
	for i := 0; i < 34; i++ {
		box(43-i, 55-i/3, 1, 1+2*(i/3), gold)
		box(56+i, 55-i/3, 1, 1+2*(i/3), gold)
	}
	box(45, 51, 10, 9, gold)
	box(42, 47, 16, 3, image.White)
	for i := 0; i < 47; i++ {
		box(45-i/7, 61+i, 10+2*(i/7), 1, image.White)
	}
	box(42, 81, 16, 8, navy)
	box(15, 108, 70, 2, image.White)
	box(24, 114, 52, 1, gold)
	d := font.Drawer{Dst: src, Src: image.White, Face: basicfont.Face7x13, Dot: fixed.P(19, 27)}
	d.DrawString(title)
	dst := image.NewRGBA(image.Rect(0, 0, 600, 900))
	xdraw.NearestNeighbor.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var out bytes.Buffer
	err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 90})
	return out.String(), err
}
