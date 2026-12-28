package opds

import (
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/travisennis/colophon/internal/library"
)

const SearchMediaType = "application/opensearchdescription+xml"
const SearchPath = "/opds/search.xml"
const SearchDescription = xml.Header + `<OpenSearchDescription xmlns="http://a9.com/-/spec/opensearch/1.1/">
<ShortName>Colophon</ShortName>
<Description>Search the Colophon library</Description>
<Url type="` + AcquisitionMediaType + `" template="/opds/search?q={searchTerms}"/>
</OpenSearchDescription>`

var titles = map[library.Shelf]string{
	library.Books: "All Books", library.Recent: "Recently Added", library.Authors: "Authors",
	library.Series: "Series", library.Subjects: "Subjects", library.Search: "Search",
}

func MediaType(q library.Query) string {
	if q.Directory() {
		return NavigationMediaType
	}
	return AcquisitionMediaType
}

// Href canonicalizes page defaults while retaining the user's display text.
func Href(q library.Query) string {
	path := navigationPath + "/" + string(q.Shelf)
	if q.GroupID != "" {
		path += "/" + url.PathEscape(q.GroupID)
	}
	v := url.Values{}
	if q.Text != "" {
		v.Set("q", q.Text)
	}
	if q.Sort != "" {
		v.Set("sort", q.Sort)
	}
	if q.Reverse {
		v.Set("reverse", "1")
	}
	if q.Page > 1 {
		v.Set("page", strconv.Itoa(q.Page))
	}
	if q.Limit != library.DefaultLimit {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if len(v) == 0 {
		return path
	}
	return path + "?" + v.Encode()
}

func feedID(q library.Query) string {
	id := "urn:colophon:feed:" + string(q.Shelf)
	if q.GroupID != "" {
		id += ":" + q.GroupID
	}
	if q.Text != "" || q.Sort != "" || q.Reverse {
		q.Page, q.Limit = 1, library.DefaultLimit
		hash := sha256.Sum256([]byte(Href(q)))
		id += fmt.Sprintf(":%x", hash[:16])
	}
	return id
}

func newFeed(id, title, href, media string, updated time.Time) feedXML {
	return feedXML{ID: id, Title: title, Updated: formatTime(updated), Author: authorXML{Name: feedAuthorName},
		Links: []linkXML{
			{Rel: "self", Href: href, Type: media},
			{Rel: "start", Href: navigationPath, Type: NavigationMediaType},
			{Rel: "search", Href: SearchPath, Type: SearchMediaType},
		}}
}

func (f *feedXML) subsection(q library.Query, title, content string) {
	f.Entries = append(f.Entries, entryXML{Title: title, ID: feedID(q), Updated: f.Updated,
		Content: &textXML{Type: "text", Text: content},
		Links:   []linkXML{{Rel: SubsectionRelation, Href: Href(q), Type: MediaType(q)}}})
}

func Navigation(total int, updated time.Time, classified bool, reading ...library.Shelf) ([]byte, error) {
	f := newFeed("urn:colophon:feed:root", feedAuthorName, navigationPath, NavigationMediaType, updated)
	for _, s := range []library.Shelf{library.Books, library.Recent, library.Authors, library.Series, library.Subjects} {
		content := "Browse by " + titles[s]
		if s == library.Books || s == library.Recent {
			content = formatCount(total)
		}
		f.subsection(library.Query{Shelf: s, Page: 1, Limit: library.DefaultLimit}, titles[s], content)
	}
	if classified {
		for _, s := range library.ClassificationShelves() {
			f.subsection(library.Query{Shelf: s, Page: 1, Limit: library.DefaultLimit}, s.Label(), "Browse by book-agent classification")
		}
	}
	for _, s := range reading {
		f.subsection(library.Query{Shelf: s, Page: 1, Limit: library.DefaultLimit}, s.Label(), "Browse "+s.Label())
	}
	return marshalFeed(f)
}

func Feed(p library.Page, updated time.Time) ([]byte, error) {
	q := p.Query
	title := titles[q.Shelf]
	if q.Shelf.Classification() || q.Shelf.Personal() {
		title = q.Shelf.Label()
	}
	parent := navigationPath
	if q.GroupID != "" {
		if p.GroupName != "" {
			title += " — " + p.GroupName
		}
		up := q
		up.GroupID, up.Sort, up.Page, up.Reverse = "", "", 1, false
		parent = Href(up)
	}
	if q.Text != "" {
		title += " — “" + q.Text + "”"
	}
	if q.Sort != "" {
		title += " — sorted by " + q.Sort
	}
	if q.Reverse {
		title += " — reversed"
	}
	media := MediaType(q)
	f := newFeed(feedID(q), title, Href(q), media, updated)
	f.Links = append(f.Links, linkXML{Rel: "up", Href: parent, Type: NavigationMediaType})
	link := func(rel string, n int) {
		target := q
		target.Page = n
		f.Links = append(f.Links, linkXML{Rel: rel, Href: Href(target), Type: media})
	}
	if last := p.Pages(); last > 1 {
		link("first", 1)
		if q.Page > 1 {
			link("previous", q.Page-1)
		}
		if q.Page < last {
			link("next", q.Page+1)
		}
		link("last", last)
	}
	for _, g := range p.Groups {
		target := q
		target.GroupID, target.Page = g.ID, 1
		f.subsection(target, g.Name, formatCount(g.Count))
	}
	for _, book := range p.Books {
		f.Entries = append(f.Entries, bookEntry(book))
	}
	return marshalFeed(f)
}
