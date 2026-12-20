package spec

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeDemoApp(t *testing.T, mainSrc string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "spec", "cases"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

const helloMain = "package main\nimport \"fmt\"\nfunc main(){ fmt.Println(\"hello\") }\n"

func TestRunCases(t *testing.T) {
	dir := writeDemoApp(t, helloMain)
	writeCase(t, dir, "hello", `{"name":"hello","args":[],"stdout":"hello\n"}`)
	writeCase(t, dir, "bad", `{"name":"bad","args":[],"stdout":"nope\n"}`)
	out, err := RunCases(dir)
	if err != nil || out.OK || out.Cases != 2 || out.Passed != 1 || !reflect.DeepEqual(out.Failed, []string{"bad"}) {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	// A filter runs and counts only the named case.
	out, err = RunCasesFor(dir, []string{"hello"})
	if err != nil || !out.OK || out.Cases != 1 || out.Passed != 1 {
		t.Fatalf("filtered out=%+v err=%v", out, err)
	}
	if _, err := RunCasesFor(dir, []string{"missing"}); err == nil {
		t.Fatal("unknown filter accepted")
	}
}

func TestRunCasesRejectsMalformedCase(t *testing.T) {
	dir := writeDemoApp(t, helloMain)
	writeCase(t, dir, "hello", `{"name":"hello","args":[],"stdout":"hello\n"}`)
	writeCase(t, dir, "extra", `{"name":"extra","args":[],"stdout":"hello\n","unknown":1}`)
	if _, err := RunCasesFor(dir, []string{"extra"}); err == nil {
		t.Fatal("unknown field accepted")
	}
	writeCase(t, dir, "noname", `{"args":[],"stdout":"hello\n"}`)
	if _, err := RunCasesFor(dir, []string{"noname"}); err == nil {
		t.Fatal("empty name accepted")
	}
}

func TestCheckWithRunStructured(t *testing.T) {
	dir := writeDemoApp(t, helloMain)
	writeCase(t, dir, "hello", `{"name":"hello","args":[],"stdout":"hello\n"}`)

	res, err := CheckWithRun(dir, nil, true)
	if err != nil || res.Check.OK || res.Run != nil || res.OK() {
		t.Fatalf("unapproved checkWithRun = %+v, %v", res, err)
	}

	if o, err := Approve(dir, nil); err != nil || !o.OK {
		t.Fatalf("approve = %+v, %v", o, err)
	}
	res, err = CheckWithRun(dir, nil, false)
	if err != nil || !res.Check.OK || res.Run != nil || !res.OK() {
		t.Fatalf("check only = %+v, %v", res, err)
	}
	raw, err := res.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("JSON is not valid: %v\n%s", err, raw)
	}
	if _, ok := doc["check"]; !ok {
		t.Fatalf("JSON lacks check: %s", raw)
	}
	if _, ok := doc["run"]; ok {
		t.Fatalf("JSON has run when run was false: %s", raw)
	}

	res, err = CheckWithRun(dir, nil, true)
	if err != nil || !res.Check.OK || res.Run == nil || !res.Run.OK || res.Run.Cases != 1 || res.Run.Passed != 1 || !res.OK() {
		t.Fatalf("checkWithRun = %+v, %v", res, err)
	}
	raw, err = res.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("JSON is not valid: %v\n%s", err, raw)
	}
	if _, ok := doc["run"]; !ok {
		t.Fatalf("JSON lacks run: %s", raw)
	}
}

func TestCheckWithRunReportsFailedCase(t *testing.T) {
	dir := writeDemoApp(t, helloMain)
	writeCase(t, dir, "wrong", `{"name":"wrong","args":[],"stdout":"nope\n"}`)
	if o, err := Approve(dir, nil); err != nil || !o.OK {
		t.Fatalf("approve = %+v, %v", o, err)
	}
	res, err := CheckWithRun(dir, nil, true)
	if err != nil || !res.Check.OK || res.Run == nil || res.Run.OK || res.OK() {
		t.Fatalf("failing checkWithRun = %+v, %v", res, err)
	}
	if !reflect.DeepEqual(res.Run.Failed, []string{"wrong"}) {
		t.Fatalf("failed = %v", res.Run.Failed)
	}
}
