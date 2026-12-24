package library

import (
	"testing"

	"github.com/travisennis/colophon/internal/epub"
)

func FuzzNormalizeText(f *testing.F) {
	f.Add("Émile Zola")
	f.Add("Pride & Prejudice")
	f.Add("Straße")
	f.Add("")
	f.Fuzz(func(t *testing.T, value string) {
		if len(value) > 4096 {
			return
		}
		NormalizeText(value)
	})
}

func FuzzBuildSearchInputs(f *testing.F) {
	f.Add("Title", "Author", "978-0-14-143951-8", "book.epub")
	f.Fuzz(func(t *testing.T, title, person, identifier, filename string) {
		if len(title)+len(person)+len(identifier)+len(filename) > 8192 {
			return
		}
		pub := Publication{
			Title:       title,
			Creators:    []string{person},
			Filename:    filename,
			Subjects:    []string{person},
			Identifiers: []epub.Identifier{{Value: identifier}},
			Series:      []epub.Series{{Name: title}},
		}
		buildSearchInputs(&pub)
	})
}
