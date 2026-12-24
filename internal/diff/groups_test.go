package diff

import (
	"strings"
	"testing"
)

func TestGroupsCountEveryMismatchAndSortByCases(t *testing.T) {
	b := newGroupBuilder()
	value := Mismatch{Fn: "count", Args: []any{"a"}, Expected: `"x"`, Got: `"y"`, Why: "the answer differs"}
	b.add(value)
	b.add(value)
	b.add(Mismatch{Fn: "count", Args: []any{1}, Expected: "1", Got: "true", Why: "the answer is a boolean on one side"})
	b.add(Mismatch{Fn: "ratio", Expected: "error RangeError: zero", Got: "0", Why: "one side failed and the other did not"})
	groups := b.finish()
	if len(groups) != 3 {
		t.Fatalf("groups = %#v, want three kinds", groups)
	}
	if groups[0].Cases != 2 || groups[0].Function != "count" || groups[0].Channel != "return" {
		t.Errorf("largest group = %#v", groups[0])
	}
	if len(groups[0].ID) != 8 {
		t.Errorf("id = %q, want eight hex digits", groups[0].ID)
	}
	if groups[1].Kind != "type" || groups[2].Channel != "return vs throw" {
		t.Errorf("kinds/channels = %#v", groups)
	}
	// Rebuilding the same mismatches gives the same ids and order.
	other := newGroupBuilder()
	other.add(value)
	other.add(value)
	other.add(Mismatch{Fn: "count", Args: []any{1}, Expected: "1", Got: "true", Why: "the answer is a boolean on one side"})
	other.add(Mismatch{Fn: "ratio", Expected: "error RangeError: zero", Got: "0", Why: "one side failed and the other did not"})
	for i, g := range other.finish() {
		if g.ID != groups[i].ID || g.Cases != groups[i].Cases || g.Label() != groups[i].Label() {
			t.Errorf("group %d is not reproducible: %#v vs %#v", i, g, groups[i])
		}
	}
}

func TestGroupLabelNamesFunctionChannelPathKindAndCause(t *testing.T) {
	g := Group{Function: "count", Channel: "return", Path: "$.items[]", Kind: "value", Cause: "letter case"}
	if got, want := g.Label(), "count: return $.items[] (value, letter case)"; got != want {
		t.Errorf("Label = %q, want %q", got, want)
	}
	if got, want := (Group{Channel: "throw", Kind: "type"}).Label(), "throw (type)"; got != want {
		t.Errorf("Label without function/path = %q, want %q", got, want)
	}
}

func TestWithoutIndicesKeepsQuotedKeysAndRemovesArrayPositions(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"$.items[2].name", "$.items[].name"},
		{"$[\"a[3]\"]", "$[\"a[3]\"]"},
		{"$[12][0].x", "$[][].x"},
		{"$.items[]", "$.items[]"},
		{"", ""},
	} {
		if got := withoutIndices(tt.in); got != tt.want {
			t.Errorf("withoutIndices(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDescribeMismatchNamesErrorsKeysAndLengths(t *testing.T) {
	for _, tt := range []struct {
		m                   Mismatch
		channel, path, kind string
		cause               string
	}{
		{Mismatch{Why: "error type"}, "throw", "", "type", ""},
		{Mismatch{Why: "error message"}, "throw", "", "value", ""},
		{Mismatch{Why: "one side failed and the other did not"}, "return vs throw", "", "type", ""},
		{Mismatch{Expected: "object", Got: "null", Why: `the answer has no key "a/b"`}, "return", ".a/b", "missing key", ""},
		{Mismatch{Why: "the answer has 2 elements on one side, 1 on the other"}, "return", "", "length", ""},
		{Mismatch{Expected: `"abc"`, Got: `"abd"`, Why: ".x differs"}, "return", ".x", "value", ""},
		{Mismatch{Expected: `"a b"`, Got: `"a  b"`, Why: "the answer differs as text"}, "return", "", "value", "whitespace"},
	} {
		c, p, k, cause := describeMismatch(tt.m)
		if c != tt.channel || p != tt.path || k != tt.kind || cause != tt.cause {
			t.Errorf("describeMismatch(%q) = %s/%s/%s/%s, want %s/%s/%s/%s",
				tt.m.Why, c, p, k, cause, tt.channel, tt.path, tt.kind, tt.cause)
		}
	}
	if _, _, _, got := describeMismatch(Mismatch{Why: "unexpected comparator sentence"}); got != "" {
		t.Errorf("unknown sentence got invented cause %q", got)
	}
}

func TestGroupIDUsesUpstreamKeyFieldsAndEightHexDigits(t *testing.T) {
	id := groupID("count", "return", "$.items[]", "value", "letter case")
	if len(id) != 8 {
		t.Fatalf("id = %q", id)
	}
	if id != groupID("count", "return", "$.items[]", "value", "letter case") {
		t.Error("same key gave a different id")
	}
	if id == groupID("count", "return", "$.items[]", "value", "unicode") {
		t.Error("a different cause kept the id")
	}
	if strings.Contains(id, "-") {
		t.Errorf("id is not hexadecimal: %q", id)
	}
}
