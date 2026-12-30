package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Diff on a folder bridge never made says to run bridge first: it cannot know how to record a
// crate whose manifest does not exist.
func TestDiffOnAMissingFolderSaysToRunBridgeFirst(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "no-such-crate")
	err := runDiff([]string{dir}, false)
	if err == nil {
		t.Fatal("diff on a missing folder succeeded")
	}
	message := err.Error()
	for _, want := range []string{dir, "run `golang-anything bridge", " first"} {
		if !strings.Contains(message, want) {
			t.Errorf("error %q does not contain %q", message, want)
		}
	}
	if strings.Contains(message, "record") {
		t.Errorf("a missing manifest was answered with record advice: %q", message)
	}
}

// A bridged crate with no recording says to record; it must not send the person back to bridge.
func TestDiffOnABridgedCrateWithoutCasesSaysToRecordFirst(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"schema":"golang-anything/bridge@1","crate":"example.com/parity","unit":"port.go","files":["port.go"],"exports":[]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	err := runDiff([]string{dir}, false)
	if err == nil {
		t.Fatal("diff without a recording succeeded")
	}
	message := err.Error()
	if !strings.Contains(message, "run `golang-anything record` first") {
		t.Errorf("error %q does not say to record first", message)
	}
	if strings.Contains(message, "bridge") {
		t.Errorf("a crate without cases was answered with bridge advice: %q", message)
	}
}

// Under --json the missing recording is an error envelope with the not_recorded code, and the
// stderr line carries the same message.
func TestDiffWithoutCasesJSONIsNotRecorded(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"crate":"example.com/parity"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := runCLIProcess(t, "diff", "--json", dir)
	if got.code != 2 {
		t.Fatalf("exit code = %d, want 2; stdout=%q stderr=%q", got.code, got.stdout, got.stderr)
	}
	var env struct {
		Schema string `json:"schema"`
		Error  struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &env); err != nil {
		t.Fatalf("stdout is not one JSON envelope: %q (%v)", got.stdout, err)
	}
	if env.Schema != "golang-anything/error@1" || env.Error.Code != "not_recorded" {
		t.Fatalf("envelope = %+v, want code not_recorded", env)
	}
	if !strings.Contains(env.Error.Message, "run `golang-anything record` first") {
		t.Errorf("error message = %q", env.Error.Message)
	}
	if first, _, _ := strings.Cut(got.stderr, "\n"); !strings.HasPrefix(first, "error: ") {
		t.Errorf("stderr first line = %q, want an error: line", first)
	}
}
