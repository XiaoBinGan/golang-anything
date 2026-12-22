package spec

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeCase(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "spec", "cases"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "spec", "cases", name+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCaseFilesIgnoresAppConfigManifestAndMetadata(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "hello", `{"name":"hello"}`+"\n")
	for _, name := range []string{"golang-anything.json", "cases.json", "meta.json"} {
		if err := os.WriteFile(filepath.Join(dir, "spec", "cases", name), []byte("{not a case}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := CaseFiles(dir)
	if err != nil || !reflect.DeepEqual(files, []string{"hello"}) {
		t.Fatalf("CaseFiles=%v err=%v", files, err)
	}
	if o, err := Approve(dir, nil); err != nil || !o.OK || !reflect.DeepEqual(o.Approved, []string{"hello"}) {
		t.Fatalf("Approve=%+v err=%v", o, err)
	}
	if o, err := Check(dir, nil); err != nil || !o.OK || !reflect.DeepEqual(o.Checked, []string{"hello"}) {
		t.Fatalf("Check=%+v err=%v", o, err)
	}
}

func TestApproveAndCheck(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "spec", "cases", "hello.json")
	writeCase(t, dir, "hello", `{"name":"hello"}`+"\n")
	if o, err := Check(dir, nil); err != nil || o.OK || !reflect.DeepEqual(o.Unapproved, []string{"hello"}) {
		t.Fatalf("check before approve = %+v, %v", o, err)
	}
	if o, err := Approve(dir, nil); err != nil || !o.OK || !reflect.DeepEqual(o.Approved, []string{"hello"}) {
		t.Fatalf("approve = %+v, %v", o, err)
	}
	if o, err := Check(dir, nil); err != nil || !o.OK || !reflect.DeepEqual(o.Checked, []string{"hello"}) {
		t.Fatalf("check = %+v, %v", o, err)
	}
	if err := os.WriteFile(p, []byte(`{"name":"changed"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if o, err := Check(dir, nil); err != nil || o.OK || len(o.Changed) != 1 {
		t.Fatalf("changed check = %+v, %v", o, err)
	}
}

func TestCheckDetectsDeletedApprovedCase(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "alpha", `{"name":"alpha"}`+"\n")
	writeCase(t, dir, "beta", `{"name":"beta"}`+"\n")
	if o, err := Approve(dir, nil); err != nil || !o.OK || len(o.Approved) != 2 {
		t.Fatalf("approve = %+v, %v", o, err)
	}
	if err := os.Remove(filepath.Join(dir, "spec", "cases", "alpha.json")); err != nil {
		t.Fatal(err)
	}
	o, err := Check(dir, nil)
	if err != nil || o.OK {
		t.Fatalf("check after delete = %+v, %v", o, err)
	}
	if !reflect.DeepEqual(o.Missing, []string{"alpha"}) {
		t.Fatalf("missing = %v, want [alpha]", o.Missing)
	}
	if !reflect.DeepEqual(o.Checked, []string{"beta"}) {
		t.Fatalf("checked = %v, want [beta]", o.Checked)
	}
	// Checking a subset must not hide a deleted approved case.
	o, err = Check(dir, []string{"beta"})
	if err != nil || o.OK || !reflect.DeepEqual(o.Missing, []string{"alpha"}) {
		t.Fatalf("subset check after delete = %+v, %v", o, err)
	}
	// Re-approving drops the approval for the deleted file.
	if o, err := Approve(dir, nil); err != nil || !o.OK {
		t.Fatalf("re-approve = %+v, %v", o, err)
	}
	approved, err := readApproved(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := approved["alpha"]; ok {
		t.Fatalf("approval for deleted case was kept: %v", approved)
	}
	if o, err := Check(dir, nil); err != nil || !o.OK || !reflect.DeepEqual(o.Checked, []string{"beta"}) {
		t.Fatalf("check after re-approve = %+v, %v", o, err)
	}
	// Deleting the last case is reported as missing, not as "no cases".
	if err := os.Remove(filepath.Join(dir, "spec", "cases", "beta.json")); err != nil {
		t.Fatal(err)
	}
	o, err = Check(dir, nil)
	if err != nil || o.OK || !reflect.DeepEqual(o.Missing, []string{"beta"}) {
		t.Fatalf("check after deleting last case = %+v, %v", o, err)
	}
}

func TestApproveOnlyKeepsOtherApprovals(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "alpha", `{"name":"alpha"}`+"\n")
	writeCase(t, dir, "beta", `{"name":"beta"}`+"\n")
	if o, err := Approve(dir, []string{"alpha"}); err != nil || !o.OK || !reflect.DeepEqual(o.Approved, []string{"alpha"}) {
		t.Fatalf("approve alpha = %+v, %v", o, err)
	}
	o, err := Check(dir, nil)
	if err != nil || o.OK || !reflect.DeepEqual(o.Unapproved, []string{"beta"}) {
		t.Fatalf("check after partial approve = %+v, %v", o, err)
	}
	if o, err := Approve(dir, nil); err != nil || !o.OK {
		t.Fatalf("approve all = %+v, %v", o, err)
	}
	// Re-approving only beta must keep alpha's approval.
	writeCase(t, dir, "beta", `{"name":"beta","stdout":"b"}`+"\n")
	if o, err := Approve(dir, []string{"beta"}); err != nil || !o.OK || !reflect.DeepEqual(o.Approved, []string{"beta"}) {
		t.Fatalf("approve beta = %+v, %v", o, err)
	}
	if o, err := Check(dir, nil); err != nil || !o.OK || len(o.Checked) != 2 {
		t.Fatalf("check after partial re-approve = %+v, %v", o, err)
	}
}

func TestApproveRejectsUnknownCases(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "alpha", `{"name":"alpha"}`+"\n")
	if _, err := Approve(dir, []string{"alpha", "nope"}); err == nil {
		t.Fatal("unknown --case name accepted")
	}
	if _, err := os.Stat(approvedPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("approve wrote approved.json despite unknown case: %v", err)
	}
}

func TestMalformedCasesAreRejected(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"bad-json", `{"name":"x"`},
		{"unknown-field", `{"name":"x","extra":"x"}`},
		{"no-name", `{"args":[],"stdout":"x"}`},
		{"null", `null`},
		{"trailing", `{"name":"x"} {"name":"y"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeCase(t, dir, "case", tc.body)
			if _, err := Approve(dir, nil); err == nil {
				t.Fatal("Approve accepted malformed case")
			}
			if _, err := Check(dir, nil); err == nil {
				t.Fatal("Check accepted malformed case")
			}
		})
	}
}

func TestApprovedJSONNullIsHandled(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "alpha", `{"name":"alpha"}`+"\n")
	if err := os.WriteFile(approvedPath(dir), []byte("null\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if o, err := Check(dir, nil); err != nil || o.OK || !reflect.DeepEqual(o.Unapproved, []string{"alpha"}) {
		t.Fatalf("check with null approved = %+v, %v", o, err)
	}
	if o, err := Approve(dir, nil); err != nil || !o.OK {
		t.Fatalf("approve with null approved = %+v, %v", o, err)
	}
}
