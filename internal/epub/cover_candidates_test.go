package epub_test

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/travisennis/colophon/internal/epub"
)

const coverTestContainer = `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`

func readCoverOPF(t *testing.T, opf string) (epub.Publication, []string) {
	t.Helper()
	data := makeZip(t, []zipEntry{
		{name: "mimetype", body: "application/epub+zip"},
		{name: "META-INF/container.xml", body: coverTestContainer},
		{name: "OEBPS/content.opf", body: opf},
	})
	pub, warnings, err := epub.Read(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return pub, warnings
}

func coverOPF(title, manifest, guide, coverMeta string) string {
	var opf strings.Builder
	opf.WriteString(`<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">`)
	fmt.Fprintf(&opf, `<dc:title>%s</dc:title><dc:identifier id="uid">urn:uuid:cover-test</dc:identifier>`, title)
	if coverMeta != "" {
		fmt.Fprintf(&opf, `<meta name="cover" content="%s"/>`, coverMeta)
	}
	opf.WriteString(`</metadata><manifest><item id="chapter" href="chapter.xhtml" media-type="application/xhtml+xml"/>`)
	opf.WriteString(manifest)
	opf.WriteString(`</manifest>`)
	if guide != "" {
		opf.WriteString(`<guide>`)
		opf.WriteString(guide)
		opf.WriteString(`</guide>`)
	}
	opf.WriteString(`</package>`)
	return opf.String()
}

func TestCoverCandidatesDeduplicateByResolvedPath(t *testing.T) {
	manifest := `
<item id="cover-a" href="images/a.jpg" media-type="image/jpeg" properties="cover-image"/>
<item id="cover-dup" href="./images/a.jpg" media-type="image/png" properties="cover-image"/>
<item id="meta-cover" href="images/b.jpg" media-type="image/jpeg"/>
<item id="guide-c" href="images/c.jpg" media-type="image/png"/>`
	guide := `
<reference type="cover" href="images/a.jpg" title="Cover"/>
<reference type="cover-image" href="./images/b.jpg" title="Cover"/>
<reference type="cover" href="images/c.jpg" title="Cover"/>
<reference type="cover" href="./images/c.jpg" title="Cover"/>`

	pub, warnings := readCoverOPF(t, coverOPF("Dedupe", manifest, guide, "meta-cover"))
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	want := []epub.Cover{
		{ID: "cover-a", Path: "OEBPS/images/a.jpg", Href: "images/a.jpg", MediaType: "image/jpeg", Source: "epub3-cover-image"},
		{ID: "meta-cover", Path: "OEBPS/images/b.jpg", Href: "images/b.jpg", MediaType: "image/jpeg", Source: "epub2-cover-id"},
		{ID: "guide-c", Path: "OEBPS/images/c.jpg", Href: "images/c.jpg", MediaType: "image/png", Source: "guide-cover"},
	}
	if !reflect.DeepEqual(pub.CoverCandidates, want) {
		t.Fatalf("cover candidates = %+v, want %+v", pub.CoverCandidates, want)
	}
	if pub.Cover == nil || !reflect.DeepEqual(*pub.Cover, want[0]) {
		t.Fatalf("cover = %+v, want %+v", pub.Cover, want[0])
	}
}

func TestCoverCandidatesCapAndWarning(t *testing.T) {
	uniqueManifest := func(count int) string {
		var manifest strings.Builder
		for i := 0; i < count; i++ {
			fmt.Fprintf(&manifest, `<item id="cover-%d" href="images/%d.jpg" media-type="image/jpeg" properties="cover-image"/>`, i, i)
		}
		return manifest.String()
	}

	t.Run("over cap truncates and warns", func(t *testing.T) {
		pub, warnings := readCoverOPF(t, coverOPF("Many", uniqueManifest(epub.MaxCoverCandidates+5), "", ""))
		if len(pub.CoverCandidates) != epub.MaxCoverCandidates {
			t.Fatalf("candidate count = %d, want %d", len(pub.CoverCandidates), epub.MaxCoverCandidates)
		}
		for i, candidate := range pub.CoverCandidates {
			want := fmt.Sprintf("OEBPS/images/%d.jpg", i)
			if candidate.Path != want || candidate.Source != "epub3-cover-image" {
				t.Fatalf("candidate %d = %+v, want path %q", i, candidate, want)
			}
		}
		if pub.Cover == nil || pub.Cover.Path != "OEBPS/images/0.jpg" {
			t.Fatalf("cover = %+v, want first candidate", pub.Cover)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "cover candidates truncated") {
			t.Fatalf("warnings = %v, want one cover truncation warning", warnings)
		}
	})

	t.Run("at cap does not warn", func(t *testing.T) {
		pub, warnings := readCoverOPF(t, coverOPF("Exact", uniqueManifest(epub.MaxCoverCandidates), "", ""))
		if len(pub.CoverCandidates) != epub.MaxCoverCandidates {
			t.Fatalf("candidate count = %d, want %d", len(pub.CoverCandidates), epub.MaxCoverCandidates)
		}
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
	})

	t.Run("duplicate beyond cap does not warn", func(t *testing.T) {
		manifest := uniqueManifest(epub.MaxCoverCandidates) +
			`<item id="cover-dup" href="./images/0.jpg" media-type="image/jpeg" properties="cover-image"/>`
		pub, warnings := readCoverOPF(t, coverOPF("Duplicate After Cap", manifest, "", ""))
		if len(pub.CoverCandidates) != epub.MaxCoverCandidates {
			t.Fatalf("candidate count = %d, want %d", len(pub.CoverCandidates), epub.MaxCoverCandidates)
		}
		if len(warnings) != 0 {
			t.Fatalf("warnings = %v", warnings)
		}
	})
}

func TestGuideCoverLookupUsesFirstSafeManifestPath(t *testing.T) {
	var manifest strings.Builder
	for i := 0; i < 256; i++ {
		fmt.Fprintf(&manifest, `<item id="unrelated-%d" href="text/%d.xhtml" media-type="application/xhtml+xml"/>`, i, i)
	}
	manifest.WriteString(`<item id="guide-first" href="images/guide.jpg" media-type="image/jpeg"/>`)
	manifest.WriteString(`<item id="guide-second" href="./images/guide.jpg" media-type="image/png"/>`)
	guide := `<reference type="cover" href="./images/guide.jpg" title="Cover"/><reference type="cover-image" href="images/unknown.webp" title="Cover"/>`

	pub, warnings := readCoverOPF(t, coverOPF("Guide", manifest.String(), guide, ""))
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	want := []epub.Cover{
		{ID: "guide-first", Path: "OEBPS/images/guide.jpg", Href: "./images/guide.jpg", MediaType: "image/jpeg", Source: "guide-cover"},
		{ID: "", Path: "OEBPS/images/unknown.webp", Href: "images/unknown.webp", MediaType: "image/webp", Source: "guide-cover"},
	}
	if !reflect.DeepEqual(pub.CoverCandidates, want) {
		t.Fatalf("cover candidates = %+v, want %+v", pub.CoverCandidates, want)
	}
}

func TestCoverCandidatesLargeInputsBounded(t *testing.T) {
	const candidates = 2000
	t.Run("manifest", func(t *testing.T) {
		var manifest strings.Builder
		for i := 0; i < candidates; i++ {
			fmt.Fprintf(&manifest, `<item id="cover-%d" href="images/%d.jpg" media-type="image/jpeg" properties="cover-image"/>`, i, i)
		}
		pub, warnings := readCoverOPF(t, coverOPF("Large Manifest", manifest.String(), "", ""))
		if len(pub.CoverCandidates) != epub.MaxCoverCandidates {
			t.Fatalf("candidate count = %d, want %d", len(pub.CoverCandidates), epub.MaxCoverCandidates)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "cover candidates truncated") {
			t.Fatalf("warnings = %v, want one cover truncation warning", warnings)
		}
	})

	t.Run("guide", func(t *testing.T) {
		var guide strings.Builder
		for i := 0; i < candidates; i++ {
			fmt.Fprintf(&guide, `<reference type="cover" href="images/%d.jpg" title="Cover"/>`, i)
		}
		pub, warnings := readCoverOPF(t, coverOPF("Large Guide", "", guide.String(), ""))
		if len(pub.CoverCandidates) != epub.MaxCoverCandidates {
			t.Fatalf("candidate count = %d, want %d", len(pub.CoverCandidates), epub.MaxCoverCandidates)
		}
		if pub.CoverCandidates[0].Path != "OEBPS/images/0.jpg" || pub.CoverCandidates[0].MediaType != "image/jpeg" {
			t.Fatalf("first guide candidate = %+v", pub.CoverCandidates[0])
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "cover candidates truncated") {
			t.Fatalf("warnings = %v, want one cover truncation warning", warnings)
		}
	})
}
