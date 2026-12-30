package switched

import (
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/diff"
)

func TestSelectMatchingPartialChoosesEveryMatchingExport(t *testing.T) {
	exports := []string{"f", "g", "h", "i"}
	out := diff.Outcome{
		Cases:   6,
		Matched: 4,
		PerFn: map[string]int{
			"f": 2, "g": 2, "i": 2,
		},
		MatchedByFn: map[string]int{
			"f": 2, "g": 1, "i": 2,
		},
		Missing: []string{"i"},
	}
	selected, skipped, err := SelectMatching("example", exports, out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"f"}; !reflect.DeepEqual(selected, want) {
		t.Fatalf("selected = %#v, want %#v", selected, want)
	}
	wantSkipped := []string{
		"g: 1/2 match, kept in the original",
		"h: no recorded cases, kept in the original",
		"i: missing from the Go port, kept in the original",
	}
	if !reflect.DeepEqual(skipped, wantSkipped) {
		t.Fatalf("skipped = %#v, want %#v", skipped, wantSkipped)
	}
}

func TestSelectMatchingOnlyRequiresEveryRequestedExport(t *testing.T) {
	exports := []string{"f", "g"}
	out := diff.Outcome{
		Cases:       2,
		Matched:     2,
		PerFn:       map[string]int{"f": 1, "g": 1},
		MatchedByFn: map[string]int{"f": 1, "g": 1},
	}
	selected, skipped, err := SelectMatching("example", exports, out, []string{"g", "g"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"g"}; !reflect.DeepEqual(selected, want) {
		t.Fatalf("selected = %#v, want %#v", selected, want)
	}
	if want := []string{"f: not selected (--only), kept in the original"}; !reflect.DeepEqual(skipped, want) {
		t.Fatalf("skipped = %#v, want %#v", skipped, want)
	}
}

func TestSelectMatchingOnlyErrors(t *testing.T) {
	exports := []string{"f", "g"}
	out := diff.Outcome{
		Cases:       2,
		Matched:     1,
		PerFn:       map[string]int{"f": 1, "g": 1},
		MatchedByFn: map[string]int{"g": 1},
	}
	if _, _, err := SelectMatching("example", exports, out, []string{"nope"}); err == nil ||
		!strings.Contains(err.Error(), "unknown export in example: nope (exports: f, g)") {
		t.Fatalf("unknown --only error = %v", err)
	}
	if _, _, err := SelectMatching("example", exports, out, []string{"f"}); err == nil ||
		!strings.Contains(err.Error(), "requested function does not match all recorded cases") ||
		!strings.Contains(err.Error(), "--force") {
		t.Fatalf("failing --only error = %v", err)
	}
}

func TestSelectMatchingPartialRefusesWhenNothingMatches(t *testing.T) {
	out := diff.Outcome{
		Cases:       1,
		PerFn:       map[string]int{"f": 1},
		MatchedByFn: map[string]int{},
	}
	if _, _, err := SelectMatching("example", []string{"f"}, out, nil); err == nil ||
		!strings.Contains(err.Error(), "no functions in example have all recorded cases matching") {
		t.Fatalf("no-match --partial error = %v", err)
	}
}

func TestSelectOnlyIsForceSelection(t *testing.T) {
	selected, skipped, err := SelectOnly("example", []string{"f", "g"}, []string{"g", "g"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"g"}; !reflect.DeepEqual(selected, want) {
		t.Fatalf("selected = %#v, want %#v", selected, want)
	}
	if want := []string{"f: not selected (--only), kept in the original"}; !reflect.DeepEqual(skipped, want) {
		t.Fatalf("skipped = %#v, want %#v", skipped, want)
	}
	if _, _, err := SelectOnly("example", []string{"f"}, []string{"nope"}); err == nil {
		t.Fatal("unknown --only was accepted")
	}
}

func TestAllMatchingRequiresEveryCaseAndEveryExport(t *testing.T) {
	exports := []string{"f", "g"}
	good := diff.Outcome{
		Cases:       3,
		Matched:     3,
		PerFn:       map[string]int{"f": 1, "g": 2},
		MatchedByFn: map[string]int{"f": 1, "g": 2},
	}
	if !AllMatching(exports, good) {
		t.Fatal("all matching cases were rejected")
	}
	bad := good
	bad.MatchedByFn = map[string]int{"f": 1, "g": 1}
	if AllMatching(exports, bad) {
		t.Fatal("an export with a failing case counted as matching")
	}
	missing := good
	missing.Missing = []string{"g"}
	if AllMatching(exports, missing) {
		t.Fatal("a missing export counted as matching")
	}
	empty := diff.Outcome{Cases: 1, Matched: 1, PerFn: map[string]int{"f": 1}, MatchedByFn: map[string]int{"f": 1}}
	if AllMatching(exports, empty) {
		t.Fatal("an export with no recorded cases counted as matching")
	}
}
