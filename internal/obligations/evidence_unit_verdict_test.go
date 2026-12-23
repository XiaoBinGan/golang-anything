package obligations

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func evidenceUnitTestDetail(s string) *string { return &s }

func evidenceUnitTestError(id, name, file, statement string) Obligation {
	return Obligation{
		ID: id, Family: FamilyErrorPath, Name: name, Site: file + ":1",
		Detail: evidenceUnitTestDetail(statement),
	}
}

func evidenceUnitTestCrate(manifest evidenceUnitManifest, cases []evidenceUnitCase) evidenceUnitIndexCrate {
	if manifest.Unit == "" {
		manifest.Unit = "src/a.ts"
	}
	return evidenceUnitIndexCrate{Folder: "c", Manifest: manifest, Cases: cases}
}

func evidenceUnitTestManifest() evidenceUnitManifest {
	return evidenceUnitManifest{
		Unit:     "src/a.ts",
		Language: LangTS,
		Exports: []ts.ExportedFn{
			{Name: "f", File: "src/a.ts", Params: []ts.Param{{Name: "x"}}},
			{Name: "covered", File: "src/a.ts"},
		},
		Classes: []ts.ExportedClass{
			{
				Name: "C", File: "src/a.ts",
				Methods: []ts.ExportedFn{{Name: "m"}, {Name: "n"}, {Name: "C.o"}},
			},
			{Name: "D", File: "src/b.ts", Methods: []ts.ExportedFn{{Name: "D.k"}}},
		},
	}
}

func TestEvidenceUnitThrownParsesSimpleAndTemplateMessages(t *testing.T) {
	simple := func(ty, message string) evidenceUnitThrown {
		return evidenceUnitThrown{Kind: evidenceThrownSimple, Ty: ty, Message: message}
	}
	template := func(ty string, parts ...string) evidenceUnitThrown {
		return evidenceUnitThrown{Kind: evidenceThrownTemplate, Ty: ty, Parts: parts}
	}
	for _, test := range []struct {
		statement string
		want      evidenceUnitThrown
	}{
		{"throw new Error('empty input')", simple("Error", "empty input")},
		{`throw new RangeError("not a number");`, simple("RangeError", "not a number")},
		{"throw TypeError( 'bad type' )", simple("TypeError", "bad type")},
		{`raise ValueError("bad value")`, simple("ValueError", "bad value")},
		{"raise errors.Bad('too bad')", simple("errors.Bad", "too bad")},
		{"throw new Error(`no holes`)", template("Error", "no holes")},
		{"throw new Error(`Config ${file}: unknown key ${JSON.stringify(k)}. Use x.`);",
			template("Error", "Config ", ": unknown key ", ". Use x.")},
		{"throw new Error(`bad ${a.map((x) => { return x }).join('}')} end`)",
			template("Error", "bad ", " end")},
		{"throw new Error(`${a}: ${b}`)", template("Error", "", ": ", "")},
	} {
		if got := evidenceUnitThrownParse(test.statement); !reflect.DeepEqual(got, test.want) {
			t.Fatalf("parse(%q) = %#v, want %#v", test.statement, got, test.want)
		}
	}
	if got := evidenceUnitSimpleName("errors.Bad"); got != "Bad" {
		t.Fatalf("simple name = %q", got)
	}
}

func TestEvidenceUnitThrownLeavesUnreadableFormsUnbound(t *testing.T) {
	for _, statement := range []string{
		"throw e",
		"throw new Error(msg)",
		"raise ValueError(f'bad {x}')",
		"raise ValueError(rf\"bad {x}\")",
		"raise ValueError(b'bytes')",
		"throw new Error('it\\'s bad')",
		"raise ValueError('''bad''')",
		"throw new Error('unclosed)",
		"throw new Error('')",
		"throw new Error('a' + x)",
		"throw new Error('abc', { cause: e })",
		"raise ValueError('abc', 2)",
		"raise ValueError(\"a\" \"b\")",
		"raise ValueError('abc') from err",
		"throw new Error('abc').foo",
		"raise",
		"return 1",
		"throw new Error(`bad ${x}`);;",
		"throw new Error(`bad\\n${x}`)",
		"throw new Error(`bad ${`x`}`)",
		"throw new Error(`bad ${n /* } */} end`)",
		"throw new Error(`bad ${s.replace(/}/g, '')} end`)",
		"throw new Error(`bad ${a / b} end`)",
		"throw new Error(`bad ${x}`, { cause: e })",
		"throw new Error(`bad ${x}`",
		"throw new Error(``)",
	} {
		if got := evidenceUnitThrownParse(statement); got.Kind != evidenceThrownUnreadable {
			t.Fatalf("parse(%q) = %#v, want unreadable", statement, got)
		}
	}
}

func TestEvidenceUnitTemplatePatternAnchorsAndFoldsWhitespace(t *testing.T) {
	fits := func(parts []string, message string) bool {
		re, ok := evidenceUnitPattern(parts)
		return ok && re.MatchString(message)
	}
	parts := []string{"Config ", ": key ", "."}
	for _, message := range []string{"Config a/b: key \"x\".", "Config : key ."} {
		if !fits(parts, message) {
			t.Fatalf("template did not fit %q", message)
		}
	}
	for _, message := range []string{"x Config a: key b.", "Config a: key b. x", "Config a. : key b"} {
		if fits(parts, message) {
			t.Fatalf("template loosely fit %q", message)
		}
	}
	if fits([]string{"ab", "ba"}, "aba") {
		t.Fatal("parts matched in the wrong order")
	}
	for _, message := range []string{"bad\n1 end", "bad \t 1  end", "bad  end"} {
		if !fits([]string{"bad ", " end"}, message) {
			t.Fatalf("whitespace message %q did not fit", message)
		}
	}
	for _, message := range []string{"bad1 end", "bad end"} {
		if fits([]string{"bad ", " end"}, message) {
			t.Fatalf("non-space separator %q fit", message)
		}
	}
	if !fits([]string{"exact text"}, "exact\ntext") || fits([]string{"exact"}, "exact!") {
		t.Fatal("literal template anchoring is wrong")
	}
}

func TestEvidenceUnitOutcomeShapesAndRivalCompetition(t *testing.T) {
	text := func(s string) *string { return &s }
	check := func(name string, value map[string]any, python bool, wantKind evidenceUnitOutcomeKind, wantTy *string, wantMessage string) {
		t.Helper()
		got := evidenceUnitOutcomeOf(value, python)
		if got.Kind != wantKind || !reflect.DeepEqual(got.Ty, wantTy) || got.Message != wantMessage {
			t.Fatalf("%s: outcome = %#v, want kind=%d ty=%v message=%q", name, got, wantKind, wantTy, wantMessage)
		}
	}
	check("ts string", map[string]any{"error": "not a number"}, false, evidenceOutcomeFailed, nil, "not a number")
	check("ts object", map[string]any{"error": map[string]any{"name": "RangeError", "message": "not a number"}}, false, evidenceOutcomeFailed, text("RangeError"), "not a number")
	check("python keeps colons in message", map[string]any{"error": "ValueError: bad: really"}, true, evidenceOutcomeFailed, text("ValueError"), "bad: really")
	check("python needs a type", map[string]any{"error": "no type here"}, true, evidenceOutcomeOpaque, nil, "")
	check("typed language", map[string]any{"error": "bad", "error_type": "IllegalArgumentException"}, false, evidenceOutcomeFailed, text("IllegalArgumentException"), "bad")
	check("panic", map[string]any{"panic": "boom"}, false, evidenceOutcomeOpaque, nil, "")
	check("pass", map[string]any{"ok": 1}, false, evidenceOutcomePassed, nil, "")

	rival := evidenceUnitSibling{
		ID: "other", Thrown: evidenceUnitThrown{Kind: evidenceThrownSimple, Ty: "Error", Message: "same words"},
	}
	rival.Writes, _ = evidenceUnitPattern([]string{"same words"})
	failure := evidenceUnitFailure{Message: "same  words", Ty: text("TypeError")}
	if !evidenceUnitCompetes(&rival, &failure, []string{"same words"}, "Error") {
		t.Fatal("untyped rival did not compete")
	}
	failure.Ty = text("RangeError")
	if evidenceUnitCompetes(&rival, &failure, []string{"same words"}, "RangeError") {
		t.Fatal("rival of a different type competed")
	}
	unreadable := evidenceUnitSibling{ID: "raw", Thrown: evidenceUnitThrown{Kind: evidenceThrownUnreadable}, Statement: "throw new Error(prefix + 'suffix')"}
	if !evidenceUnitCompetes(&unreadable, &failure, []string{"prefix"}, "Error") || evidenceUnitCompetes(&unreadable, &failure, []string{"not present"}, "Error") {
		t.Fatal("unreadable rival competition is wrong")
	}
}

func TestEvidenceUnitCoverageAndFileComparison(t *testing.T) {
	unit := func(s string) *string { return &s }
	if !evidenceUnitCovers("src/parse.ts", "src/parse.ts", nil) ||
		!evidenceUnitCovers("src/", "src/parse.ts", nil) ||
		!evidenceUnitCovers("src", "src/parse.ts", nil) ||
		!evidenceUnitCovers("other", "src/x.ts", unit("other")) ||
		evidenceUnitCovers("src/other.ts", "src/parse.ts", nil) ||
		evidenceUnitCovers("sr", "src/parse.ts", nil) ||
		evidenceUnitCovers("", "src/parse.ts", nil) {
		t.Fatal("unit coverage differs from the upstream folder/file rule")
	}
	if !evidenceUnitSameFile(`src\parse.ts`, "src/parse.ts") || evidenceUnitSameFile("src/parse.tsx", "src/parse.ts") {
		t.Fatal("manifest file comparison does not normalize slashes")
	}
}

func TestEvidenceUnitManifestVerdictsForFunctionsClassesAndMethods(t *testing.T) {
	manifest := evidenceUnitTestManifest()
	cases := evidenceUnitCasesFromLines(t,
		`{"fn":"covered","args":[],"ok":1}`,
		`{"class":"C","ctor":[],"calls":[{"method":"m","args":[]}],"results":[{"ok":true},{"ok":1}]}`,
		`{"class":"C","ctor":[],"calls":[{"method":"o","args":[]}],"results":[{"error":"ctor failed"}]}`,
	)
	index := newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, cases)}, Ledger{Language: LangTS}, nil)

	test := func(name string, o Obligation, rule, note, candidate string) {
		t.Helper()
		got := index.export(o)
		if got.Rule != rule || got.Note != note || got.Candidate != candidate {
			t.Fatalf("%s: verdict = %#v, want rule=%q note=%q candidate=%q", name, got, rule, note, candidate)
		}
	}
	test("covered fn", Obligation{Name: "covered", Site: "src/a.ts:1"}, "unit-fn", "", "")
	test("uncased fn", Obligation{Name: "f", Site: "src/a.ts:1"}, "", `bridged in c, but no recorded case calls `+"`f`", `{"fn":"f","args":["<x>"]}`)
	test("class", Obligation{Name: "C", Site: "src/a.ts:1"}, "unit-class", "", "")
	test("aligned method", Obligation{Name: "C.m", Site: "src/a.ts:1"}, "unit-method", "", "")
	test("uncased method", Obligation{Name: "C.n", Site: "src/a.ts:1"}, "", `no recorded case calls `+"`C.n`", `{"class":"C","ctor":[],"calls":[{"method":"n","args":["<arg>"]}]}`)
	test("unaligned method", Obligation{Name: "C.o", Site: "src/a.ts:1"}, "", `unit:c:3 call it, but their recorded results do not line up with the calls (the constructor failed?)`, `{"class":"C","ctor":[],"calls":[{"method":"o","args":["<arg>"]}]}`)
	test("constructor", Obligation{Name: "C.constructor", Site: "src/a.ts:1"}, "", "a constructor is not linked automatically: bind a case", `{"class":"C","ctor":[],"calls":[{"method":"<method>","args":["<arg>"]}]}`)
	test("unlisted accessor", Obligation{Name: "C.size", Site: "src/a.ts:1"}, "", "not a method the bridge lists (a getter, a setter, a field or an accessor): bind a case", `{"class":"C","ctor":[],"calls":[{"method":"size","args":["<arg>"]}]}`)
	test("foreign file", Obligation{Name: "elsewhere", Site: "src/z.ts:1"}, "", "not an export of any bridged unit: bridge it, or bind a case", `{"fn":"elsewhere","args":["<arg>"]}`)

	empty := newEvidenceUnitIndex(nil, Ledger{}, nil)
	got := empty.export(Obligation{Name: "f", Site: "src/a.ts:1"})
	if got.Note != "no unit crate under rust/ lists it: bridge the unit and record its cases" {
		t.Fatalf("empty index note = %q", got.Note)
	}
}

func TestEvidenceUnitJSOnlyPrecedesManifestExports(t *testing.T) {
	manifest := evidenceUnitManifest{
		Unit: "src", Language: LangTS,
		JSOnly:  []evidenceUnitJSOnly{{Name: "native", File: `src\a.ts`, Reason: "uses a native handle"}},
		Exports: []ts.ExportedFn{{Name: "native", File: "src/a.ts"}},
	}
	cases := evidenceUnitCasesFromLines(t, `{"fn":"native","args":[],"ok":1}`)
	index := newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, cases)}, Ledger{}, nil)
	got := index.export(Obligation{Name: "native", Site: "src/a.ts:1"})
	if got.Rule != "" || got.Note != "kept in the original, not bridged: uses a native handle" ||
		got.Candidate != `{"fn":"native","args":["<arg>"]}` {
		t.Fatalf("js-only verdict = %#v", got)
	}
}

func TestEvidenceUnitTypeScriptLocalExportAliasResolvesErrorsAndClasses(t *testing.T) {
	source := "function local() { throw new Error('bad') }\nclass Local { m() { throw new Error('no') } }\nexport { local as publicName, Local as Public };\n"
	manifest := evidenceUnitManifest{
		Unit: "src/a.ts", Language: LangTS,
		Exports: []ts.ExportedFn{{Name: "publicName", File: "src/a.ts"}},
		Classes: []ts.ExportedClass{{Name: "Public", File: "src/a.ts", Methods: []ts.ExportedFn{{Name: "m"}}}},
	}
	cases := evidenceUnitCasesFromLines(t,
		`{"fn":"publicName","args":[],"error":"bad","error_type":"Error"}`,
		`{"class":"Public","ctor":[],"calls":[{"method":"m","args":[]}],"results":[{"ok":true},{"error":"no"}]}`,
	)
	ledger := Ledger{
		Language: LangTS,
		Obligations: []Obligation{
			evidenceUnitTestError("fn-error", "local", "src/a.ts", "throw new Error('bad')"),
			evidenceUnitTestError("method-error", "Local.m", "src/a.ts", "throw new Error('no')"),
		},
	}
	index := newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, cases)}, ledger,
		func(file string) (string, bool) { return source, file == "src/a.ts" })
	for _, o := range ledger.Obligations {
		if got := index.error(o); !got.matched() || got.Rule != "error-message" {
			t.Fatalf("alias error for %s = %#v", o.Name, got)
		}
	}
}

func TestEvidenceUnitErrorVerdictRequiresExactMessageAndType(t *testing.T) {
	manifest := evidenceUnitManifest{
		Unit: "src/a.ts", Language: LangTS,
		Exports: []ts.ExportedFn{{Name: "f", File: "src/a.ts"}},
	}
	cases := evidenceUnitCasesFromLines(t,
		`{"fn":"f","args":[],"error":"bad","error_type":"Error"}`,
		`{"fn":"f","args":[],"error":{"name":"RangeError","message":"bad"}}`,
	)
	ledger := Ledger{Language: LangTS, Obligations: []Obligation{
		evidenceUnitTestError("target", "f", "src/a.ts", "throw new Error('bad')"),
	}}
	index := newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, cases)}, ledger, nil)
	got := index.error(ledger.Obligations[0])
	if !got.matched() || got.Rule != "error-message" || !reflect.DeepEqual(got.Cases, []string{"unit:c:1"}) {
		t.Fatalf("matching error verdict = %#v", got)
	}

	other := evidenceUnitTestError("range", "f", "src/a.ts", "throw new RangeError('bad')")
	ledger.Obligations = append(ledger.Obligations, other)
	index = newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, cases)}, ledger, nil)
	got = index.error(other)
	if !got.matched() || !reflect.DeepEqual(got.Cases, []string{"unit:c:2"}) {
		t.Fatalf("typed literal verdict = %#v", got)
	}
	syntax := evidenceUnitTestError("syntax", "f", "src/a.ts", "throw new SyntaxError('bad')")
	ledger.Obligations = append(ledger.Obligations, syntax)
	index = newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, cases)}, ledger, nil)
	got = index.error(syntax)
	if got.matched() || !strings.Contains(got.Note, "no recorded failure of `f` has exactly this message (`bad`) and this type (`SyntaxError`)") {
		t.Fatalf("missing typed literal verdict = %#v", got)
	}
}

func TestEvidenceUnitErrorVerdictRejectsThinTemplatesAndReportsAmbiguity(t *testing.T) {
	manifest := evidenceUnitManifest{
		Unit: "src/a.ts", Language: LangTS,
		Exports: []ts.ExportedFn{{Name: "f", File: "src/a.ts"}},
	}
	cases := evidenceUnitCasesFromLines(t,
		`{"fn":"f","args":[],"error":"bad value end","error_type":"Error"}`,
	)
	thin := evidenceUnitTestError("thin", "f", "src/a.ts", "throw new Error(`${a}: ${b}`)")
	index := newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, cases)},
		Ledger{Language: LangTS, Obligations: []Obligation{thin}}, nil)
	if got := index.error(thin); got.matched() || got.Note != "the message is a template with too little fixed text: bind a case" {
		t.Fatalf("thin template verdict = %#v", got)
	}

	target := evidenceUnitTestError("target", "f", "src/a.ts", "throw new Error(`bad ${x} end`)")
	literal := evidenceUnitTestError("literal", "f", "src/a.ts", "throw new Error('bad value end')")
	ledger := Ledger{Language: LangTS, Obligations: []Obligation{target, literal}}
	index = newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, cases)}, ledger, nil)
	got := index.error(target)
	want := "unit:c:1 fail with a message another error path could also write (same type, or a type the case does not record): bind a case"
	if got.matched() || got.Note != want {
		t.Fatalf("ambiguous template verdict = %#v, want note %q", got, want)
	}
	wantCandidate := `{"fn":"f","args":["<input that reaches: throw new Error(` + "`bad ${x} end`" + `)>"]}`
	if got.Candidate != wantCandidate {
		t.Fatalf("ambiguous template candidate = %s", got.Candidate)
	}

	unreadable := evidenceUnitTestError("raw", "f", "src/a.ts", "throw e")
	index = newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, cases)},
		Ledger{Language: LangTS, Obligations: []Obligation{unreadable}}, nil)
	if got := index.error(unreadable); got.matched() || got.Note != "the message is not an error built with a message literal: bind a case" {
		t.Fatalf("unreadable verdict = %#v", got)
	}
	module := evidenceUnitTestError("module", "(module)", "src/a.ts", "throw new Error('x')")
	index = newEvidenceUnitIndex(nil, Ledger{Obligations: []Obligation{module}}, nil)
	got = index.error(module)
	if got.matched() || got.Note != "raised at module level, outside any function: bind a case" || got.Candidate != "" {
		t.Fatalf("module verdict = %#v", got)
	}
}

func TestEvidenceUnitMethodErrorUsesAlignedResults(t *testing.T) {
	manifest := evidenceUnitManifest{
		Unit: "src/a.ts", Language: LangTS,
		Classes: []ts.ExportedClass{{Name: "C", File: "src/a.ts", Methods: []ts.ExportedFn{{Name: "m"}}}},
	}
	cases := evidenceUnitCasesFromLines(t,
		`{"class":"C","ctor":[],"calls":[{"method":"m","args":[]}],"results":[{"ok":true},{"error":{"name":"RangeError","message":"bad"}}]}`,
		`{"class":"C","ctor":[],"calls":[{"method":"m","args":[]}],"results":[{"error":"ctor failed"}]}`,
	)
	o := evidenceUnitTestError("method", "C.m", "src/a.ts", "throw new RangeError('bad')")
	index := newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, cases)},
		Ledger{Language: LangTS, Obligations: []Obligation{o}}, nil)
	got := index.error(o)
	if !got.matched() || !reflect.DeepEqual(got.Cases, []string{"unit:c:1"}) {
		t.Fatalf("method error verdict = %#v", got)
	}
}

func TestEvidenceUnitReachMatchesAmbiguousTemplatesAndConstructors(t *testing.T) {
	manifest := evidenceUnitManifest{
		Unit: "src/a.ts", Language: LangTS,
		Exports: []ts.ExportedFn{{Name: "f", File: "src/a.ts"}},
	}
	failure := evidenceUnitCasesFromLines(t, `{"fn":"f","args":[],"error":"bad value end","error_type":"Error"}`)
	ambiguous := []Obligation{
		evidenceUnitTestError("target", "f", "src/a.ts", "throw new Error(`bad ${x} end`)"),
		evidenceUnitTestError("literal", "f", "src/a.ts", "throw new Error('bad value end')"),
	}
	index := newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, failure)},
		Ledger{Language: LangTS, Obligations: ambiguous}, nil)
	if got := index.error(ambiguous[0]); got.matched() {
		t.Fatalf("template should need reach to explain the ambiguity: %#v", got)
	}
	if got := index.reach(ambiguous[0]); got.Kind != evidenceUnitReachUnknown {
		t.Fatalf("reach of a template stays unknown = %#v", got)
	}

	classManifest := evidenceUnitManifest{
		Unit: "src/a.ts", Language: LangTS,
		Classes: []ts.ExportedClass{{Name: "C", File: "src/a.ts", Methods: []ts.ExportedFn{{Name: "m"}}}},
	}
	ctor := evidenceUnitTestError("ctor", "C.constructor", "src/a.ts", "throw new Error('ctor failed')")
	ctorCases := evidenceUnitCasesFromLines(t,
		`{"class":"C","ctor":[],"calls":[{"method":"m","args":[]}],"results":[{"error":{"name":"Error","message":"ctor failed"}}]}`,
	)
	ledger := Ledger{Language: LangTS, Obligations: []Obligation{ctor}}
	index = newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(classManifest, ctorCases)}, ledger, nil)
	if got := index.reach(ctor); got.Kind != evidenceUnitReached {
		t.Fatalf("constructor reach = %#v", got)
	}

	reached := evidenceUnitReachErrors(classManifest, ctorCases, []Obligation{ctor})
	if len(reached) != 1 || reached[0].Kind != evidenceUnitReached {
		t.Fatalf("reach errors helper = %#v", reached)
	}
}

func TestEvidenceUnitReachMissesAndUnknowns(t *testing.T) {
	manifest := evidenceUnitManifest{
		Unit: "src/a.ts", Language: LangTS,
		Exports: []ts.ExportedFn{{Name: "f", File: "src/a.ts"}},
	}
	other := evidenceUnitCasesFromLines(t, `{"fn":"f","args":[],"error":"other","error_type":"Error"}`)
	o := evidenceUnitTestError("target", "f", "src/a.ts", "throw new Error('wanted')")
	index := newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, other)},
		Ledger{Language: LangTS, Obligations: []Obligation{o}}, nil)
	got := index.reach(o)
	if got.Kind != evidenceUnitMissed || got.Note != `{"fn":"f","args":["<input that reaches: throw new Error('wanted')>"]}` {
		t.Fatalf("missed reach = %#v", got)
	}

	panicked := evidenceUnitCasesFromLines(t, `{"fn":"f","args":[],"panic":"boom"}`)
	index = newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, panicked)},
		Ledger{Language: LangTS, Obligations: []Obligation{o}}, nil)
	if got := index.reach(o); got.Kind != evidenceUnitReachUnknown {
		t.Fatalf("opaque reach = %#v", got)
	}

	template := evidenceUnitTestError("template", "f", "src/a.ts", "throw new Error(`wanted ${x}`)")
	index = newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, other)},
		Ledger{Language: LangTS, Obligations: []Obligation{template}}, nil)
	got = index.reach(template)
	if got.Kind != evidenceUnitReachUnknown || !strings.Contains(got.Note, "no recorded failure") {
		t.Fatalf("template reach = %#v", got)
	}
}

func TestEvidenceUnitReachUnderstandsPythonKeyErrorQuoting(t *testing.T) {
	manifest := evidenceUnitManifest{
		Unit: "app.py", Language: LangPython,
		Exports: []ts.ExportedFn{{Name: "f", File: "app.py"}},
	}
	o := evidenceUnitTestError("key", "f", "app.py", "raise KeyError('missing')")
	cases := evidenceUnitCasesFromLines(t, `{"fn":"f","args":[],"error":"KeyError: 'missing'"}`)
	index := newEvidenceUnitIndex([]evidenceUnitIndexCrate{evidenceUnitTestCrate(manifest, cases)},
		Ledger{Language: LangPython, Obligations: []Obligation{o}}, nil)
	if got := index.error(o); got.matched() {
		t.Fatalf("literal KeyError verdict should not match the quoted message: %#v", got)
	}
	if got := index.reach(o); got.Kind != evidenceUnitReached {
		t.Fatalf("KeyError reach = %#v", got)
	}
}

func TestEvidenceUnitReachErrorsUsesOriginalTextUnderManifestRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	source := "function local() { throw new Error('bad') }\nexport { local as publicName };\n"
	if err := os.WriteFile(filepath.Join(root, "src", "a.ts"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := evidenceUnitManifest{
		Unit: "src/a.ts", Language: LangTS, Root: root,
		Exports: []ts.ExportedFn{{Name: "publicName", File: "src/a.ts"}},
	}
	cases := evidenceUnitCasesFromLines(t,
		`{"fn":"publicName","args":[],"error":"bad","error_type":"Error"}`,
	)
	o := evidenceUnitTestError("alias", "local", "src/a.ts", "throw new Error('bad')")
	got := evidenceUnitReachErrors(manifest, cases, []Obligation{o})
	if len(got) != 1 || got[0].Kind != evidenceUnitReached {
		t.Fatalf("reach with an export alias = %#v", got)
	}
}
