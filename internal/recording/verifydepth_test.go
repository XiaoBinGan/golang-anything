package recording

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func nestedJSON(depth int) string {
	return strings.Repeat("[", depth) + "0" + strings.Repeat("]", depth)
}

func TestVerificationDepthBoundaryMatchesUpstream(t *testing.T) {
	if got := verificationDepthProblem(nestedJSON(verifyDepthLimit)); got != "" {
		t.Fatalf("depth %d was refused: %s", verifyDepthLimit, got)
	}
	if got := verificationDepthProblem(nestedJSON(verifyDepthLimit + 1)); !strings.Contains(got, "line 1 exceeds the verification depth limit of 2048") {
		t.Fatalf("depth %d problem = %q, want the upstream refusal", verifyDepthLimit+1, got)
	}
	// A scalar row cannot exceed the bound, and brackets inside a string are not containers.
	quoted := `{"text":"` + strings.Repeat("[{", verifyDepthLimit) + `"}`
	if got := verificationDepthProblem(quoted); got != "" {
		t.Fatalf("brackets inside a string counted as nesting: %s", got)
	}
	escaped := `{"text":"a\"` + strings.Repeat("[", verifyDepthLimit) + `","x":1}`
	if got := verificationDepthProblem(escaped); got != "" {
		t.Fatalf("an escaped quote changed the string boundary: %s", got)
	}
}

func TestVerifyRefusesDeepRowBeforeInspectingCases(t *testing.T) {
	dir := t.TempDir()
	text := `{"fn":"f","args":[0],"ok":0}` + "\n" + nestedJSON(verifyDepthLimit+1) + "\n"
	if err := os.WriteFile(filepath.Join(dir, CasesFile), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	v := Verify(dir, VerifyManifest{}, VerifyOptions{})
	if v.OK() || len(v.Problems) != 1 ||
		v.Problems[0] != "cases.jsonl line 2 exceeds the verification depth limit of 2048" {
		t.Fatalf("Verify problems = %#v, want only the line-2 depth refusal", v.Problems)
	}
	if v.Cases != 0 {
		t.Fatalf("Verify inspected %d cases after the depth refusal, want none", v.Cases)
	}
}
