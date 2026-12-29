package epub

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPlainText(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "entities are decoded after markup removal",
			in:   "Use x &lt; y and y &gt; z to compare.",
			want: "Use x < y and y > z to compare.",
		},
		{
			name: "literal comparisons survive",
			in:   "a < b and b > c",
			want: "a < b and b > c",
		},
		{
			name: "greater-than inside quoted attribute",
			in:   `<p title="a > b">Quoted greater-than</p>`,
			want: "Quoted greater-than",
		},
		{
			name: "less-than inside quoted attribute",
			in:   `<p title="a < b">Quoted less-than</p>`,
			want: "Quoted less-than",
		},
		{
			name: "comment containing greater-than",
			in:   `<p><!-- note > hidden -->Visible</p>`,
			want: "Visible",
		},
		{
			name: "abrupt comment close",
			in:   `before<!-->after`,
			want: "beforeafter",
		},
		{
			name: "script less-than does not swallow following text",
			in:   `<p>Keep <script>if (a < b) { x() }</script>this text.</p>`,
			want: "Keep this text.",
		},
		{
			name: "script tag-like less-than does not swallow following text",
			in:   `<p>Keep <script>if (a <b) { x() }</script>this text.</p>`,
			want: "Keep this text.",
		},
		{
			name: "raw text end tag is case-insensitive",
			in:   `<SCRIPT>if (a < b) x()</SCRIPT>After`,
			want: "After",
		},
		{
			name: "style content is dropped",
			in:   `<style>p > a { color: red; }</style><p>Text</p>`,
			want: "Text",
		},
		{
			name: "unquoted attribute ending in slash is not self-closing",
			in:   `<script src=code.js/>if (a < b) x()</script>After`,
			want: "After",
		},
		{
			name: "block tags separate text",
			in:   `<p>One</p><p>Two<br/>Three</p>`,
			want: "One Two Three",
		},
		{
			name: "existing description example",
			in:   `<p>Hello <b>world</b> &amp; <script>bad()</script>friends</p>`,
			want: "Hello world & friends",
		},
		{
			name: "declaration and processing instruction",
			in:   `<?xml version="1.0"?><!DOCTYPE html><p>Text</p>`,
			want: "Text",
		},
		{
			name: "closed declaration inside description text",
			in:   `Before <!DOCTYPE html>after`,
			want: "Before after",
		},
		{
			name: "unclosed declaration is preserved",
			in:   `Before <!DOCTYPE`,
			want: `Before <!DOCTYPE`,
		},
		{
			name: "unclosed processing instruction is preserved",
			in:   `Before <?xml`,
			want: `Before <?xml`,
		},
		{
			name: "cdata content is kept",
			in:   `<p><![CDATA[a < b & c]]></p>`,
			want: "a < b & c",
		},
		{
			name: "unclosed tag prefix is preserved",
			in:   `before <span`,
			want: "before <span",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := plainText(tc.in); got != tc.want {
				t.Fatalf("plainText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestTitleDisplayOrderUsesEffectivePositions(t *testing.T) {
	titles := []Title{
		{Text: "sequenced two", DisplaySeq: 2},
		{Text: "unsequenced second title"},
		{Text: "sequenced one", DisplaySeq: 1},
		{Text: "unsequenced fourth title"},
		{Text: "sequenced two again", DisplaySeq: 2},
	}
	got := titleDisplayOrder(titles)
	want := []int{2, 0, 1, 4, 3}
	if !slices.Equal(got, want) {
		t.Fatalf("titleDisplayOrder = %v, want %v", got, want)
	}
}

func FuzzPlainText(f *testing.F) {
	for _, seed := range []string{
		"",
		`<p>Hello <b>world</b> &amp; friends</p>`,
		`a < b and b > c`,
		`<p title="a > b">Quoted</p>`,
		`<p><!-- note > hidden -->Visible</p>`,
		`<script>if (a < b) { x() }</script>after`,
		`<style>p > a { color: red; }</style><p>text</p>`,
		`<![CDATA[a < b & c]]>`,
		`before <span`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_ = plainText(s)
	})
}

func TestPlainTextLargePathologicalInputCompletes(t *testing.T) {
	input := strings.Repeat("<", 2<<20) + ">"
	done := make(chan string, 1)
	go func() {
		done <- plainText(input)
	}()
	select {
	case got := <-done:
		if got != input {
			t.Fatalf("plainText changed literal angle brackets: got %d bytes, want %d", len(got), len(input))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("plainText did not finish 2 MiB of '<' within 2s; scanning may be quadratic")
	}
}

func BenchmarkPlainText(b *testing.B) {
	cases := []struct {
		name string
		in   string
	}{
		{name: "plain", in: strings.Repeat("word ", 4096)},
		{name: "unclosed-less-than", in: strings.Repeat("<", 4096)},
		{name: "less-than-with-greater-than", in: strings.Repeat("<", 4096) + ">"},
		{name: "script-raw-text", in: "<script>" + strings.Repeat("if (a < b) {} ", 1024) + "</script>after"},
		{name: "block-markup", in: strings.Repeat("<p>text</p>", 1024)},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = plainText(tc.in)
			}
		})
	}
}
