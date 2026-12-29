package epub

import (
	"fmt"
	"slices"
	"testing"
)

func TestCapWarningsAtEnforcesLimit(t *testing.T) {
	warnings := []string{"one", "two", "three", "four"}
	tests := []struct {
		name     string
		warnings []string
		limit    int
		dropped  bool
		want     []string
	}{
		{
			name:     "below limit",
			warnings: warnings[:2],
			limit:    3,
			want:     []string{"one", "two"},
		},
		{
			name:     "exactly at limit",
			warnings: warnings[:3],
			limit:    3,
			want:     []string{"one", "two", "three"},
		},
		{
			name:     "overflow keeps first entries and notice",
			warnings: warnings,
			limit:    3,
			want:     []string{"one", "two", OmittedWarningsMessage},
		},
		{
			name:     "dropped producer at limit gets notice",
			warnings: warnings[:3],
			limit:    3,
			dropped:  true,
			want:     []string{"one", "two", OmittedWarningsMessage},
		},
		{
			name:     "limit of one keeps only notice",
			warnings: warnings,
			limit:    1,
			dropped:  true,
			want:     []string{OmittedWarningsMessage},
		},
		{
			name:     "limit of zero keeps only notice",
			warnings: warnings,
			limit:    0,
			dropped:  true,
			want:     []string{OmittedWarningsMessage},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := capWarningsAt(tt.warnings, tt.limit, tt.dropped)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("capWarningsAt(%v, %d, %v) = %v, want %v", tt.warnings, tt.limit, tt.dropped, got, tt.want)
			}
		})
	}
}

func TestLimitWarningsAndCapWarningsSharePolicy(t *testing.T) {
	for _, count := range []int{0, 1, MaxWarnings - 1, MaxWarnings, MaxWarnings + 1, MaxWarnings + 25} {
		warnings := make([]string, count)
		for i := range warnings {
			warnings[i] = fmt.Sprintf("warning %03d", i)
		}
		fromLimit := limitWarnings(slices.Clone(warnings))
		fromCap := CapWarnings(slices.Clone(warnings))
		want := capWarnings(warnings, len(warnings) > MaxWarnings)
		if !slices.Equal(fromLimit, want) || !slices.Equal(fromCap, want) {
			t.Fatalf("count %d: limitWarnings = %v, CapWarnings = %v, want %v", count, fromLimit, fromCap, want)
		}
		if count <= MaxWarnings {
			if !slices.Equal(fromCap, warnings) {
				t.Fatalf("count %d: warnings changed below cap: %v", count, fromCap)
			}
			continue
		}
		if len(fromCap) != MaxWarnings || fromCap[len(fromCap)-1] != OmittedWarningsMessage {
			t.Fatalf("count %d: capped warnings = %v", count, fromCap)
		}
		if !slices.Equal(fromCap[:MaxWarnings-1], warnings[:MaxWarnings-1]) {
			t.Fatalf("count %d: capping changed retained warnings", count)
		}
	}
}

func TestWarningSetListUsesSharedCap(t *testing.T) {
	var set warningSet
	for i := 0; i < MaxWarnings-1; i++ {
		set.add(fmt.Sprintf("warning %03d", i))
	}
	before := set.list()
	if len(before) != MaxWarnings-1 || set.dropped {
		t.Fatalf("before cap: len = %d, dropped = %v", len(before), set.dropped)
	}
	set.add("last warning")
	if set.dropped {
		t.Fatal("dropped set at exactly MaxWarnings")
	}
	atLimit := set.list()
	if len(atLimit) != MaxWarnings || atLimit[MaxWarnings-1] != "last warning" {
		t.Fatalf("at limit = %v", atLimit)
	}
	set.add("additional warning")
	if !set.dropped {
		t.Fatal("warning beyond cap did not mark set dropped")
	}
	got := set.list()
	if len(got) != MaxWarnings || got[len(got)-1] != OmittedWarningsMessage {
		t.Fatalf("capped warning set = %v", got)
	}
	if !slices.Equal(got[:MaxWarnings-1], atLimit[:MaxWarnings-1]) {
		t.Fatal("warning order changed while capping")
	}
	if again := set.list(); !slices.Equal(again, got) {
		t.Fatalf("warning set list changed between calls: %v -> %v", got, again)
	}
}
