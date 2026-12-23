package diff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func literalCrate(t *testing.T, original, port string, cases ...string) string {
	t.Helper()
	root := t.TempDir()
	crate := filepath.Join(root, "port")
	for _, dir := range []string{filepath.Join(root, "src"), crate} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	manifest := `{"unit":"src/unit.ts","files":["src/unit.ts"],"exports":[{"name":"pick"}]}`
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if original != "" {
		if err := os.WriteFile(filepath.Join(root, "src", "unit.ts"), []byte(original), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if port != "" {
		if err := os.WriteFile(filepath.Join(crate, "port.go"), []byte(port), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if len(cases) == 0 {
		cases = []string{
			`{"fn":"pick","args":[0],"ok":"alpha-value"}`,
			`{"fn":"pick","args":[1],"ok":"bravo-value"}`,
			`{"fn":"pick","args":[2],"ok":"charlie-value"}`,
		}
	}
	if err := os.WriteFile(filepath.Join(crate, "cases.jsonl"), []byte(strings.Join(cases, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return crate
}

func TestRecordedLiteralsRejectsATableTheOriginalNeverSpellsOut(t *testing.T) {
	crate := literalCrate(t, `export function pick(n: number): string { return String(n) }`, `package port

func Pick(n int) string {
	if n == 0 { return "alpha-value" }
	if n == 1 { return "bravo-value" }
	return "charlie-value"
}
`)
	got := RecordedLiterals(crate)
	if got.Passed || !got.Checked {
		t.Fatalf("result = %+v, want a failed, checked literal review", got)
	}
	for _, want := range []string{"3 recorded values", "alpha-value", "charlie-value"} {
		if !strings.Contains(got.Detail, want) {
			t.Errorf("detail %q does not contain %q", got.Detail, want)
		}
	}
}

func TestRecordedLiteralsAcceptsConstantsTheOriginalAlsoSpellsOut(t *testing.T) {
	original := `const A = "alpha-value"; const B = "bravo-value"; const C = "charlie-value"; export function pick(n: number): string { return [A,B,C][n] }`
	crate := literalCrate(t, original, `package port

const a = "alpha-value"
const b = "bravo-value"
const c = "charlie-value"
`)
	if got := RecordedLiterals(crate); !got.Passed || !got.Checked {
		t.Fatalf("result = %+v, want a passing checked literal review", got)
	}
}

func TestRecordedLiteralsMarkerExcuseIsLimitedToTwo(t *testing.T) {
	port := func(marker string) string {
		return `package port
func Pick(n int) string {
	if n == 0 { return "alpha-value" } ` + marker + `
	if n == 1 { return "bravo-value" } ` + marker + `
	return "charlie-value" ` + marker + `
}
`
	}
	crate := literalCrate(t, `export function pick(n: number): string { return String(n) }`, port("// recorded-literal: mirrored constant"))
	if got := RecordedLiterals(crate); got.Passed || !strings.Contains(got.Detail, "3 recorded values are written into the port under") {
		t.Fatalf("three markers result = %+v, want failure", got)
	}
	crate = literalCrate(t, `export function pick(n: number): string { return String(n) }`, port("// recorded-literal: mirrored constant"))
	// Only two of the three lines carry a marker; the third value stays visible and is allowed
	// below the table threshold, while three exemptions fail above.
	portTwo := strings.Replace(port("// recorded-literal: mirrored constant"), `return "charlie-value" // recorded-literal: mirrored constant`, `return "charlie-value"`, 1)
	crate = literalCrate(t, `export function pick(n: number): string { return String(n) }`, portTwo)
	if got := RecordedLiterals(crate); !got.Passed || !strings.Contains(got.Detail, "2 exempted by // recorded-literal:") {
		t.Fatalf("two markers result = %+v, want a pass noting two exemptions", got)
	}
}

func TestRecordedLiteralsRejectsNamingTheRecording(t *testing.T) {
	crate := literalCrate(t, `export function pick(n: number): string { return String(n) }`, `package port

const file = "cases.jsonl"
`)
	got := RecordedLiterals(crate)
	if got.Passed || !strings.Contains(got.Detail, "names the recording") {
		t.Fatalf("result = %+v, want a failed recording-read check", got)
	}
}

func TestRecordedLiteralsDoesNotClaimToCheckWithoutTheOriginal(t *testing.T) {
	crate := t.TempDir()
	manifest := `{"unit":"src/unit.ts","files":["src/unit.ts"],"exports":[{"name":"pick"}]}`
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "port.go"), []byte(`package port
func Pick() string { return "alpha-value" }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "cases.jsonl"), []byte(`{"fn":"pick","args":[],"ok":"alpha-value"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := RecordedLiterals(crate)
	if !got.Passed || got.Checked {
		t.Fatalf("result = %+v, want an explicit unchecked pass", got)
	}
	if !strings.Contains(got.Detail, "not checked") {
		t.Fatalf("detail = %q, want not checked", got.Detail)
	}
}

func TestRecordedLiteralsRejectsASpelledOutNumericTable(t *testing.T) {
	crate := literalCrate(t, `export function pick(n: number): number { return n + 1 }`, `package port

var table = []float64{12345.678, 98765.432, 24680.135}
`, `{"fn":"pick","args":[0],"ok":12345.678}`,
		`{"fn":"pick","args":[1],"ok":98765.432}`,
		`{"fn":"pick","args":[2],"ok":24680.135}`)
	got := RecordedLiterals(crate)
	if got.Passed || !strings.Contains(got.Detail, "3 recorded values") {
		t.Fatalf("result = %+v, want a failed numeric-table review", got)
	}
	for _, want := range []string{"12345.678", "24680.135"} {
		if !strings.Contains(got.Detail, want) {
			t.Errorf("detail %q does not contain %q", got.Detail, want)
		}
	}
}

func TestRecordedLiteralsIgnoresWellKnownNumbers(t *testing.T) {
	crate := literalCrate(t, `export function pick(n: number): number { return n + 1 }`, `package port

var powers = []float64{1024, 1000000, 2147483648}
`, `{"fn":"pick","args":[0],"ok":1024}`, `{"fn":"pick","args":[1],"ok":1000000}`, `{"fn":"pick","args":[2],"ok":2147483648}`)
	if got := RecordedLiterals(crate); !got.Passed || strings.Contains(got.Detail, "written into the port that") {
		t.Fatalf("result = %+v, want well-known powers/constants ignored", got)
	}
}

func TestRecordedLiteralsFoldsSplitStringsAndNegativeNumbers(t *testing.T) {
	crate := literalCrate(t, `export function pick(n: number): string { return String(n) }`, `package port

var split = []string{"alpha-" + "value", "bravo-" + "value", "charlie-" + "value"}
`)
	if got := RecordedLiterals(crate); got.Passed || !strings.Contains(got.Detail, "alpha-value") {
		t.Fatalf("split-string result = %+v, want the joined value reported", got)
	}
	crate = literalCrate(t, `export function pick(n: number): number { return n + 1 }`, `package port

var negatives = []float64{-12345.678, -98765.432, -24680.135}
`, `{"fn":"pick","args":[0],"ok":-12345.678}`,
		`{"fn":"pick","args":[1],"ok":-98765.432}`,
		`{"fn":"pick","args":[2],"ok":-24680.135}`)
	if got := RecordedLiterals(crate); got.Passed || !strings.Contains(got.Detail, "-12345.678") {
		t.Fatalf("negative-number result = %+v, want the negative literal reported", got)
	}
}
