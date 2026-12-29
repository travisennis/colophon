package epub

import "testing"

func FuzzParsePackage(f *testing.F) {
	f.Add([]byte(`<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title id="t">Title</dc:title><meta refines="#t" property="title-type">main</meta><dc:creator id="c">Author</dc:creator><meta refines="#c" property="role" scheme="marc:relators">aut</meta><dc:date>1895</dc:date><dc:identifier id="uid">urn:uuid:1</dc:identifier><meta property="belongs-to-collection" id="s">Saga</meta><meta refines="#s" property="group-position">2.5</meta></metadata><manifest><item id="c" href="chapter.xhtml" media-type="application/xhtml+xml" properties="nav"/></manifest></package>`))
	f.Add([]byte(`<package><metadata><dc:title>Only title</dc:title></metadata></package>`))
	f.Add([]byte(`<package><metadata><dc:date>bad</dc:date><dc:identifier>1</dc:identifier><meta refines="#x" property="file-as">x</meta></metadata></package>`))
	f.Add([]byte(`<package><metadata>`))
	f.Add([]byte(``))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			return
		}
		_, _, _ = parsePackage(data, "OEBPS/content.opf")
	})
}
