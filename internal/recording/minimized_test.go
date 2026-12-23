package recording

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

const minimizedTestHash = "0123456789abcdef"
const minimizedTestFromHash = "aaaaaaaaaaaaaaaa"

func minimizedTestDocument() map[string]any {
	return map[string]any{
		"cases": json.Number("2"),
		"minimized": map[string]any{
			"from":      json.Number("10"),
			"dropped":   json.Number("8"),
			"from_hash": minimizedTestFromHash,
			"to_hash":   minimizedTestHash,
			"note":      "extra receipt fields are allowed, as with the upstream deserializer",
		},
	}
}

func minimizedReceiptOf(saved map[string]any) map[string]any {
	return saved["minimized"].(map[string]any)
}

// otherHash returns a same-length hex digest different from current, so a valid receipt is
// never accidentally rejected only because the fixture hash would equal its source hash.
func otherHash(current string) string {
	other := strings.Repeat("a", len(current))
	if strings.EqualFold(other, current) {
		other = strings.Repeat("b", len(current))
	}
	return other
}

func TestVerifyLoadsMatchingMinimizedReceipt(t *testing.T) {
	_, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	current, ok := saved["cases_hash"].(string)
	if !ok || len(current) == 0 {
		t.Fatalf("fixture has no cases hash: %#v", saved)
	}
	saved["minimized"] = map[string]any{
		"from": 10, "dropped": 8, "from_hash": otherHash(current), "to_hash": current,
	}
	writeSaved(t, crate, saved)

	v := Verify(crate, manifest, VerifyOptions{})
	if !v.OK() {
		t.Fatalf("fresh minimized recording failed: %v", v.Problems)
	}
	got, ok := v.MinimizedFrom(10)
	want := Minimization{From: 10, Dropped: 8, RecordedCases: 2}
	if !ok || got != want {
		t.Fatalf("MinimizedFrom(10) = %#v, %v; want %#v, true", got, ok, want)
	}
	if _, ok := v.MinimizedFrom(9); ok {
		t.Fatal("receipt credited to a different case count before minimization")
	}
}

func TestMinimizedReceiptIsNotCreditedToAnExtendedRecording(t *testing.T) {
	_, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	current := saved["cases_hash"].(string)
	saved["minimized"] = map[string]any{
		"from": 10, "dropped": 8, "from_hash": otherHash(current), "to_hash": current,
	}
	writeSaved(t, crate, saved)
	writeTestFile(t, filepath.Join(crate, CasesFile), verifyCases+"{\"fn\":\"f\",\"args\":[3],\"ok\":4}\n")

	v := Verify(crate, manifest, VerifyOptions{})
	if !v.OK() || v.Cases != 3 {
		t.Fatalf("appended cases were refused or miscounted: %#v", v)
	}
	if _, ok := v.MinimizedFrom(10); ok {
		t.Fatal("a receipt for the recorded two cases credited a three-case recording")
	}
}

func TestVerifyIgnoresReceiptsThatDoNotNameTheRecording(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"missing receipt", func(saved map[string]any) { delete(saved, "minimized") }},
		{"non-object receipt", func(saved map[string]any) { saved["minimized"] = []any{} }},
		{"wrong destination hash", func(saved map[string]any) {
			minimizedReceiptOf(saved)["to_hash"] = "fedcba9876543210"
		}},
		{"same source and destination", func(saved map[string]any) {
			minimizedReceiptOf(saved)["from_hash"] = strings.ToUpper(saved["cases_hash"].(string))
		}},
		{"short source hash", func(saved map[string]any) {
			minimizedReceiptOf(saved)["from_hash"] = "aaaaaaaaaaaaaaa"
		}},
		{"non-hex source hash", func(saved map[string]any) {
			minimizedReceiptOf(saved)["from_hash"] = "aaaaaaaaaaaaaaag"
		}},
		{"negative from", func(saved map[string]any) {
			minimizedReceiptOf(saved)["from"] = json.Number("-1")
		}},
		{"fractional dropped", func(saved map[string]any) {
			minimizedReceiptOf(saved)["dropped"] = json.Number("1.5")
		}},
		{"string count", func(saved map[string]any) {
			minimizedReceiptOf(saved)["from"] = "10"
		}},
		{"missing from_hash", func(saved map[string]any) {
			delete(minimizedReceiptOf(saved), "from_hash")
		}},
		{"numeric to_hash", func(saved map[string]any) {
			minimizedReceiptOf(saved)["to_hash"] = 7
		}},
		{"overflowing count", func(saved map[string]any) {
			minimizedReceiptOf(saved)["from"] = json.Number("18446744073709551615")
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, crate, manifest, saved := newVerifyFixture(t, verifyCases)
			current := saved["cases_hash"].(string)
			saved["minimized"] = map[string]any{
				"from": 10, "dropped": 8, "from_hash": otherHash(current), "to_hash": current,
			}
			test.mutate(saved)
			writeSaved(t, crate, saved)

			v := Verify(crate, manifest, VerifyOptions{})
			if !v.OK() {
				t.Fatalf("a receipt alone failed the recording: %v", v.Problems)
			}
			if _, ok := v.MinimizedFrom(10); ok {
				t.Fatalf("invalid receipt was credited: %#v", v.minimized)
			}
		})
	}
}

func TestVerifyDoesNotLoadReceiptFromTamperedCases(t *testing.T) {
	_, crate, manifest, saved := newVerifyFixture(t, verifyCases)
	current := saved["cases_hash"].(string)
	saved["minimized"] = map[string]any{
		"from": 10, "dropped": 8, "from_hash": otherHash(current), "to_hash": current,
	}
	writeSaved(t, crate, saved)
	writeTestFile(t, filepath.Join(crate, CasesFile), strings.Replace(verifyCases, "\"ok\":2", "\"ok\":99", 1))

	v := Verify(crate, manifest, VerifyOptions{})
	if v.OK() {
		t.Fatal("tampered recording passed verification")
	}
	if v.minimized != nil {
		t.Fatalf("receipt loaded from a tampered recording: %#v", v.minimized)
	}
	if _, ok := v.MinimizedFrom(10); ok {
		t.Fatal("receipt credited for a tampered recording")
	}
}

func TestMinimizedFromRequiresAConsistentSuccessfulVerdict(t *testing.T) {
	ten := Minimization{From: 10, Dropped: 8, RecordedCases: 2}
	zeroDropped := Minimization{From: 10, Dropped: 0, RecordedCases: 2}
	wrongSavedCases := Minimization{From: 10, Dropped: 8, RecordedCases: 3}
	underflow := Minimization{From: 1, Dropped: 2, RecordedCases: 2}
	tests := []struct {
		name   string
		v      Verification
		before int
		want   bool
	}{
		{"consistent", Verification{Cases: 2, minimized: &ten}, 10, true},
		{"failed verification", Verification{Cases: 2, Problems: []string{"stale"}, minimized: &ten}, 10, false},
		{"legacy verification", Verification{Cases: 2, Legacy: true, minimized: &ten}, 10, false},
		{"no receipt", Verification{Cases: 2}, 10, false},
		{"zero dropped", Verification{Cases: 2, minimized: &zeroDropped}, 10, false},
		{"saved cases differ", Verification{Cases: 2, minimized: &wrongSavedCases}, 10, false},
		{"different before count", Verification{Cases: 2, minimized: &ten}, 9, false},
		{"appended case", Verification{Cases: 3, minimized: &ten}, 10, false},
		{"dropped exceeds before", Verification{Cases: 2, minimized: &underflow}, 1, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := test.v.MinimizedFrom(test.before)
			if ok != test.want || (ok && got != *test.v.minimized) {
				t.Fatalf("MinimizedFrom(%d) = %#v, %v; want credit %v", test.before, got, ok, test.want)
			}
		})
	}
}

func TestParseMinimizedAcceptsUppercaseHexSourceHash(t *testing.T) {
	got, ok := parseMinimized(minimizedTestDocument(), minimizedTestHash)
	if !ok {
		t.Fatal("valid receipt with an uppercase hex source hash was rejected")
	}
	want := Minimization{From: 10, Dropped: 8, RecordedCases: 2}
	if got != want {
		t.Fatalf("parseMinimized = %#v, want %#v", got, want)
	}
	if _, ok := parseMinimized(minimizedTestDocument(), ""); ok {
		t.Fatal("empty current hash accepted")
	}
	for _, test := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"missing recorded case count", func(saved map[string]any) { delete(saved, "cases") }},
		{"fractional recorded case count", func(saved map[string]any) {
			saved["cases"] = json.Number("2.0")
		}},
		{"negative recorded case count", func(saved map[string]any) {
			saved["cases"] = json.Number("-2")
		}},
		{"overflowing recorded case count", func(saved map[string]any) {
			saved["cases"] = json.Number("18446744073709551615")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			document := minimizedTestDocument()
			test.mutate(document)
			if got, ok := parseMinimized(document, minimizedTestHash); ok {
				t.Fatalf("invalid receipt was parsed: %#v", got)
			}
		})
	}
}

func TestMinimizationReceiptIntegerShape(t *testing.T) {
	document := minimizedTestDocument()
	minimizedReceiptOf(document)["dropped"] = json.Number("0")
	if got, ok := parseMinimized(document, minimizedTestHash); !ok || got.Dropped != 0 {
		t.Fatalf("zero dropped = %#v, %v; want parsed and left for MinimizedFrom", got, ok)
	}
}
