package library

import (
	"bytes"
	"image"
	"image/jpeg"
	"testing"
)

// Include JPEG decoding and both scales, excluding ZIP and disk I/O.
func BenchmarkCoverPair(b *testing.B) {
	var src bytes.Buffer
	if err := jpeg.Encode(&src, image.NewRGBA(image.Rect(0, 0, 1200, 1800)), nil); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		raster, err := jpeg.Decode(bytes.NewReader(src.Bytes()))
		if err != nil {
			b.Fatal(err)
		}
		for _, edge := range []int{thumbnailEdge, coverEdge} {
			if _, err := renderJPEG(raster, edge); err != nil {
				b.Fatal(err)
			}
		}
	}
}
