package record

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/fingerprint"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func TestRecordingKeepsTheFingerprintFromBeforeTheOriginalEditsItself(t *testing.T) {
	requirePythonRecord(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	source := `import pathlib

MARK = '#' + ' edited'


def twice(n: int) -> int:
    p = pathlib.Path(__file__)
    t = p.read_text()
    if MARK not in t:
        p.write_text(t + MARK + '\n')
    return n * 2
`
	path := filepath.Join(root, "src", "calc.py")
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "port")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{
		ID:    "src/calc.py",
		Files: []string{"src/calc.py"},
		Exports: []analyze.Export{{
			Name:    "twice",
			Params:  []ts.Param{{Name: "n", Type: "int"}},
			Returns: "int",
		}},
	}
	sum, err := Run(Options{CrateDir: crate, Unit: unit, Count: 2})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	edited, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(edited), "# edited\n") {
		t.Fatalf("the original did not edit itself: %q", edited)
	}
	want := fingerprint.Of([]byte(source))
	if got := fingerprint.Of(edited); want == got {
		t.Fatal("the test original did not change its fingerprint")
	}
	if sum.Fingerprint != want {
		t.Fatalf("summary fingerprint = %s, want the source before the edit %s", sum.Fingerprint, want)
	}
	raw, err := os.ReadFile(filepath.Join(crate, "recorded-from.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]any
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved["sha256"] != want {
		t.Fatalf("recorded-from.json sha256 = %v, want the source before the edit %s; an original that edits itself was trusted", saved["sha256"], want)
	}
}
