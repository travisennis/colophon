package bookagent

import (
	"fmt"
	"testing"
)

func BenchmarkEventIndexCandidates(b *testing.B) {
	const cappedEvents = 10_000
	cappedEventsList := make([]Event, cappedEvents)
	for i := range cappedEventsList {
		cappedEventsList[i] = Event{Work: NewIdentity(
			[]string{fmt.Sprintf("Title %05d", i)},
			[]string{"Author"},
			[]string{fmt.Sprintf("978000%07d", i)},
		)}
	}
	cappedIndex := NewEventIndex(cappedEventsList)
	singleIndex := NewEventIndex([]Event{{Work: NewIdentity(nil, nil, []string{"9780441172719"})}})
	sharedIdentity := NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, []string{"9780441172719"})
	multiIndex := NewEventIndex([]Event{
		{Work: sharedIdentity},
		{Work: NewIdentity([]string{"Dune"}, []string{"Brian Herbert"}, []string{"9780441172719"})},
		{Work: NewIdentity([]string{"Dune"}, []string{"Frank Herbert"}, nil)},
	})
	aliases, err := ParseAliases([]byte(`[
		{"evidence":"Reviewed","reviewed_on":"2026-12-24",
		 "left":{"title":"Old Title","author":"Old Author"},
		 "right":{"title":"New Title","author":"New Author"}}
	]`))
	if err != nil {
		b.Fatal(err)
	}
	aliasIndex := NewEventIndex([]Event{{Work: NewIdentity([]string{"Old Title"}, []string{"Old Author"}, nil)}})
	aliasWork := NewIdentity([]string{"New Title"}, []string{"New Author"}, nil)

	tests := []struct {
		name    string
		index   EventIndex
		work    Identity
		aliases Aliases
	}{
		{name: "empty index", index: NewEventIndex(nil), work: sharedIdentity},
		{name: "empty work", index: multiIndex, work: Identity{}},
		{name: "single bucket", index: singleIndex, work: NewIdentity(nil, nil, []string{"9780441172719"})},
		{name: "single alias bucket", index: aliasIndex, work: aliasWork, aliases: aliases},
		{name: "capped index single bucket", index: cappedIndex, work: NewIdentity(nil, nil, []string{fmt.Sprintf("978000%07d", cappedEvents-1)})},
		{name: "multiple buckets", index: multiIndex, work: sharedIdentity},
	}
	for _, tt := range tests {
		b.Run(tt.name, func(b *testing.B) {
			b.ReportAllocs()
			var count int
			for b.Loop() {
				count += len(tt.index.Candidates(tt.work, tt.aliases))
			}
			_ = count
		})
	}
}
