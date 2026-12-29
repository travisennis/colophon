package epub

import (
	"cmp"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/cases"
)

type rawElement struct {
	Local    string
	Space    string
	ID       string
	Text     string
	Language string
	Attrs    map[string]string
}

func (e rawElement) attr(name string) string {
	return strings.TrimSpace(e.Attrs[name])
}

type rawMeta struct {
	ID       string
	Refines  string
	Property string
	Scheme   string
	Name     string
	Content  string
	Text     string
	Language string
}

func (m rawMeta) value() string {
	if v := strings.TrimSpace(m.Content); v != "" {
		return v
	}
	return strings.TrimSpace(m.Text)
}

type refinement struct {
	Property string
	Value    string
	Scheme   string
	Language string
}

type manifestItem struct {
	ID         string
	Href       string
	MediaType  string
	Properties []string
	Resolved   string
	Safe       bool
}

type guideReference struct {
	Type  string
	Href  string
	Title string
}

type rawCollection struct {
	ID   string
	Name string
}

var seriesGroupFold = cases.Fold()

type seriesGroupKey struct {
	name string
	kind string
}

func normalizedSeriesGroup(name, kind string) seriesGroupKey {
	kind = seriesGroupFold.String(strings.TrimSpace(kind))
	if kind == "" {
		kind = "series"
	}
	return seriesGroupKey{
		name: seriesGroupFold.String(strings.TrimSpace(name)),
		kind: kind,
	}
}

type seriesGroupState struct {
	name          string
	firstPosition float64
	hasPosition   bool
	conflict      bool
}

type warningSet struct {
	messages []string
	dropped  bool
}

type uniqueStrings struct {
	values []string
	seen   map[string]struct{}
}

func (u *uniqueStrings) add(value string) {
	if u.seen == nil {
		u.seen = make(map[string]struct{})
	}
	if _, exists := u.seen[value]; exists {
		return
	}
	u.seen[value] = struct{}{}
	u.values = append(u.values, value)
}

func (w *warningSet) add(message string) {
	if len(w.messages) >= MaxWarnings {
		w.dropped = true
		return
	}
	w.messages = append(w.messages, message)
}

func (w *warningSet) addf(format string, args ...any) {
	if len(w.messages) >= MaxWarnings {
		w.dropped = true
		return
	}
	w.messages = append(w.messages, fmt.Sprintf(format, args...))
}

func (w *warningSet) list() []string {
	if !w.dropped {
		return w.messages
	}
	if MaxWarnings <= 1 {
		return []string{omittedWarningsMessage}
	}
	w.messages[MaxWarnings-1] = omittedWarningsMessage
	return w.messages[:MaxWarnings]
}

func parsePackage(data []byte, packagePath string) (Publication, []string, error) {
	dec, err := newXMLDecoder(data)
	if err != nil {
		return Publication{}, nil, fmt.Errorf("parse package document: %w", err)
	}
	dec.Strict = true

	var pub Publication
	seenRoot := false
	sawMetadata := false
	depth := 0
	packageLang := ""
	var elems []rawElement
	var metas []rawMeta
	var manifest []manifestItem
	var guide []guideReference

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Publication{}, nil, fmt.Errorf("parse package document: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if !seenRoot {
				if t.Name.Local != "package" {
					return Publication{}, nil, fmt.Errorf("package document root is not <package>")
				}
				seenRoot = true
				attrs := collectAttrs(t.Attr)
				pub.PackageVersion = strings.TrimSpace(attrs["version"])
				pub.UniqueIdentifier = strings.TrimSpace(attrs["unique-identifier"])
				packageLang = strings.TrimSpace(attrs["lang"])
				depth = 1
				continue
			}
			depth++
			if depth == 2 {
				switch t.Name.Local {
				case "metadata":
					if sawMetadata {
						if err := dec.Skip(); err != nil {
							return Publication{}, nil, fmt.Errorf("parse package document: %w", err)
						}
					} else {
						var err error
						elems, metas, err = parseMetadata(dec, t, packageLang)
						if err != nil {
							return Publication{}, nil, err
						}
						sawMetadata = true
					}
					depth--
					continue
				case "manifest":
					var err error
					manifest, err = parseManifest(dec)
					if err != nil {
						return Publication{}, nil, err
					}
					depth--
					continue
				case "guide":
					var err error
					guide, err = parseGuide(dec)
					if err != nil {
						return Publication{}, nil, err
					}
					depth--
					continue
				}
			}
		case xml.EndElement:
			depth--
			if seenRoot && depth == 0 {
				goto parsed
			}
		}
	}

parsed:
	if !seenRoot {
		return Publication{}, nil, fmt.Errorf("package document is empty")
	}
	if !sawMetadata {
		return Publication{}, nil, fmt.Errorf("package document has no metadata element")
	}

	warnings := resolvePublication(&pub, elems, metas, manifest, guide, packagePath)
	return pub, warnings, nil
}

func collectAttrs(attrs []xml.Attr) map[string]string {
	out := make(map[string]string, len(attrs))
	for _, a := range attrs {
		if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
			continue
		}
		out[a.Name.Local] = a.Value
	}
	return out
}

func parseMetadata(dec *xml.Decoder, start xml.StartElement, packageLang string) ([]rawElement, []rawMeta, error) {
	metadataLang := strings.TrimSpace(collectAttrs(start.Attr)["lang"])
	baseLang := firstNonEmpty(metadataLang, packageLang)

	var elems []rawElement
	var metas []rawMeta
	activeLang := baseLang
	var wrapperLangs []string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil, nil, fmt.Errorf("unexpected end of metadata element")
		}
		if err != nil {
			return nil, nil, fmt.Errorf("parse package document: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			attrs := collectAttrs(t.Attr)
			explicitLang := strings.TrimSpace(attrs["lang"])
			if isLegacyMetadataWrapper(t.Name.Local) {
				wrapperLangs = append(wrapperLangs, activeLang)
				activeLang = firstNonEmpty(explicitLang, activeLang)
				continue
			}
			text, err := readElementText(dec)
			if err != nil {
				return nil, nil, err
			}
			if t.Name.Local == "meta" && (t.Name.Space == opfNamespace || t.Name.Space == "") {
				metas = append(metas, rawMeta{
					ID:       strings.TrimSpace(attrs["id"]),
					Refines:  strings.TrimSpace(attrs["refines"]),
					Property: strings.TrimSpace(attrs["property"]),
					Scheme:   strings.TrimSpace(attrs["scheme"]),
					Name:     strings.TrimSpace(attrs["name"]),
					Content:  strings.TrimSpace(attrs["content"]),
					Text:     text,
					Language: firstNonEmpty(explicitLang, activeLang),
				})
				continue
			}
			if isDCElement(t.Name.Local) && (t.Name.Space == dcNamespace || t.Name.Space == "") {
				elems = append(elems, rawElement{
					Local:    t.Name.Local,
					Space:    t.Name.Space,
					ID:       strings.TrimSpace(attrs["id"]),
					Text:     text,
					Language: firstNonEmpty(explicitLang, activeLang),
					Attrs:    attrs,
				})
			}
		case xml.EndElement:
			if len(wrapperLangs) == 0 {
				return elems, metas, nil
			}
			activeLang = wrapperLangs[len(wrapperLangs)-1]
			wrapperLangs = wrapperLangs[:len(wrapperLangs)-1]
		}
	}
}

func isLegacyMetadataWrapper(local string) bool {
	return local == "dc-metadata" || local == "x-metadata"
}

// readElementText consumes the remainder of an element and returns its text
// with nested markup discarded.
func readElementText(dec *xml.Decoder) (string, error) {
	depth := 1
	var b strings.Builder
	for depth > 0 {
		tok, err := dec.Token()
		if err == io.EOF {
			return "", fmt.Errorf("parse package document: unexpected end of element")
		}
		if err != nil {
			return "", fmt.Errorf("parse package document: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth > 1 && b.Len() > 0 {
				b.WriteByte(' ')
			}
		case xml.EndElement:
			depth--
			if depth == 1 && b.Len() > 0 {
				b.WriteByte(' ')
			}
		case xml.CharData:
			b.Write(t)
		}
	}
	return b.String(), nil
}

func isDCElement(local string) bool {
	switch local {
	case "title", "creator", "contributor", "date", "identifier",
		"publisher", "language", "subject", "rights", "description":
		return true
	default:
		return false
	}
}

func parseManifest(dec *xml.Decoder) ([]manifestItem, error) {
	var items []manifestItem
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil, fmt.Errorf("unexpected end of manifest element")
		}
		if err != nil {
			return nil, fmt.Errorf("parse package document: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "item" {
				attrs := collectAttrs(t.Attr)
				items = append(items, manifestItem{
					ID:         strings.TrimSpace(attrs["id"]),
					Href:       strings.TrimSpace(attrs["href"]),
					MediaType:  strings.TrimSpace(attrs["media-type"]),
					Properties: strings.Fields(attrs["properties"]),
				})
			}
			if err := dec.Skip(); err != nil {
				return nil, fmt.Errorf("parse package document: %w", err)
			}
		case xml.EndElement:
			return items, nil
		}
	}
}

func parseGuide(dec *xml.Decoder) ([]guideReference, error) {
	var refs []guideReference
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil, fmt.Errorf("unexpected end of guide element")
		}
		if err != nil {
			return nil, fmt.Errorf("parse package document: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "reference" {
				attrs := collectAttrs(t.Attr)
				refs = append(refs, guideReference{
					Type:  strings.TrimSpace(attrs["type"]),
					Href:  strings.TrimSpace(attrs["href"]),
					Title: strings.TrimSpace(attrs["title"]),
				})
			}
			if err := dec.Skip(); err != nil {
				return nil, fmt.Errorf("parse package document: %w", err)
			}
		case xml.EndElement:
			return refs, nil
		}
	}
}

func resolvePublication(pub *Publication, elems []rawElement, metas []rawMeta, manifest []manifestItem, guide []guideReference, packagePath string) []string {
	var warnings warningSet
	packageDir := path.Dir(packagePath)
	if packageDir == "." {
		packageDir = ""
	}

	knownIDs := make(map[string]bool)
	for _, el := range elems {
		if el.ID != "" {
			knownIDs[el.ID] = true
		}
	}
	for _, m := range metas {
		if m.ID != "" {
			knownIDs[m.ID] = true
		}
	}
	for _, item := range manifest {
		if item.ID != "" {
			knownIDs[item.ID] = true
		}
	}

	// Resolve manifest paths relative to the package document.
	manifestIndex := make(map[string]int, len(manifest))
	manifestByPath := make(map[string]int, len(manifest))
	for i := range manifest {
		item := &manifest[i]
		if item.ID != "" {
			if _, exists := manifestIndex[item.ID]; !exists {
				manifestIndex[item.ID] = i
			}
		}
		resolved, ok := resolveHref(packageDir, item.Href)
		item.Resolved = resolved
		item.Safe = ok
		if ok {
			if _, exists := manifestByPath[resolved]; !exists {
				manifestByPath[resolved] = i
			}
		}
		if !ok && item.Href != "" {
			warnings.addf("unsafe manifest path %q", item.Href)
		}
	}

	refs := make(map[string][]refinement)
	var targetOrder []string
	seenTarget := make(map[string]bool)
	for _, m := range metas {
		if m.Refines == "" {
			continue
		}
		target := strings.TrimPrefix(strings.TrimSpace(m.Refines), "#")
		target = strings.TrimSpace(target)
		property := strings.ToLower(strings.TrimSpace(m.Property))
		if target == "" || property == "" {
			warnings.add("incomplete metadata refinement")
			continue
		}
		refs[target] = append(refs[target], refinement{
			Property: property,
			Value:    m.value(),
			Scheme:   m.Scheme,
			Language: m.Language,
		})
		if !seenTarget[target] {
			seenTarget[target] = true
			targetOrder = append(targetOrder, target)
		}
	}
	for _, target := range targetOrder {
		if !knownIDs[target] {
			warnings.addf("refinement target #%s not found", target)
		}
	}

	var calibreName, calibreIndex, calibreTitleSort, coverID, packageModified string
	var collections []rawCollection
	var workRefs uniqueStrings
	for _, m := range metas {
		if m.Refines != "" {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(m.Name))
		if name != "" {
			switch name {
			case "calibre:series":
				if calibreName == "" {
					calibreName = m.value()
				}
			case "calibre:series_index":
				if calibreIndex == "" {
					calibreIndex = m.value()
				}
			case "calibre:title_sort":
				if calibreTitleSort == "" {
					calibreTitleSort = m.value()
				}
			case "cover":
				if coverID == "" {
					coverID = m.value()
				}
			case "dcterms:modified":
				if packageModified == "" {
					packageModified = m.value()
				}
			}
		}
		property := strings.ToLower(strings.TrimSpace(m.Property))
		switch property {
		case "dcterms:modified":
			if packageModified == "" {
				packageModified = m.value()
			}
		case "belongs-to-collection":
			collections = append(collections, rawCollection{ID: m.ID, Name: m.value()})
		case "calibre:series":
			if calibreName == "" {
				calibreName = m.value()
			}
		case "calibre:series_index":
			if calibreIndex == "" {
				calibreIndex = m.value()
			}
		case "calibre:title_sort":
			if calibreTitleSort == "" {
				calibreTitleSort = m.value()
			}
		case "dcterms:isversionof", "schema:exampleofwork", "work":
			if v := m.value(); v != "" {
				workRefs.add(v)
			}
		}
	}

	pub.PackageModified = packageModified
	if packageModified != "" {
		if t, err := time.Parse(time.RFC3339Nano, packageModified); err == nil {
			pub.PackageModifiedTime = t
			pub.HasPackageModifiedTime = true
		} else {
			warnings.addf("invalid package modification date %q", packageModified)
		}
	}

	// Languages, publishers, subjects, rights, and descriptions.
	for _, el := range elems {
		value := strings.TrimSpace(el.Text)
		if value == "" {
			continue
		}
		switch el.Local {
		case "language":
			pub.Languages = append(pub.Languages, value)
		case "publisher":
			pub.Publishers = append(pub.Publishers, value)
		case "subject":
			pub.Subjects = append(pub.Subjects, value)
		case "rights":
			pub.Rights = append(pub.Rights, value)
		case "description":
			if text := plainText(el.Text); text != "" {
				pub.Descriptions = append(pub.Descriptions, text)
			}
		}
	}
	pub.Language = firstNonEmpty(pub.Languages...)
	pub.Publisher = firstNonEmpty(pub.Publishers...)
	pub.Description = firstNonEmpty(pub.Descriptions...)

	// Titles and their refinements.
	for _, el := range elems {
		if el.Local != "title" {
			continue
		}
		text := strings.TrimSpace(el.Text)
		if text == "" {
			continue
		}
		title := Title{ID: el.ID, Text: text, Language: el.Language}
		for _, r := range refs[el.ID] {
			switch r.Property {
			case "title-type":
				if title.Type == "" {
					title.Type = strings.ToLower(strings.TrimSpace(r.Value))
				}
			case "file-as":
				if title.FileAs == "" {
					title.FileAs = strings.TrimSpace(r.Value)
				}
			case "display-seq":
				if title.DisplaySeq == 0 && strings.TrimSpace(r.Value) != "" {
					n, err := strconv.Atoi(strings.TrimSpace(r.Value))
					if err == nil && n > 0 {
						title.DisplaySeq = n
					} else {
						warnings.addf("invalid display sequence %q for title %q", r.Value, text)
					}
				}
			case "alternate-script":
				if v := strings.TrimSpace(r.Value); v != "" {
					title.AlternateScripts = append(title.AlternateScripts, LocalizedText{Text: v, Language: r.Language})
				}
			}
		}
		if title.FileAs == "" {
			title.FileAs = el.attr("file-as")
		}
		pub.Titles = append(pub.Titles, title)
	}
	if selectedIndex, ok := selectDisplayTitle(pub.Titles, pub.Languages); ok {
		selected := pub.Titles[selectedIndex]
		pub.Title = displayTitle(selectedIndex, pub.Titles, pub.Language)
		pub.TitleSort = firstNonEmpty(selected.FileAs, calibreTitleSort, selected.Text)
	}
	if pub.TitleSort == "" {
		pub.TitleSort = firstNonEmpty(calibreTitleSort, pub.Title)
	}

	// Creators and contributors stay separate while preserving roles, sort
	// names, languages, and alternate scripts.
	for _, el := range elems {
		if el.Local != "creator" && el.Local != "contributor" {
			continue
		}
		name := strings.TrimSpace(el.Text)
		if name == "" {
			continue
		}
		kind := PersonCreator
		if el.Local == "contributor" {
			kind = PersonContributor
		}
		person := Person{ID: el.ID, Kind: kind, Name: name, Language: el.Language}
		for _, r := range refs[el.ID] {
			switch r.Property {
			case "role":
				if person.Role == "" {
					person.Role = strings.TrimSpace(r.Value)
					person.RoleScheme = r.Scheme
				}
			case "file-as":
				if person.FileAs == "" {
					person.FileAs = strings.TrimSpace(r.Value)
				}
			case "alternate-script":
				if v := strings.TrimSpace(r.Value); v != "" {
					person.AlternateNames = append(person.AlternateNames, LocalizedText{Text: v, Language: r.Language})
				}
			}
		}
		if person.Role == "" {
			person.Role = el.attr("role")
		}
		if person.FileAs == "" {
			person.FileAs = el.attr("file-as")
		}
		pub.People = append(pub.People, person)
		if kind == PersonCreator {
			pub.Creators = append(pub.Creators, name)
		} else {
			pub.Contributors = append(pub.Contributors, name)
		}
	}

	// Dates keep their original text and declared precision.
	for _, el := range elems {
		if el.Local != "date" {
			continue
		}
		original := strings.TrimSpace(el.Text)
		if original == "" {
			continue
		}
		date, ok := parseDateValue(original)
		date.ID = el.ID
		date.Event = el.attr("event")
		if date.Event == "" {
			for _, r := range refs[el.ID] {
				if r.Property == "event" || r.Property == "role" {
					date.Event = strings.TrimSpace(r.Value)
					break
				}
			}
		}
		if !ok {
			warnings.addf("unrecognized date %q", original)
		}
		pub.Dates = append(pub.Dates, date)
	}
	pub.PublicationDate = selectPublicationDate(pub.Dates)

	// Identifiers retain schemes, the package primary identifier and any work
	// reference designation.
	identifierCount := 0
	primaryMatched := false
	for _, el := range elems {
		if el.Local != "identifier" {
			continue
		}
		value := strings.TrimSpace(el.Text)
		if value == "" {
			continue
		}
		identifierCount++
		identifier := Identifier{ID: el.ID, Value: value}
		for _, r := range refs[el.ID] {
			if r.Property == "identifier-type" && identifier.Scheme == "" {
				identifier.Scheme = strings.TrimSpace(r.Value)
				identifier.SchemeSystem = r.Scheme
			}
		}
		if identifier.Scheme == "" {
			identifier.Scheme = el.attr("scheme")
		}
		if pub.UniqueIdentifier != "" && el.ID == pub.UniqueIdentifier {
			identifier.Primary = true
			primaryMatched = true
			if pub.PrimaryIdentifier == "" {
				pub.PrimaryIdentifier = value
			}
		}
		identifier.Work = looksLikeWork(identifier.Scheme) ||
			looksLikeWork(identifier.SchemeSystem) ||
			strings.HasPrefix(strings.ToLower(value), "urn:work:") ||
			strings.HasPrefix(strings.ToLower(value), "work:")
		if identifier.Work {
			workRefs.add(value)
		}
		pub.Identifiers = append(pub.Identifiers, identifier)
	}
	if identifierCount > 0 && pub.UniqueIdentifier != "" && !primaryMatched {
		warnings.addf("unique-identifier %q does not match any identifier", pub.UniqueIdentifier)
	}
	pub.WorkReferences = workRefs.values

	// EPUB 3 collections resolved by refinement target. Group memberships by
	// normalized (name, type) so each group emits at most one conflict warning.
	var epub3Series []Series
	groupIndexes := make(map[seriesGroupKey]int)
	var seriesGroups []seriesGroupState
	for _, c := range collections {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		membership := Series{ID: c.ID, Name: name, Source: "epub3"}
		for _, r := range refs[c.ID] {
			switch r.Property {
			case "collection-type":
				if membership.Type == "" {
					membership.Type = strings.ToLower(strings.TrimSpace(r.Value))
				}
			case "group-position":
				if membership.PositionRaw == "" {
					membership.PositionRaw = strings.TrimSpace(r.Value)
				}
			}
		}
		if membership.PositionRaw != "" {
			if position, ok := parseSeriesPosition(membership.PositionRaw); ok {
				membership.Position = position
				membership.HasPosition = true
			} else {
				warnings.addf("invalid series position %q for %q", membership.PositionRaw, name)
			}
		}
		epub3Series = append(epub3Series, membership)

		key := normalizedSeriesGroup(membership.Name, membership.Type)
		index, exists := groupIndexes[key]
		if !exists {
			index = len(seriesGroups)
			groupIndexes[key] = index
			seriesGroups = append(seriesGroups, seriesGroupState{name: membership.Name})
		}
		group := &seriesGroups[index]
		if !membership.HasPosition {
			continue
		}
		if !group.hasPosition {
			group.hasPosition = true
			group.firstPosition = membership.Position
		} else if group.firstPosition != membership.Position {
			group.conflict = true
		}
	}
	for _, group := range seriesGroups {
		if group.conflict {
			warnings.addf("conflicting series positions for %q", group.name)
		}
	}

	series := append([]Series(nil), epub3Series...)
	if strings.TrimSpace(calibreName) != "" {
		calibre := Series{Name: strings.TrimSpace(calibreName), Type: "series", PositionRaw: strings.TrimSpace(calibreIndex), Source: "calibre"}
		if calibre.PositionRaw != "" {
			if position, ok := parseSeriesPosition(calibre.PositionRaw); ok {
				calibre.Position = position
				calibre.HasPosition = true
			} else {
				warnings.addf("invalid series position %q for %q", calibre.PositionRaw, calibre.Name)
			}
		}
		if len(epub3Series) == 0 {
			series = append(series, calibre)
		} else {
			hasSeriesType := false
			for i := range series {
				membership := &series[i]
				if membership.Type != "" && !strings.EqualFold(membership.Type, "series") {
					continue
				}
				hasSeriesType = true
				if !membership.HasPosition && calibre.HasPosition && strings.EqualFold(membership.Name, calibre.Name) {
					membership.PositionRaw = calibre.PositionRaw
					membership.Position = calibre.Position
					membership.HasPosition = true
				}
			}
			if !hasSeriesType {
				// Only set/collection memberships exist, so Calibre can supply
				// the series membership without replacing them.
				series = append(series, calibre)
			} else if calibreSeriesConflicts(series, calibre) {
				warnings.addf("conflicting series metadata: EPUB 3 %s vs Calibre %s",
					describeSeriesList(epub3Series), describeSeries(calibre))
			}
		}
	}
	pub.Series = series

	// Cover selection precedence: EPUB 3 cover-image, EPUB 2 cover ID,
	// supported guide reference. Deduplicate by resolved path and bound the
	// candidate list so cover resolution work stays constant for large
	// manifests and guides.
	var covers []Cover
	seenCoverPaths := make(map[string]struct{}, MaxCoverCandidates)
	truncatedCovers := false
	addCover := func(candidate Cover) {
		if _, exists := seenCoverPaths[candidate.Path]; exists {
			return
		}
		if len(covers) >= MaxCoverCandidates {
			truncatedCovers = true
			return
		}
		seenCoverPaths[candidate.Path] = struct{}{}
		covers = append(covers, candidate)
	}
	for _, item := range manifest {
		if !hasProperty(item.Properties, "cover-image") || !item.Safe {
			continue
		}
		addCover(Cover{ID: item.ID, Path: item.Resolved, Href: item.Href, MediaType: item.MediaType, Source: "epub3-cover-image"})
	}
	if coverID != "" {
		if i, ok := manifestIndex[coverID]; ok {
			item := manifest[i]
			if item.Safe {
				addCover(Cover{ID: item.ID, Path: item.Resolved, Href: item.Href, MediaType: item.MediaType, Source: "epub2-cover-id"})
			}
		} else {
			warnings.addf("cover metadata references unknown manifest item %q", coverID)
		}
	}
	for _, ref := range guide {
		if !isSupportedCoverGuide(ref.Type) {
			continue
		}
		resolved, ok := resolveHref(packageDir, ref.Href)
		if !ok {
			if ref.Href != "" {
				warnings.addf("unsafe guide cover path %q", ref.Href)
			}
			continue
		}
		mediaType := ""
		id := ""
		if i, ok := manifestByPath[resolved]; ok {
			item := manifest[i]
			mediaType = item.MediaType
			id = item.ID
		}
		if mediaType == "" {
			mediaType = mediaTypeForPath(resolved)
		}
		addCover(Cover{ID: id, Path: resolved, Href: ref.Href, MediaType: mediaType, Source: "guide-cover"})
	}
	if truncatedCovers {
		warnings.addf("cover candidates truncated at %d; additional candidates omitted", MaxCoverCandidates)
	}
	if len(covers) > 0 {
		first := covers[0]
		pub.Cover = &first
		pub.CoverCandidates = covers
	}

	return warnings.list()
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func resolveHref(packageDir, href string) (string, bool) {
	raw := strings.TrimSpace(href)
	if raw == "" {
		return "", false
	}
	if i := strings.IndexAny(raw, "#?"); i >= 0 {
		raw = raw[:i]
	}
	if raw == "" {
		return "", false
	}
	if hasURIScheme(raw) {
		return "", false
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil {
		decoded = raw
	}
	if decoded == "" || strings.Contains(decoded, "\\") || strings.HasPrefix(decoded, "/") {
		return "", false
	}
	joined := path.Clean(decoded)
	if packageDir != "" {
		joined = path.Join(packageDir, decoded)
	}
	if !safeRelativePath(joined) {
		return "", false
	}
	return joined, true
}

// hasURIScheme rejects URI schemes and other colons in the first path
// segment, which relative references forbid regardless of url.Parse success.
func hasURIScheme(raw string) bool {
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '/':
			return false
		case ':':
			return true
		}
	}
	return false
}

func hasProperty(properties []string, want string) bool {
	for _, property := range properties {
		if strings.EqualFold(strings.TrimSpace(property), want) {
			return true
		}
	}
	return false
}

func isSupportedCoverGuide(typ string) bool {
	switch strings.ToLower(strings.TrimSpace(typ)) {
	case "cover", "cover-image":
		return true
	default:
		return false
	}
}

func mediaTypeForPath(p string) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	case ".xhtml", ".html", ".htm":
		return "application/xhtml+xml"
	default:
		return ""
	}
}

// displayTitle joins only explicitly labeled subtitles compatible with the
// selected main title. Subtitles are paired with the main title that precedes
// them in display order, using explicit display sequences with document
// position as the fallback and tie-breaker. Keep translations and other
// variants in Titles.
func displayTitle(mainIndex int, titles []Title, language string) string {
	if mainIndex < 0 || mainIndex >= len(titles) {
		return ""
	}
	main := titles[mainIndex]
	if main.Type != "main" && main.Type != "" {
		return main.Text
	}
	lang := firstNonEmpty(main.Language, language)
	order := titleDisplayOrder(titles)
	mainPos := -1
	for pos, index := range order {
		if index == mainIndex {
			mainPos = pos
			break
		}
	}
	if mainPos < 0 {
		return main.Text
	}
	var parts uniqueStrings
	parts.add(main.Text)
	for _, index := range order[mainPos+1:] {
		t := titles[index]
		if t.Type == "main" || t.Type == "" {
			break
		}
		if t.Type != "subtitle" || (t.Language != "" && !languageMatches(t.Language, lang)) {
			continue
		}
		if !strings.HasSuffix(main.Text, ": "+t.Text) {
			parts.add(t.Text)
		}
	}
	return strings.Join(parts.values, ": ")
}

// titleDisplayOrder returns title indices ordered by effective display position:
// the explicit display sequence when present, or the one-based document
// position otherwise. Document position breaks ties, producing a total order.
func titleDisplayOrder(titles []Title) []int {
	order := make([]int, len(titles))
	for i := range order {
		order[i] = i
	}
	effectivePosition := func(index int) int {
		if seq := titles[index].DisplaySeq; seq > 0 {
			return seq
		}
		return index + 1
	}
	slices.SortStableFunc(order, func(a, b int) int {
		if c := cmp.Compare(effectivePosition(a), effectivePosition(b)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	return order
}

func selectDisplayTitle(titles []Title, languages []string) (int, bool) {
	if len(titles) == 0 {
		return 0, false
	}
	indices := make([]int, 0, len(titles))
	for i, title := range titles {
		if title.Type == "main" {
			indices = append(indices, i)
		}
	}
	if len(indices) == 0 {
		for i, title := range titles {
			if title.Type == "" {
				indices = append(indices, i)
			}
		}
	}
	if len(indices) == 0 {
		for i := range titles {
			indices = append(indices, i)
		}
	}
	if len(languages) > 0 {
		var matched []int
		for _, i := range indices {
			if languageMatchesAny(titles[i].Language, languages) {
				matched = append(matched, i)
			}
		}
		if len(matched) > 0 {
			indices = matched
		} else {
			var unlabeled []int
			for _, i := range indices {
				if strings.TrimSpace(titles[i].Language) == "" {
					unlabeled = append(unlabeled, i)
				}
			}
			if len(unlabeled) > 0 {
				indices = unlabeled
			}
		}
	}
	best := indices[0]
	bestHasSeq := titles[best].DisplaySeq > 0
	bestSeq := titles[best].DisplaySeq
	for _, i := range indices[1:] {
		seq := titles[i].DisplaySeq
		if seq > 0 {
			if !bestHasSeq || seq < bestSeq {
				best = i
				bestHasSeq = true
				bestSeq = seq
			}
		}
	}
	return best, true
}

func languageMatchesAny(language string, languages []string) bool {
	for _, candidate := range languages {
		if languageMatches(language, candidate) {
			return true
		}
	}
	return false
}

func languageMatches(a, b string) bool {
	left := primaryLanguage(a)
	right := primaryLanguage(b)
	return left != "" && left == right
}

func primaryLanguage(tag string) string {
	tag = strings.ToLower(strings.TrimSpace(tag))
	if i := strings.IndexAny(tag, "-_"); i >= 0 {
		tag = tag[:i]
	}
	return tag
}

func selectPublicationDate(dates []Date) *Date {
	for i := range dates {
		if dates[i].Precision == DatePrecisionUnknown {
			continue
		}
		if isPublicationEvent(dates[i].Event) {
			copy := dates[i]
			return &copy
		}
	}
	return nil
}

func isPublicationEvent(event string) bool {
	value := strings.ToLower(strings.TrimSpace(event))
	return value == "" || value == "publication" ||
		strings.HasSuffix(value, "-publication") || strings.HasSuffix(value, "_publication")
}

func calibreSeriesConflicts(epub3 []Series, calibre Series) bool {
	for _, membership := range epub3 {
		if membership.Type != "" && !strings.EqualFold(membership.Type, "series") {
			continue
		}
		if !strings.EqualFold(membership.Name, calibre.Name) {
			return true
		}
		if membership.HasPosition && calibre.HasPosition && membership.Position != calibre.Position {
			return true
		}
	}
	return false
}

func describeSeries(s Series) string {
	kind := firstNonEmpty(s.Type, "series")
	out := fmt.Sprintf("%s %q", kind, s.Name)
	if s.PositionRaw != "" {
		out += " #" + s.PositionRaw
	}
	return out
}

func describeSeriesList(series []Series) string {
	parts := make([]string, 0, len(series))
	for _, membership := range series {
		parts = append(parts, describeSeries(membership))
	}
	return strings.Join(parts, ", ")
}
