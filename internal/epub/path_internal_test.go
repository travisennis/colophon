package epub

import "testing"

func TestResolveHrefNormalizesSafePaths(t *testing.T) {
	cases := []struct {
		name       string
		packageDir string
		href       string
		want       string
	}{
		{name: "root relative", href: "book.opf", want: "book.opf"},
		{name: "package relative", packageDir: "OEBPS", href: "Text/chapter.xhtml", want: "OEBPS/Text/chapter.xhtml"},
		{name: "percent decoded", href: "My%20Book/book%201.opf", want: "My Book/book 1.opf"},
		{name: "dot prefix", href: "./OEBPS/book.opf", want: "OEBPS/book.opf"},
		{name: "double slash", href: "OEBPS//book.opf", want: "OEBPS/book.opf"},
		{name: "contained parent", packageDir: "OEBPS", href: "../Images/cover.jpg", want: "Images/cover.jpg"},
		{name: "dot segments", packageDir: "OEBPS", href: "Text/../chapter.xhtml", want: "OEBPS/chapter.xhtml"},
		{name: "query and fragment", packageDir: "OEBPS", href: "images/cover.jpg?v=2#page", want: "OEBPS/images/cover.jpg"},
		{name: "encoded colon in first segment", href: "chapter%3A1.xhtml", want: "chapter:1.xhtml"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := resolveHref(tc.packageDir, tc.href)
			if !ok || got != tc.want {
				t.Fatalf("resolveHref(%q, %q) = %q, %v; want %q, true", tc.packageDir, tc.href, got, ok, tc.want)
			}
		})
	}
}

func TestResolveHrefRejectsUnsafeReferences(t *testing.T) {
	cases := []struct {
		name       string
		packageDir string
		href       string
	}{
		{name: "empty", href: ""},
		{name: "fragment only", href: "#chapter"},
		{name: "absolute", href: "/OEBPS/book.opf"},
		{name: "encoded absolute", href: "%2FOEBPS/book.opf"},
		{name: "network path", href: "//example.org/book.opf"},
		{name: "parent escape", href: "../escape.opf"},
		{name: "encoded parent escape", href: "%2e%2e/escape.opf"},
		{name: "nested parent escape", packageDir: "OEBPS", href: "../../escape.opf"},
		{name: "backslash", href: "OEBPS\\book.opf"},
		{name: "encoded backslash", href: "OEBPS%5Cbook.opf"},
		{name: "nul", href: "OEBPS/book\x00.opf"},
		{name: "encoded nul", href: "OEBPS/book%00.opf"},
		{name: "http scheme", href: "http://example.org/book.opf"},
		{name: "https scheme", href: "https://example.org/book.opf"},
		{name: "malformed host", href: "https://[::1/book.opf"},
		{name: "malformed escape", href: "http://%zz/book.opf"},
		{name: "scheme with space", href: "https://exa mple.org/book.opf"},
		{name: "data scheme", href: "data:image/png;base64,AAAA"},
		{name: "mailto scheme", href: "mailto:user@example.org"},
		{name: "file scheme", href: "file:///etc/passwd"},
		{name: "javascript scheme", href: "javascript:alert(1)"},
		{name: "digit-leading scheme-like", href: "1chapter:book.opf"},
		{name: "leading colon", href: ":/book.opf"},
		{name: "drive path", href: "C:/books/book.opf"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, ok := resolveHref(tc.packageDir, tc.href); ok {
				t.Fatalf("resolveHref(%q, %q) = %q, true; want rejection", tc.packageDir, tc.href, got)
			}
		})
	}
}
