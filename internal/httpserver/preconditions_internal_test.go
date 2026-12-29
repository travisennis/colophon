package httpserver

import "testing"

func TestEvaluateEntityTagListStates(t *testing.T) {
	cases := []struct {
		name    string
		values  []string
		current string
		strong  bool
		want    entityTagListState
	}{
		{name: "absent", current: `"abc"`, strong: true, want: entityTagListAbsent},
		{name: "whitespace-only single line", values: []string{" \t "}, current: `"abc"`, strong: true, want: entityTagListAbsent},
		{name: "whitespace-only multiple lines", values: []string{" ", "\t", ""}, current: `"abc"`, strong: false, want: entityTagListAbsent},
		{name: "unicode whitespace-only", values: []string{"\n\t"}, current: `"abc"`, strong: true, want: entityTagListAbsent},
		{name: "unicode whitespace mixed with tag", values: []string{"\n", `"abc"`}, current: `"abc"`, strong: true, want: entityTagListMalformed},
		{name: "empty list elements are present", values: []string{", , "}, current: `"abc"`, strong: true, want: entityTagListNoMatch},
		{name: "lone wildcard strong", values: []string{"  *  "}, current: `"abc"`, strong: true, want: entityTagListMatch},
		{name: "lone wildcard weak", values: []string{"*"}, current: `"abc"`, strong: false, want: entityTagListMatch},
		{name: "wildcard suffix malformed", values: []string{"*garbage"}, current: `"abc"`, strong: false, want: entityTagListMalformed},
		{name: "mixed wildcard list malformed", values: []string{"*, " + `"abc"`}, current: `"abc"`, strong: true, want: entityTagListMalformed},
		{name: "strong match", values: []string{`"other", "abc"`}, current: `"abc"`, strong: true, want: entityTagListMatch},
		{name: "strong comparison rejects weak tag", values: []string{`W/"abc"`}, current: `"abc"`, strong: true, want: entityTagListNoMatch},
		{name: "weak comparison accepts weak tag", values: []string{`W/"abc"`}, current: `"abc"`, strong: false, want: entityTagListMatch},
		{name: "quoted comma", values: []string{`"a,b", "abc"`}, current: `"abc"`, strong: true, want: entityTagListMatch},
		{name: "malformed after match", values: []string{`"abc", garbage`}, current: `"abc"`, strong: true, want: entityTagListMalformed},
		{name: "adjacent tags malformed", values: []string{`"abc""def"`}, current: `"abc"`, strong: true, want: entityTagListMalformed},
		{name: "multiple lines match", values: []string{`"other"`, `"abc"`}, current: `"abc"`, strong: true, want: entityTagListMatch},
		{name: "multiple lines malformed", values: []string{`"abc"`, "garbage"}, current: `"abc"`, strong: false, want: entityTagListMalformed},
		{name: "multiple lines preserve joined comma semantics", values: []string{`"ab`, `c"`}, current: `"ab,c"`, strong: true, want: entityTagListMatch},
		{name: "multiple lines mixed wildcard malformed", values: []string{"*", `"abc"`}, current: `"abc"`, strong: true, want: entityTagListMalformed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := evaluateEntityTagList(tc.values, tc.current, tc.strong); got != tc.want {
				t.Fatalf("evaluateEntityTagList(%q, %q, %v) = %d, want %d", tc.values, tc.current, tc.strong, got, tc.want)
			}
		})
	}
}

func TestEvaluateEntityTagListAvoidsSingleLineAllocations(t *testing.T) {
	cases := []struct {
		name    string
		values  []string
		current string
		strong  bool
		want    entityTagListState
	}{
		{name: "single tag match", values: []string{`"abc"`}, current: `"abc"`, strong: true, want: entityTagListMatch},
		{name: "single tag list match", values: []string{`"other", "abc"`}, current: `"abc"`, strong: true, want: entityTagListMatch},
		{name: "single tag no match", values: []string{`"other"`}, current: `"abc"`, strong: false, want: entityTagListNoMatch},
		{name: "lone wildcard", values: []string{"  *  "}, current: `"abc"`, strong: false, want: entityTagListMatch},
		{name: "empty list elements", values: []string{", , "}, current: `"abc"`, strong: true, want: entityTagListNoMatch},
		{name: "whitespace-only single line", values: []string{" \t "}, current: `"abc"`, strong: true, want: entityTagListAbsent},
		{name: "whitespace-only multiple lines", values: []string{" ", "\t"}, current: `"abc"`, strong: true, want: entityTagListAbsent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got entityTagListState
			allocs := testing.AllocsPerRun(100, func() {
				got = evaluateEntityTagList(tc.values, tc.current, tc.strong)
			})
			if got != tc.want {
				t.Fatalf("state = %d, want %d", got, tc.want)
			}
			if allocs != 0 {
				t.Fatalf("allocations = %v, want 0", allocs)
			}
		})
	}
}
