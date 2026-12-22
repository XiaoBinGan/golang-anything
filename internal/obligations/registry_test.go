package obligations

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func evidence(lang Language, found, unresolved int) Evidence {
	first := ""
	if unresolved > 0 {
		first = "src/a.ts:3"
	}
	return Evidence{
		Language:        lang,
		Shape:           "library",
		HasDetector:     lang == LangTS || lang == LangPython,
		Found:           found,
		Unresolved:      unresolved,
		FirstUnresolved: first,
	}
}

func rule(t *testing.T, family Family, e Evidence) (Completeness, string) {
	t.Helper()
	return e.Completeness(family)
}

func TestLanguageWithoutDetectorIsUnknownNeverNoneFound(t *testing.T) {
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
		c, reason := evidence(LangGo, 0, 0).Completeness(family)
		if c != Unknown {
			t.Fatalf("%s completeness = %s, want unknown", family, c)
		}
		if !strings.Contains(reason, "Go") || !strings.Contains(reason, family.Noun()) {
			t.Fatalf("reason = %q, want language and %q", reason, family.Noun())
		}
	}
}

func TestUnresolvedSitesMakeFamilyPartialOrUnknown(t *testing.T) {
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
		c, reason := evidence(LangTS, 2, 3).Completeness(family)
		if c != Partial {
			t.Fatalf("%s completeness = %s, want partial", family, c)
		}
		if !strings.Contains(reason, "3 sites") || !strings.Contains(reason, "src/a.ts:3") {
			t.Fatalf("reason = %q", reason)
		}
		c, _ = evidence(LangPython, 0, 1).Completeness(family)
		if c != Unknown {
			t.Fatalf("%s completeness = %s, want unknown when nothing was found", family, c)
		}
	}
}

func TestNothingFoundIsNoneFoundOnlyWithoutEntryPoint(t *testing.T) {
	for _, lang := range []Language{LangTS, LangPython} {
		c, reason := evidence(lang, 0, 0).Completeness(FamilyEnv)
		if c != NoneFound || reason != "no inventoried file reads the environment" {
			t.Fatalf("env = (%s, %q)", c, reason)
		}
		for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute} {
			c, reason := evidence(lang, 0, 0).Completeness(family)
			if c != NoneFound || !strings.Contains(reason, "entry point") {
				t.Fatalf("%s = (%s, %q), want none-found with entry point", family, c, reason)
			}
		}
		cli := evidence(lang, 0, 0)
		cli.HasCLI = true
		for _, family := range []Family{FamilyCommand, FamilyFlag} {
			c, reason := cli.Completeness(family)
			if c != Unknown || !strings.Contains(reason, "no argument parser was recognised") {
				t.Fatalf("%s = (%s, %q)", family, c, reason)
			}
		}
		if c, _ := cli.Completeness(FamilyRoute); c != NoneFound {
			t.Fatalf("route with only a CLI = %s, want none-found", c)
		}
		server := evidence(lang, 0, 0)
		server.HasServer = true
		c, reason = server.Completeness(FamilyRoute)
		if c != Unknown || !strings.Contains(reason, "no route was recognised") {
			t.Fatalf("route = (%s, %q)", c, reason)
		}
		if c, _ := server.Completeness(FamilyCommand); c != NoneFound {
			t.Fatalf("command with only a server = %s, want none-found", c)
		}
	}
}

func TestRecognisedParserMakesCommandsNoneFoundButNotRoutes(t *testing.T) {
	parser := []string{"commander"}
	for _, lang := range []Language{LangTS, LangPython} {
		for _, hasCLI := range []bool{false, true} {
			e := evidence(lang, 0, 0)
			e.HasCLI = hasCLI
			e.Recognised = parser
			for _, family := range []Family{FamilyCommand, FamilyFlag} {
				c, reason := e.Completeness(family)
				if c != NoneFound {
					t.Fatalf("%s = %s, want none-found", family, c)
				}
				if !strings.Contains(reason, "commander declares no") || !strings.Contains(reason, family.Noun()) {
					t.Fatalf("reason = %q", reason)
				}
			}
		}
		gap := evidence(lang, 0, 1)
		gap.HasCLI = true
		gap.Recognised = parser
		if c, _ := gap.Completeness(FamilyFlag); c != Unknown {
			t.Fatalf("unresolved flag site = %s, want unknown", c)
		}
		server := evidence(lang, 0, 0)
		server.HasServer = true
		server.Recognised = parser
		if c, _ := server.Completeness(FamilyRoute); c != Unknown {
			t.Fatalf("route with a recognised parser = %s, want unknown", c)
		}
	}
}

func TestSurfaceFamilyEnumeratedNeverComplete(t *testing.T) {
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
		c, reason := evidence(LangTS, 4, 0).Completeness(family)
		if c != Enumerated || reason != NOT_A_PROOF {
			t.Fatalf("%s = (%s, %q), want enumerated", family, c, reason)
		}
	}
}

func TestNoEvidenceMakesSurfaceFamilyComplete(t *testing.T) {
	for _, family := range []Family{FamilyCommand, FamilyFlag, FamilyRoute, FamilyEnv} {
		for _, lang := range []Language{LangTS, LangPython, LangGo} {
			for _, found := range []int{0, 3} {
				for _, unresolved := range []int{0, 2} {
					for _, flags := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
						for _, recognised := range [][]string{nil, {"commander"}} {
							e := evidence(lang, found, unresolved)
							e.HasCLI, e.HasServer = flags[0], flags[1]
							e.Recognised = recognised
							c, _ := e.Completeness(family)
							if c == Complete {
								t.Fatalf("%s %s found=%d unresolved=%d flags=%v recognised=%v was complete", family, lang, found, unresolved, flags, recognised)
							}
							open := unresolved > 0 || !e.HasDetector || (found == 0 && ((family == FamilyCommand || family == FamilyFlag) && flags[0] && len(recognised) == 0 || family == FamilyRoute && flags[1]))
							if c.IsOpen() != open {
								t.Fatalf("%s %s found=%d unresolved=%d flags=%v recognised=%v completeness=%s open=%v", family, lang, found, unresolved, flags, recognised, c, open)
							}
						}
					}
				}
			}
		}
	}
}

func TestExportsCompleteOnlyForLanguagesReadInFull(t *testing.T) {
	if c, reason := evidence(LangTS, 5, 0).Completeness(FamilyExport); c != Complete || reason != "" {
		t.Fatalf("ts exports = (%s, %q), want complete", c, reason)
	}
	if c, reason := evidence(LangPython, 0, 0).Completeness(FamilyExport); c != Complete || reason != "" {
		t.Fatalf("python exports = (%s, %q), want complete", c, reason)
	}
	if c, _ := evidence(LangTS, 5, 2).Completeness(FamilyExport); c != Partial {
		t.Fatalf("ts with unresolved = %s, want partial", c)
	}
	if c, _ := evidence(LangTS, 0, 2).Completeness(FamilyExport); c != Unknown {
		t.Fatalf("ts with only unresolved = %s, want unknown", c)
	}
	limited := []Language{LangC, LangCSharp, LangGo, LangJava, LangKotlin, LangPHP, LangPowerShell, LangRuby, LangSwift}
	for _, lang := range limited {
		c, reason := evidence(lang, 3, 0).Completeness(FamilyExport)
		if c != Partial {
			t.Fatalf("%s exports = %s, want partial", lang.Name(), c)
		}
		if !strings.Contains(reason, lang.Name()) {
			t.Fatalf("%s reason = %q, want language name", lang.Name(), reason)
		}
		_, both := evidence(lang, 3, 1).Completeness(FamilyExport)
		if !strings.Contains(both, "first at") || !strings.Contains(both, "not listed") {
			t.Fatalf("%s combined reason = %q", lang.Name(), both)
		}
	}
	// A language this port reads but upstream obligations does not enumerate is conservative,
	// never complete.
	if c, _ := evidence(Language("rust"), 2, 0).Completeness(FamilyExport); c != Partial {
		t.Fatalf("rust exports = %s, want partial", c)
	}
	// JavaScript aliases normalize to the fully-read family.
	if c, _ := evidence(Language("javascript"), 2, 0).Completeness(FamilyExport); c != Complete {
		t.Fatalf("javascript exports = %s, want complete", c)
	}
}

func TestErrorPathsNeverComplete(t *testing.T) {
	e := evidence(LangGo, 3, 0)
	e.HasErrorPathDetector = true
	c, reason := e.Completeness(FamilyErrorPath)
	if c != Partial || !strings.Contains(reason, "line scan") {
		t.Fatalf("go error paths = (%s, %q)", c, reason)
	}
	for _, lang := range []Language{LangTS, LangPython} {
		e := evidence(lang, 3, 0)
		e.HasErrorPathDetector = true
		c, reason := e.Completeness(FamilyErrorPath)
		if c != Partial || !strings.Contains(reason, "explicit failure statements") {
			t.Fatalf("%s error paths = (%s, %q)", lang, c, reason)
		}
		if c, _ := e.Completeness(FamilyErrorPath); c == Complete {
			t.Fatalf("%s error paths were complete", lang)
		}
		withGap := evidence(lang, 3, 1)
		withGap.HasErrorPathDetector = true
		c, reason = withGap.Completeness(FamilyErrorPath)
		if c != Partial || !strings.Contains(reason, "error paths may be missing") {
			t.Fatalf("%s error paths with gap = (%s, %q)", lang, c, reason)
		}
	}
	// No detector in this port yet, and no detector for C: unknown with a language-specific reason.
	for _, lang := range []Language{LangC, LangGo, LangTS} {
		c, reason := evidence(lang, 0, 0).Completeness(FamilyErrorPath)
		if c != Unknown || !strings.Contains(reason, lang.Name()+" yet") {
			t.Fatalf("%s without detector = (%s, %q)", lang, c, reason)
		}
	}
}

func ptr(s string) *string { return &s }

func TestIDsCarryNoLineAndNameTheDeclaringFile(t *testing.T) {
	found := func(family Family, name string, scope *string) Found {
		return Found{Family: family, Name: name, Scope: scope}
	}
	cases := []struct {
		found Found
		want  string
	}{
		{found(FamilyCommand, "build", nil), "command:src/cli.ts#build"},
		{found(FamilyFlag, "--out", ptr("build")), "flag:src/cli.ts#build/--out"},
		{found(FamilyFlag, "--verbose", nil), "flag:src/cli.ts#--verbose"},
		{found(FamilyRoute, "GET /users/:id", nil), "route:src/cli.ts#GET /users/:id"},
		{found(FamilyEnv, "HOME", nil), "env:HOME"},
		{found(FamilyExport, "f", nil), ""},
		{found(FamilyErrorPath, "f", nil), ""},
	}
	for _, tc := range cases {
		if got := SurfaceID(tc.found, "src/cli.ts"); got != tc.want {
			t.Fatalf("SurfaceID(%+v) = %q, want %q", tc.found, got, tc.want)
		}
	}
	if got := ExportID("src/a.ts", "Stack.push"); got != "export:src/a.ts#Stack.push" {
		t.Fatalf("ExportID = %q", got)
	}
}

func TestStatementAndErrorSlug(t *testing.T) {
	if got := Statement("if (!s) {   throw new   Error('empty')  }"); got != "throw new Error('empty') }" {
		t.Fatalf("Statement = %q", got)
	}
	if got := Statement("return 0, errors.New(\"x\")"); got != "return 0, errors.New(\"x\")" {
		t.Fatalf("Statement without keyword = %q", got)
	}
	long := "raise ValueError('" + strings.Repeat("x", 100) + "')"
	id := ErrorID("a.py", "parse", Statement(long))
	slug := strings.TrimPrefix(id, "error:a.py#parse:")
	if got := len([]rune(slug)); got != SLUG {
		t.Fatalf("slug length = %d, want %d", got, SLUG)
	}
	if !strings.HasPrefix(slug, "raise ValueError('xxx") {
		t.Fatalf("slug = %q", slug)
	}
	// The cut counts characters, not bytes.
	unicode := strings.Repeat("错", 80)
	if got := len([]rune(strings.TrimPrefix(ErrorID("a.py", "f", unicode), "error:a.py#f:"))); got != SLUG {
		t.Fatalf("unicode slug length = %d, want %d", got, SLUG)
	}
}

func draftsAt(file string, line uint32, family Family, id string) Draft {
	return NewDraft(family, id, "f", file, line, nil, nil)
}

func idsAt(drafts []Draft) [][3]any {
	out := make([][3]any, len(drafts))
	for i, d := range drafts {
		out[i] = [3]any{d.File, d.Line, d.Obligation.ID}
	}
	return out
}

func TestIdenticalIDsAreNumberedInSourceOrder(t *testing.T) {
	out := Disambiguate([]Draft{
		draftsAt("b.ts", 1, FamilyErrorPath, "x"),
		draftsAt("a.ts", 9, FamilyErrorPath, "x"),
		draftsAt("a.ts", 10, FamilyErrorPath, "x"),
		draftsAt("a.ts", 2, FamilyErrorPath, "x"),
		draftsAt("a.ts", 5, FamilyErrorPath, "y"),
	})
	want := [][3]any{
		{"a.ts", uint32(2), "x"},
		{"a.ts", uint32(5), "y"},
		{"a.ts", uint32(9), "x~2"},
		{"a.ts", uint32(10), "x~3"},
		{"b.ts", uint32(1), "x~4"},
	}
	if !reflect.DeepEqual(idsAt(out), want) {
		t.Fatalf("got %v, want %v", idsAt(out), want)
	}
}

func TestDedupeKeepsFirstSite(t *testing.T) {
	out := Dedupe([]Draft{
		draftsAt("b.ts", 1, FamilyEnv, "env:A"),
		draftsAt("a.ts", 20, FamilyEnv, "env:A"),
		draftsAt("a.ts", 3, FamilyEnv, "env:B"),
		draftsAt("a.ts", 7, FamilyEnv, "env:A"),
	})
	want := [][3]any{{"a.ts", uint32(3), "env:B"}, {"a.ts", uint32(7), "env:A"}}
	if !reflect.DeepEqual(idsAt(out), want) {
		t.Fatalf("got %v, want %v", idsAt(out), want)
	}
}

func TestSurfaceDeclarationsMergeOnlyWhenTheyAreTheSameOne(t *testing.T) {
	out := DedupeSurface([]Draft{
		draftsAt("a.ts", 4, FamilyCommand, "command:a.ts#run"),
		draftsAt("a.ts", 4, FamilyCommand, "command:a.ts#run"),
		draftsAt("a.ts", 9, FamilyCommand, "command:a.ts#run"),
		draftsAt("b.ts", 2, FamilyEnv, "env:HOME"),
		draftsAt("a.ts", 30, FamilyEnv, "env:HOME"),
	})
	want := [][3]any{
		{"a.ts", uint32(4), "command:a.ts#run"},
		{"a.ts", uint32(9), "command:a.ts#run~2"},
		{"a.ts", uint32(30), "env:HOME"},
	}
	if !reflect.DeepEqual(idsAt(out), want) {
		t.Fatalf("got %v, want %v", idsAt(out), want)
	}
}

func TestAssembleSortsFamiliesAndSitesNumerically(t *testing.T) {
	inv := Inventory{
		Exports: []Draft{
			NewDraft(FamilyExport, "export:a.ts#b", "b", "a.ts", 10, ptr("a.ts"), nil),
			NewDraft(FamilyExport, "export:a.ts#a", "a", "a.ts", 3, ptr("a.ts"), nil),
		},
		Surface: []Draft{
			NewDraft(FamilyFlag, "flag:a.ts#--v", "--v", "a.ts", 2, nil, nil),
			NewDraft(FamilyCommand, "command:a.ts#run", "run", "a.ts", 1, nil, nil),
		},
		Sites: []Site{
			{FamilyEnv, "a.ts", 10, "r"},
			{FamilyEnv, "a.ts", 3, "r"},
			{FamilyExport, "a.ts", 9, "r2"},
		},
		Recognised: []Recognition{{FamilyRoute, "express"}, {FamilyCommand, "commander"}, {FamilyCommand, "commander"}},
	}
	ledger := Assemble(inv, Context{Language: LangTS, Shape: "cli", Reader: "ts-surface", HasCLI: true})
	var gotIDs []string
	for _, o := range ledger.Obligations {
		gotIDs = append(gotIDs, o.ID)
	}
	wantIDs := []string{"export:a.ts#a", "export:a.ts#b", "command:a.ts#run", "flag:a.ts#--v"}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("ids = %v, want %v", gotIDs, wantIDs)
	}
	var sites []string
	for _, u := range ledger.Unresolved {
		sites = append(sites, u.Site)
	}
	wantSites := []string{"a.ts:9", "a.ts:3", "a.ts:10"}
	if !reflect.DeepEqual(sites, wantSites) {
		t.Fatalf("sites = %v, want %v", sites, wantSites)
	}
	reports := map[Family]FamilyReport{}
	for _, f := range ledger.Families {
		reports[f.Family] = f
	}
	if reports[FamilyExport].Completeness != Partial || reports[FamilyExport].Count != 2 {
		t.Fatalf("export report = %+v", reports[FamilyExport])
	}
	if reports[FamilyCommand].Completeness != Enumerated || reports[FamilyCommand].Count != 1 {
		t.Fatalf("command report = %+v", reports[FamilyCommand])
	}
	if !reflect.DeepEqual(reports[FamilyCommand].Detectors, []string{"ts-surface", "commander"}) {
		t.Fatalf("command detectors = %v", reports[FamilyCommand].Detectors)
	}
	if reports[FamilyRoute].Completeness != NoneFound {
		t.Fatalf("route report = %+v, want none-found: a CLI entry exists, but no server entry point", reports[FamilyRoute])
	}
	if reports[FamilyEnv].Count != 0 || reports[FamilyEnv].Completeness != Unknown {
		t.Fatalf("env report = %+v", reports[FamilyEnv])
	}
	if ledger.Schema != Schema || len(ledger.Families) != len(AllFamilies) {
		t.Fatalf("schema=%q families=%d", ledger.Schema, len(ledger.Families))
	}
}

func TestLedgerJSONShapeAndRoundTrip(t *testing.T) {
	ledger := Assemble(Inventory{
		Exports: []Draft{draftsAt("a.ts", 3, FamilyExport, "export:a.ts#twice")},
	}, Context{Language: LangTS, Shape: "library"})
	raw, err := ledger.JSON()
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		`"schema": "rust-anything/obligations@1"`,
		`"language": "ts"`,
		`"family": "export"`,
		`"completeness": "complete"`,
		`"unit": null`,
		`"detail": null`,
		`"reason": null`,
		`"detectors": [`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("JSON missing %s:\n%s", want, text)
		}
	}
	var back Ledger
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(&back, ledger) {
		t.Fatalf("round trip differs:\n got %+v\nwant %+v", back, ledger)
	}
	textOut := ledger.Text()
	if !strings.Contains(textOut, "Obligations of the original (TypeScript/JavaScript, shape library)") ||
		!strings.Contains(textOut, "1 obligation; 5 families are not fully enumerated") {
		t.Fatalf("text output:\n%s", textOut)
	}
	if c, err := ParseFamily("route"); err != nil || c != FamilyRoute {
		t.Fatalf("ParseFamily(route) = (%q, %v)", c, err)
	}
	if _, err := ParseFamily("bogus"); err == nil || !strings.Contains(err.Error(), "unknown family `bogus`") {
		t.Fatalf("ParseFamily(bogus) error = %v", err)
	}
	if c, err := ParseCompleteness("none-found"); err != nil || c != NoneFound || !c.NeedsAttestation() {
		t.Fatalf("ParseCompleteness = (%q, %v)", c, err)
	}
}

func TestLedgerFromPlanUsesExportsAndParseErrors(t *testing.T) {
	unit := "a.ts"
	plan := &analyze.Report{
		Language: "typescript",
		Units: []analyze.Unit{{
			ID:          "a.ts",
			Files:       []string{"a.ts"},
			ParseErrors: true,
			Exports: []analyze.Export{
				{Name: "twice", Line: 2},
				{Name: "helper", Line: 5, Blocked: "state"},
			},
		}},
	}
	ledger := LedgerFromPlan(plan)
	if len(ledger.Obligations) != 2 {
		t.Fatalf("obligations = %+v, want both exports including blocked one", ledger.Obligations)
	}
	var twice, helper *Obligation
	for i := range ledger.Obligations {
		switch ledger.Obligations[i].ID {
		case "export:a.ts#twice":
			twice = &ledger.Obligations[i]
		case "export:a.ts#helper":
			helper = &ledger.Obligations[i]
		}
	}
	if twice == nil || twice.Site != "a.ts:2" || twice.Unit == nil || *twice.Unit != unit {
		t.Fatalf("twice obligation = %+v", twice)
	}
	if helper == nil || helper.Site != "a.ts:5" || helper.Unit == nil || *helper.Unit != unit {
		t.Fatalf("blocked export should still be an obligation: %+v", helper)
	}
	exportReport := ledger.Families[0]
	if exportReport.Family != FamilyExport || exportReport.Completeness != Partial || exportReport.Count != 2 {
		t.Fatalf("export report = %+v, want partial because of the parse error", exportReport)
	}
	if exportReport.Reason == nil || !strings.Contains(*exportReport.Reason, "could not be enumerated") ||
		!strings.Contains(*exportReport.Reason, "first at a.ts:1") {
		t.Fatalf("export reason = %v", exportReport.Reason)
	}
	// Surface and error-path families are not assumed absent when their detector is missing.
	for _, f := range ledger.Families[1:] {
		if f.Completeness != Unknown {
			t.Fatalf("%s = %s, want unknown", f.Family, f.Completeness)
		}
	}
}

func TestBuildReadsExportsFromATemporaryRepository(t *testing.T) {
	dir := t.TempDir()
	source := "export function twice(n: number): number {\n  return n * 2\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "a.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	ledger, err := Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ledger.Obligations) == 0 {
		t.Fatalf("no obligations: %+v", ledger)
	}
	found := false
	for _, o := range ledger.Obligations {
		if o.ID == "export:a.ts#twice" && o.Site == "a.ts:1" && o.Family == FamilyExport {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing twice obligation: %+v", ledger.Obligations)
	}
	if ledger.Families[0].Completeness != Complete {
		t.Fatalf("TS exports = %+v, want complete", ledger.Families[0])
	}
	if ledger.Language != LangTS {
		t.Fatalf("language = %q, want ts-normalized display; got name %q", ledger.Language, ledger.Language.Name())
	}
}

func TestLedgerFromPlanFindsGoExportsAcrossPackageFiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"a.go": "package p\n\nfunc helper() int { return 1 }\n",
		"b.go": "package p\n\nfunc Exported() int {\n\treturn helper() + 1\n}\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Analyze aggregates a Go package into one unit and loses the declaring file; the adapter
	// recovers it (and the true line) by locating the declaration.
	plan := &analyze.Report{
		Root:     dir,
		Language: "go",
		Units: []analyze.Unit{{
			ID:    ".",
			Files: []string{"a.go", "b.go"},
			Exports: []analyze.Export{
				{Name: "Exported", Line: 1},
			},
		}},
	}
	ledger := LedgerFromPlan(plan)
	if len(ledger.Obligations) != 1 {
		t.Fatalf("obligations = %+v", ledger.Obligations)
	}
	o := ledger.Obligations[0]
	if o.ID != "export:b.go#Exported" || o.Site != "b.go:3" {
		t.Fatalf("obligation = %+v, want export:b.go#Exported at b.go:3", o)
	}
	if o.Unit == nil || *o.Unit != "." {
		t.Fatalf("unit = %v, want the package unit", o.Unit)
	}
	report := ledger.Families[0]
	if report.Completeness != Partial || report.Reason == nil || !strings.Contains(*report.Reason, "Go scan") {
		t.Fatalf("export report = %+v, want partial with the Go export limit", report)
	}
	if ledger.Language != LangGo {
		t.Fatalf("language = %q, want go", ledger.Language)
	}
}
