// Package web projects public metadata into a paged catalog. Keep the HTTP
// payload separate from Publication, which includes private source details.
package web

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/url"
	"strconv"
	"strings"

	"github.com/travisennis/colophon/internal/bookagent"
	"github.com/travisennis/colophon/internal/library"
)

//go:embed *.html *.css *.js
var assets embed.FS

var layout = template.Must(template.New("catalog.html").Funcs(template.FuncMap{
	"join": strings.Join,
	"size": func(n int64) string {
		if n < 1<<20 {
			return fmt.Sprintf("%.0f KB", float64(n)/1024)
		}
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	},
}).ParseFS(assets, "catalog.html"))

func Asset(name string) ([]byte, error) { return assets.ReadFile(name) }

type Link struct {
	Name  string `json:"name"`
	URL   string `json:"url"`
	Count int    `json:"count,omitempty"`
}

type Book struct {
	Reading                  *library.Reading          `json:"reading,omitempty"`
	Classification           *bookagent.Classification `json:"classification,omitempty"`
	Conflicts                []string                  `json:"conflicts,omitempty"`
	EmbeddedSeries           []string                  `json:"embeddedSeries,omitempty"`
	Genres                   []Link                    `json:"-"`
	Kind, Form, Length, Year *Link                     `json:"-"`
	ID                       string                    `json:"id"`
	Title                    string                    `json:"title"`
	TitleFallback            bool                      `json:"titleFallback,omitempty"`
	Authors                  []string                  `json:"authors"`
	Translators              []string                  `json:"translators,omitempty"`
	URL                      string                    `json:"url"`
	Thumbnail                string                    `json:"thumbnail,omitempty"`
	Cover                    string                    `json:"cover,omitempty"`
	Download                 string                    `json:"download,omitempty"`
	Size                     int64                     `json:"size"`
	Published                string                    `json:"published,omitempty"`
	Description              string                    `json:"description,omitempty"`
	DescriptionSource        string                    `json:"descriptionSource,omitempty"`
	Publishers               []string                  `json:"publishers,omitempty"`
	Languages                []string                  `json:"languages,omitempty"`
	Identifiers              []string                  `json:"identifiers,omitempty"`
	Subjects                 []Link                    `json:"subjects,omitempty"`
	Series                   []Link                    `json:"series,omitempty"`
	AuthorLinks              []Link                    `json:"-"`
}

type Catalog struct {
	Personal             []Link        `json:"readingShelves,omitempty"`
	ShowLastRead         bool          `json:"-"`
	Facets               []Link        `json:"facets,omitempty"`
	Page                 int           `json:"page"`
	Pages                int           `json:"pages"`
	Limit                int           `json:"limit"`
	Total                int           `json:"total"`
	Books                []Book        `json:"books"`
	Groups               []Link        `json:"groups,omitempty"`
	Next                 string        `json:"next,omitempty"`
	Previous             string        `json:"previous,omitempty"`
	Title                string        `json:"title"`
	Query                library.Query `json:"-"`
	Detail               *Book         `json:"-"`
	Back, Clear, Reverse string        `json:"-"`
}

func href(q library.Query) string {
	v := url.Values{}
	if q.Shelf != library.Books {
		v.Set("shelf", string(q.Shelf))
	}
	if q.GroupID != "" {
		v.Set("group", q.GroupID)
	}
	if q.Sort != "" {
		v.Set("sort", q.Sort)
	}
	if q.Reverse {
		v.Set("reverse", "1")
	}
	if q.Text != "" {
		v.Set("q", q.Text)
	}
	if q.Limit != library.DefaultLimit {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Page > 1 {
		v.Set("page", strconv.Itoa(q.Page))
	}
	if len(v) == 0 {
		return "/"
	}
	return "/?" + v.Encode()
}

func group(s library.Shelf, name string) Link {
	return Link{Name: name, URL: href(library.Query{Shelf: s, GroupID: library.GroupID(s, name), Limit: library.DefaultLimit, Page: 1})}
}

func card(p library.Publication) Book {
	base := "/books/" + url.PathEscape(p.ID)
	b := Book{Reading: p.Reading, Classification: p.Classification, ID: p.ID, Title: p.Title, TitleFallback: p.TitleFallback, Authors: append([]string{}, p.Authors()...), URL: base, Size: p.Size}
	for _, person := range p.People {
		if person.RoleLabel() == "translator" {
			b.Translators = append(b.Translators, person.Name)
		}
	}
	if p.PublicationDate != nil {
		b.Published = p.PublicationDate.Format()
	}
	if !p.Stale {
		b.Download = base + "/download"
		if p.Cover != nil {
			b.Thumbnail = base + "/thumbnail"
			b.Cover = base + "/cover"
		}
	}
	return b
}

func Detail(p library.Publication, q library.Query) Catalog {
	b := card(p)
	b.Publishers, b.Languages = p.Publishers, p.Languages
	if p.Description != "" {
		b.Description = p.Description
		b.DescriptionSource = "EPUB"
	}
	for _, name := range b.Authors {
		b.AuthorLinks = append(b.AuthorLinks, group(library.Authors, name))
	}
	for _, id := range p.Identifiers {
		b.Identifiers = append(b.Identifiers, id.Value)
	}
	for _, subject := range p.Subjects {
		b.Subjects = append(b.Subjects, group(library.Subjects, subject))
	}
	if c := p.Classification; c != nil {
		b.Conflicts = p.Conflicts()
		for _, genre := range c.Genres {
			b.Genres = append(b.Genres, group(library.Genres, genre))
		}
		link := func(s library.Shelf, name string) *Link {
			if name == "" {
				return nil
			}
			g := group(s, name)
			return &g
		}
		b.Kind = link(library.Kinds, c.Kind)
		b.Form = link(library.Forms, c.Form)
		b.Length = link(library.Lengths, c.LengthClass)
		if c.FirstPublishYear > 0 {
			b.Year = link(library.Years, strconv.Itoa(c.FirstPublishYear))
		}
		if c.Series != "" || c.SeriesIndex != "" {
			for _, m := range p.Series {
				name := m.Name
				if m.PositionRaw != "" {
					name += " · " + m.PositionRaw
				}
				b.EmbeddedSeries = append(b.EmbeddedSeries, name)
			}
		}
	}
	for _, m := range p.ShelfSeries() {
		if m.Type != "" && !strings.EqualFold(m.Type, "series") {
			continue
		}
		link := group(library.Series, m.Name)
		if m.PositionRaw != "" {
			link.Name += " · " + m.PositionRaw
		}
		b.Series = append(b.Series, link)
	}
	return Catalog{Title: p.Title, Query: q, Back: href(q), Detail: &b}
}

func List(p library.Page) Catalog {
	q := p.Query
	title := map[library.Shelf]string{library.Books: "All books", library.Authors: "Authors", library.Subjects: "Subjects", library.Series: "Series", library.Recent: "Recently added", library.Search: "Search results"}[q.Shelf]
	if q.Shelf.Classification() || q.Shelf.Personal() {
		title = q.Shelf.Label()
	}
	if p.GroupName != "" {
		title = p.GroupName
	}
	c := Catalog{Title: title, Query: q, Page: q.Page, Limit: q.Limit, Pages: p.Pages(), Total: p.Total, Books: []Book{}}
	if p.Classified {
		for _, s := range library.ClassificationShelves() {
			target := library.Query{Shelf: s, Text: q.Text, Limit: q.Limit, Page: 1}
			c.Facets = append(c.Facets, Link{Name: s.Label(), URL: href(target)})
		}
	}
	for _, s := range p.ReadingShelves {
		target := library.Query{Shelf: s, Text: q.Text, Limit: q.Limit, Page: 1}
		c.Personal = append(c.Personal, Link{Name: s.Label(), URL: href(target)})
		if s == library.History {
			c.ShowLastRead = true
		}
	}
	current := href(q)
	for _, pub := range p.Books {
		b := card(pub)
		b.URL += strings.TrimPrefix(current, "/")
		c.Books = append(c.Books, b)
	}
	if q.Page < c.Pages {
		q.Page++
		c.Next = href(q)
		q.Page--
	}
	if q.Page > 1 {
		q.Page--
		c.Previous = href(q)
	}
	q.Page = 1
	for _, g := range p.Groups {
		target := q
		target.GroupID = g.ID
		target.Reverse = false
		c.Groups = append(c.Groups, Link{Name: g.Name, URL: href(target), Count: g.Count})
	}
	q.Reverse = !q.Reverse
	c.Reverse = href(q)
	q.Reverse = p.Query.Reverse
	q.Text = ""
	if q.Shelf == library.Search {
		q.Shelf = library.Books
	}
	c.Clear = href(q)
	if q.GroupID != "" {
		q.Text = p.Query.Text
		q.GroupID, q.Sort, q.Reverse = "", "", false
		c.Back = href(q)
	}
	return c
}

func (c Catalog) Render(api bool) ([]byte, error) {
	if api {
		if c.Detail != nil {
			return json.Marshal(c.Detail)
		}
		// Pagination links for API clients stay on the JSON endpoint.
		if c.Next != "" {
			c.Next = "/api/books" + strings.TrimPrefix(c.Next, "/")
		}
		if c.Previous != "" {
			c.Previous = "/api/books" + strings.TrimPrefix(c.Previous, "/")
		}
		return json.Marshal(c)
	}
	var buf bytes.Buffer
	err := layout.Execute(&buf, c)
	return buf.Bytes(), err
}

var sorts = []struct{ key, name string }{
	{"title", "Title"}, {"author", "Author"}, {"published", "Publication date"},
	{"recent", "Recently added"}, {"last-read", "Last read"}, {"length", "Word count"}, {"position", "Series position"},
}

func (c Catalog) Sorts() []Link {
	q := c.Query
	q.Page = 1
	var options []Link
	for _, item := range sorts {
		if item.key == "last-read" && !c.ShowLastRead {
			continue
		}
		if item.key == "length" && len(c.Facets) == 0 {
			continue
		}
		if item.key == "position" && q.Shelf != library.Series {
			continue
		}
		q.Sort = item.key
		options = append(options, Link{Name: item.name, URL: href(q)})
	}
	return options
}

func (c Catalog) SortName() string {
	for _, item := range sorts {
		if item.key == c.Query.Order() {
			return item.name
		}
	}
	return ""
}
