package recording

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/restore"
)

func TestVerifyRestoresAnInterruptedFuzzRoundBeforeReading(t *testing.T) {
	_, crate, manifest, _ := newVerifyFixture(t, verifyCases)
	if _, err := restore.SavePoint(crate); err != nil {
		t.Fatalf("SavePoint: %v", err)
	}
	// A killed round left its fresh cases in cases.jsonl; only the snapshot has
	// the recording recorded-from.json was made for.
	if err := os.WriteFile(filepath.Join(crate, CasesFile), []byte("not a case line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v := Verify(crate, manifest, VerifyOptions{PerExport: true})
	if !v.OK() {
		t.Fatalf("Verify after interrupted fuzz = %+v, want restored recording", v)
	}
	if v.Cases != 2 {
		t.Fatalf("Verify read %d cases, want the two restored cases", v.Cases)
	}
	got, err := os.ReadFile(filepath.Join(crate, CasesFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != verifyCases {
		t.Fatalf("cases.jsonl = %q, want %q", got, verifyCases)
	}
	if _, err := os.Stat(restore.Dir(crate)); !os.IsNotExist(err) {
		t.Fatalf("restore snapshot still exists: %v", err)
	}
}

func TestVerifyReportsAnUnreadableInterruptedCopy(t *testing.T) {
	_, crate, manifest, _ := newVerifyFixture(t, verifyCases)
	if err := os.MkdirAll(restore.Dir(crate), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restore.Dir(crate), "present.txt"),
		[]byte("cases.jsonl\nnot-a-round-file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v := Verify(crate, manifest, VerifyOptions{})
	if v.OK() {
		t.Fatal("Verify accepted an invalid interrupted copy")
	}
	if len(v.Problems) != 1 || !strings.Contains(v.Problems[0],
		"the recording could not be restored from the copy an interrupted `fuzz` left") {
		t.Fatalf("problems = %v", v.Problems)
	}
	got, err := os.ReadFile(filepath.Join(crate, CasesFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != verifyCases {
		t.Fatalf("cases.jsonl was changed to %q", got)
	}
	if _, err := os.Stat(restore.Dir(crate)); err != nil {
		t.Fatalf("the invalid snapshot was discarded: %v", err)
	}
}
