package epub_test

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/travisennis/colophon/internal/epub"
	"github.com/travisennis/colophon/internal/epub/epubtest"
)

func TestReadResolvesDeclaredPackage(t *testing.T) {
	data, err := epubtest.Build(epubtest.Book{
		Title:       "The Secret & <Story>",
		Creators:    []string{"Ada Lovelace", "Grace & Hopper"},
		Identifier:  "urn:isbn:9780000000000",
		PackagePath: "content/book.opf",
	})
	if err != nil {
		t.Fatal(err)
	}
	pub, warnings, err := epub.Read(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	if pub.Title != "The Secret & <Story>" {
		t.Fatalf("title = %q", pub.Title)
	}
	if len(pub.Creators) != 2 || pub.Creators[0] != "Ada Lovelace" || pub.Creators[1] != "Grace & Hopper" {
		t.Fatalf("creators = %q", pub.Creators)
	}
}

func TestReadMissingTitleIsNotFatal(t *testing.T) {
	data, err := epubtest.Build(epubtest.Book{Creators: []string{"Anonymous"}})
	if err != nil {
		t.Fatal(err)
	}
	pub, warnings, err := epub.Read(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if pub.Title != "" {
		t.Fatalf("title = %q", pub.Title)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if len(pub.Creators) != 1 || pub.Creators[0] != "Anonymous" {
		t.Fatalf("creators = %q", pub.Creators)
	}
}

func TestReadSelectsPackageMediaType(t *testing.T) {
	opf := `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Right Title</dc:title></metadata></package>`
	container := `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles>
<rootfile full-path="cover.jpg" media-type="image/jpeg"/>
<rootfile full-path="OEBPS/book.opf" media-type="application/oebps-package+xml"/>
</rootfiles></container>`
	data := makeZip(t, []zipEntry{
		{name: "META-INF/container.xml", body: container},
		{name: "cover.jpg", body: "not metadata"},
		{name: "OEBPS/book.opf", body: opf},
	})
	pub, warnings, err := epub.Read(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if pub.Title != "Right Title" {
		t.Fatalf("title = %q", pub.Title)
	}
}

func TestReadWarnsOnMultipleRenditions(t *testing.T) {
	opf := `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>First</dc:title></metadata></package>`
	container := `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles>
<rootfile full-path="one.opf" media-type="application/oebps-package+xml"/>
<rootfile full-path="two.opf" media-type="application/oebps-package+xml"/>
</rootfiles></container>`
	data := makeZip(t, []zipEntry{
		{name: "META-INF/container.xml", body: container},
		{name: "one.opf", body: opf},
		{name: "two.opf", body: opf},
	})
	pub, warnings, err := epub.Read(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if pub.Title != "First" {
		t.Fatalf("title = %q", pub.Title)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "multiple") {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestReadRejectsUnsafePackagePath(t *testing.T) {
	data, err := epubtest.Build(epubtest.Book{Title: "Escape", PackagePath: "../escape.opf"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := epub.Read(bytes.NewReader(data), int64(len(data))); err == nil {
		t.Fatal("expected unsafe package path error")
	}
}

func TestReadRejectsMissingAndMalformedContainer(t *testing.T) {
	missing := makeZip(t, []zipEntry{{name: "OEBPS/content.opf", body: "<package/>"}})
	if _, _, err := epub.Read(bytes.NewReader(missing), int64(len(missing))); err == nil {
		t.Fatal("expected missing container error")
	}
	malformed := makeZip(t, []zipEntry{{name: "META-INF/container.xml", body: "<container><rootfiles>"}})
	if _, _, err := epub.Read(bytes.NewReader(malformed), int64(len(malformed))); err == nil {
		t.Fatal("expected malformed container error")
	}
}

func TestReadRejectsMissingMetadata(t *testing.T) {
	container := `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`
	opf := `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf"></package>`
	data := makeZip(t, []zipEntry{
		{name: "META-INF/container.xml", body: container},
		{name: "book.opf", body: opf},
	})
	if _, _, err := epub.Read(bytes.NewReader(data), int64(len(data))); err == nil {
		t.Fatal("expected missing metadata error")
	}
}

func TestReadEnforcesMetadataSizeLimit(t *testing.T) {
	data := makeZip(t, []zipEntry{
		{name: "META-INF/container.xml", body: strings.Repeat(" ", epub.MaxMetadataBytes+1)},
	})
	_, _, err := epub.Read(bytes.NewReader(data), int64(len(data)))
	if err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("err = %v", err)
	}
}

func TestReadResolvesContainerPaths(t *testing.T) {
	const opf = `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Resolved</dc:title></metadata></package>`
	const containerFormat = `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="%s" media-type="application/oebps-package+xml"/></rootfiles></container>`
	cases := []struct {
		name     string
		fullPath string
		entry    string
	}{
		{name: "percent encoded", fullPath: "My%20Book/book%201.opf", entry: "My Book/book 1.opf"},
		{name: "dot prefix", fullPath: "./OEBPS/book.opf", entry: "OEBPS/book.opf"},
		{name: "double slash", fullPath: "OEBPS//book.opf", entry: "OEBPS/book.opf"},
		{name: "dot segment", fullPath: "OEBPS/./book.opf", entry: "OEBPS/book.opf"},
		{name: "contained parent segment", fullPath: "OEBPS/../book.opf", entry: "book.opf"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := makeZip(t, []zipEntry{
				{name: "META-INF/container.xml", body: fmt.Sprintf(containerFormat, tc.fullPath)},
				{name: tc.entry, body: opf},
			})
			pub, warnings, err := epub.Read(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			if len(warnings) != 0 {
				t.Fatalf("warnings = %v", warnings)
			}
			if pub.Title != "Resolved" {
				t.Fatalf("title = %q", pub.Title)
			}
		})
	}
}

func TestReadRejectsUnsafeContainerPaths(t *testing.T) {
	const opf = `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Unsafe</dc:title></metadata></package>`
	const containerFormat = `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="%s" media-type="application/oebps-package+xml"/></rootfiles></container>`
	for _, fullPath := range []string{
		"/OEBPS/book.opf",
		"../escape.opf",
		"%2e%2e/escape.opf",
		"OEBPS/../../escape.opf",
		"OEBPS\\book.opf",
		"OEBPS%5Cbook.opf",
		"OEBPS/book%00.opf",
		"http://example.org/book.opf",
		"https://[::1/book.opf",
		"//example.org/book.opf",
	} {
		t.Run(fullPath, func(t *testing.T) {
			data := makeZip(t, []zipEntry{
				{name: "META-INF/container.xml", body: fmt.Sprintf(containerFormat, fullPath)},
				{name: "book.opf", body: opf},
			})
			if _, _, err := epub.Read(bytes.NewReader(data), int64(len(data))); err == nil || !strings.Contains(err.Error(), "unsafe package path") {
				t.Fatalf("Read with full-path %q error = %v, want unsafe package path", fullPath, err)
			}
		})
	}
}

func TestReadNormalizesAndRejectsManifestPaths(t *testing.T) {
	const container = `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`
	const opfFormat = `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Manifest</dc:title></metadata><manifest><item id="cover" href="%s" media-type="image/jpeg" properties="cover-image"/></manifest></package>`
	readHref := func(t *testing.T, href string) (epub.Publication, []string, error) {
		t.Helper()
		data := makeZip(t, []zipEntry{
			{name: "META-INF/container.xml", body: container},
			{name: "OEBPS/book.opf", body: fmt.Sprintf(opfFormat, href)},
		})
		return epub.Read(bytes.NewReader(data), int64(len(data)))
	}
	for href, want := range map[string]string{
		"./images//cover%201.jpg": "OEBPS/images/cover 1.jpg",
		"../images/cover%201.jpg": "images/cover 1.jpg",
	} {
		t.Run("accept "+href, func(t *testing.T) {
			pub, warnings, err := readHref(t, href)
			if err != nil {
				t.Fatal(err)
			}
			if len(warnings) != 0 {
				t.Fatalf("warnings = %v", warnings)
			}
			if pub.Cover == nil || pub.Cover.Path != want {
				t.Fatalf("cover = %+v, want path %q", pub.Cover, want)
			}
		})
	}
	for _, href := range []string{
		"https://example.org/cover.jpg",
		"https://[::1/cover.jpg",
		"../../escape.jpg",
		"..%2F..%2Fescape.jpg",
		"images%5Ccover.jpg",
		"images/cover%00.jpg",
	} {
		t.Run("reject "+href, func(t *testing.T) {
			pub, warnings, err := readHref(t, href)
			if err != nil {
				t.Fatal(err)
			}
			if pub.Cover != nil {
				t.Fatalf("cover = %+v, want nil", pub.Cover)
			}
			if len(warnings) != 1 || !strings.Contains(warnings[0], "unsafe manifest path") {
				t.Fatalf("warnings = %v", warnings)
			}
		})
	}
}

func TestReadEnforcesEntryCountLimit(t *testing.T) {
	entries := make([]zipEntry, 0, epub.MaxArchiveEntries+1)
	for i := 0; i <= epub.MaxArchiveEntries; i++ {
		entries = append(entries, zipEntry{name: "padding/" + strconv.Itoa(i)})
	}
	data := makeZip(t, entries)
	_, _, err := epub.Read(bytes.NewReader(data), int64(len(data)))
	if err == nil || !strings.Contains(err.Error(), "entries") {
		t.Fatalf("err = %v", err)
	}
}

type zipEntry struct {
	name string
	body string
}

func makeZip(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		header := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		header.Modified = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		w, err := zw.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
