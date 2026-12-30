package analyze

import (
	"strings"
	"testing"
)

// The catalog is the upstream src/risks.rs risk set. A missing entry silently drops
// its weight, and a reordered entry changes the order of every risk guide.
func TestRiskCatalogMatchesUpstreamSetAndOrder(t *testing.T) {
	want := []string{
		"string-offsets", "regex-syntax", "dynamic-regex", "dynamic-code", "dynamic-typing",
		"ordered-collections", "exceptions", "async", "generators", "class-inheritance",
		"reflection", "callbacks", "number-semantics", "json", "integer-semantics",
		"division-semantics", "unordered-iteration", "pointers", "concurrency", "null-references",
		"monkeypatching", "already-compiled", "array-parameters", "platform-specific",
		"clock-and-random", "pipeline-output", "case-insensitive", "loose-conversion", "intl",
		"date-parsing", "web-apis", "swift-traps", "grapheme-strings", "double-formatting",
		"shared-state", "app-state",
	}
	got := RiskCatalog()
	if len(got) != len(want) {
		t.Fatalf("catalog has %d entries, want %d", len(got), len(want))
	}
	for i, spec := range got {
		if spec.ID != want[i] {
			t.Errorf("entry %d id = %q, want %q", i, spec.ID, want[i])
		}
		if spec.Title == "" || spec.Guidance == "" {
			t.Errorf("%s: empty title or guidance", spec.ID)
		}
		if spec.Weight != spec.Severity.Weight() {
			t.Errorf("%s: weight %g, severity weight %g", spec.ID, spec.Weight, spec.Severity.Weight())
		}
		if found, ok := LookupRisk(spec.ID); !ok || found != spec {
			t.Errorf("%s: lookup by id = %+v, %v", spec.ID, found, ok)
		}
		if found, ok := LookupRisk(spec.Title); !ok || found != spec {
			t.Errorf("%s: lookup by title = %+v, %v", spec.ID, found, ok)
		}
		if weight, ok := riskWeights()[spec.ID]; !ok || weight != spec.Weight {
			t.Errorf("%s: riskWeights = %g, %v", spec.ID, weight, ok)
		}
	}
	if SeverityLow.Weight() != 1 || SeverityMedium.Weight() != 3 || SeverityHigh.Weight() != 6 {
		t.Errorf("severity weights: %g %g %g", SeverityLow.Weight(), SeverityMedium.Weight(), SeverityHigh.Weight())
	}
	if SeverityHigh.Label() != "High" || SeverityLow.Label() != "Low" || SeverityMedium.Label() != "Medium" {
		t.Errorf("severity labels: %q %q %q", SeverityHigh.Label(), SeverityLow.Label(), SeverityMedium.Label())
	}
}

// Existing analyzers emit sentence-shaped titles and newer facts use kebab-case ids.
// Both spellings must reach the same entry and weight.
func TestRiskLookupKeepsLegacyTitlesAndAliases(t *testing.T) {
	cases := []struct{ kind, id string }{
		{"String offsets and slicing", "string-offsets"},
		{"Regex features the `regexp` package lacks", "regex-syntax"},
		{"Regex features the `regex` crate lacks", "regex-syntax"},
		{"Regexes built at runtime", "dynamic-regex"},
		{"Dynamic code (eval, new Function, computed import)", "dynamic-code"},
		{"Dynamic code (eval, code built at runtime, computed import)", "dynamic-code"},
		{"Insertion-ordered maps and object keys", "ordered-collections"},
		{"Number semantics", "number-semantics"},
		{"  number-semantics  ", "number-semantics"},
		{"Clock and random numbers", "clock-and-random"},
		{"shared-state", "shared-state"},
		{"Strings counted in grapheme clusters", "grapheme-strings"},
	}
	for _, c := range cases {
		spec, ok := LookupRisk(c.kind)
		if !ok {
			t.Errorf("LookupRisk(%q) missed", c.kind)
			continue
		}
		if spec.ID != c.id {
			t.Errorf("LookupRisk(%q) = %q, want %q", c.kind, spec.ID, c.id)
		}
		if riskWeights()[spec.ID] != spec.Weight || riskWeights()[spec.Title] != spec.Weight {
			t.Errorf("riskWeights for %q = id:%g title:%g, want %g", c.kind, riskWeights()[spec.ID], riskWeights()[spec.Title], spec.Weight)
		}
		if strings.TrimSpace(c.kind) == c.kind && riskWeights()[c.kind] != spec.Weight {
			t.Errorf("riskWeights()[%q] = %g, want %g", c.kind, riskWeights()[c.kind], spec.Weight)
		}
	}
	if _, ok := LookupRisk("not-a-risk"); ok {
		t.Error("unknown risk looked up")
	}
	// The catalog hands out copies, not the backing entries.
	catalog := RiskCatalog()
	catalog[0].Guidance = "changed"
	if got := RiskCatalog()[0].Guidance; got == "changed" {
		t.Error("mutating RiskCatalog result changed the catalog")
	}
}

// Number and division rules differ enough between source languages that one neutral
// paragraph loses the trap, so the language-specific guidance has to survive the port.
func TestRiskGuidanceForSourceLanguages(t *testing.T) {
	cases := []struct {
		id, language string
		want         []string
	}{
		{"number-semantics", "typescript", []string{"f64", "math.Round", "toFixed"}},
		{"number-semantics", "tsx", []string{"f64"}},
		{"number-semantics", "python", []string{"big.Int", "64 bits"}},
		{"number-semantics", "php", []string{"PHP_INT_MIN", "DivisionByZeroError"}},
		{"number-semantics", "csharp", []string{"decimal", "28 to 29 digits"}},
		{"division-semantics", "python", []string{"floor toward negative infinity", "q--", "math.Floor"}},
		{"division-semantics", "ruby", []string{"Ruby integer `/` and `%` floor", "zero divisor"}},
		{"division-semantics", "c", []string{"undefined behavior", "INT_MIN / -1"}},
		{"division-semantics", "go", []string{"zero divisor panics", "wraps to itself"}},
		{"division-semantics", "java", []string{"ArithmeticException", "MIN_VALUE / -1"}},
		{"division-semantics", "kotlin", []string{"ArithmeticException", "int32"}},
		{"division-semantics", "csharp", []string{"OverflowException", "decimal"}},
		{"division-semantics", "php", []string{"DivisionByZeroError", "PHP_INT_MIN % -1"}},
		{"ordered-collections", "php", []string{"PHP arrays keep insertion order", "unset"}},
		{"ordered-collections", "ruby", []string{"Ruby `Hash` keeps insertion order", "Hash#delete"}},
		{"ordered-collections", "powershell", []string{"[ordered]", ".Remove(key)"}},
		{"clock-and-random", "powershell", []string{"PowerShell", "cannot fix the clock"}},
		{"clock-and-random", "typescript", []string{"record --pin-clock", "fixed time"}},
		{"clock-and-random", "python", []string{"record --pin-clock", "fixed time"}},
	}
	for _, c := range cases {
		spec, ok := LookupRisk(c.id)
		if !ok {
			t.Fatalf("%s missing from catalog", c.id)
		}
		got := spec.GuidanceFor(c.language)
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s/%s guidance %q does not contain %q", c.id, c.language, got, want)
			}
		}
	}
	// Mixed reports cannot pick one language's rule, and a language without a
	// special case keeps the neutral guidance.
	number, _ := LookupRisk("number-semantics")
	if got := number.GuidanceFor("typescript+python"); got != number.Guidance {
		t.Errorf("mixed language guidance = %q, want neutral", got)
	}
	division, _ := LookupRisk("division-semantics")
	if got := division.GuidanceFor("swift"); got != division.Guidance {
		t.Errorf("swift division guidance = %q, want neutral", got)
	}
	for input, want := range map[string]string{
		"typescript": "ts", "tsx": "ts", "typescript+tsx": "ts", "javascript": "ts",
		"python": "python", "csharp": "csharp", "powershell": "powershell", "go": "go",
		"typescript+python": "", "swift+go": "", "not a language": "",
	} {
		if got := normalizeRiskLanguage(input); got != want {
			t.Errorf("normalizeRiskLanguage(%q) = %q, want %q", input, got, want)
		}
	}
}

// The report guide is derived from the risks actually reported, deduplicated across
// alias spellings, and keeps unknown kinds visible instead of guessing or dropping.
func TestRiskGuideDeduplicatesAndOrdersReportedRisks(t *testing.T) {
	report := &Report{
		Language: "typescript",
		Units: []Unit{
			{Risks: []Risk{
				{Kind: "Clock and random numbers", Weight: 1},
				{Kind: "Number semantics", Weight: 1},
				{Kind: "String offsets and slicing", Weight: 6},
			}},
			{Risks: []Risk{
				{Kind: "number-semantics", Weight: 99},
				{Kind: "Regex features the `regexp` package lacks", Weight: 6},
				{Kind: "custom risk", Weight: 3},
			}},
		},
	}
	guide := report.RiskGuide()
	if len(guide) != 5 {
		t.Fatalf("guide has %d entries, want 5: %+v", len(guide), guide)
	}
	wantIDs := []string{"string-offsets", "regex-syntax", "number-semantics", "clock-and-random", ""}
	for i, want := range wantIDs {
		if guide[i].ID != want {
			t.Errorf("guide[%d] id = %q, want %q (%+v)", i, guide[i].ID, want, guide)
		}
	}
	number := guide[2]
	if number.Weight != 1 || number.Title != "Number semantics" {
		t.Errorf("number semantics entry = %+v, want catalog weight and title", number)
	}
	if !strings.Contains(number.Guidance, "f64") {
		t.Errorf("number semantics guidance not selected for typescript: %q", number.Guidance)
	}
	custom := guide[4]
	if custom.Title != "custom risk" || custom.Weight != 3 || custom.Severity != SeverityMedium ||
		!strings.Contains(custom.Guidance, "No catalog guidance") {
		t.Errorf("custom risk entry = %+v", custom)
	}
	rendered := RenderRiskGuide(report)
	for _, want := range []string{
		"## Risk guide", "- **String offsets and slicing** (High):",
		"- **Number semantics** (Low):", "- **Clock and random numbers** (Low):",
		"- **custom risk** (Medium): No catalog guidance",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered guide missing %q:\n%s", want, rendered)
		}
	}
	if got := RenderRiskGuide(&Report{}); got != "" {
		t.Errorf("empty report guide = %q, want empty", got)
	}
}
