package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckGateGoTestReportsFailingAndPassingTests(t *testing.T) {
	dir := writeGateBudgetFixture(t, map[string]string{
		"go.mod":  "module example.com/port\n\ngo 1.26\n",
		"port.go": "package port\n\nfunc Answer() int { return 42 }\n",
	})
	testPath := filepath.Join(dir, "port_test.go")
	failing := `package port

import "testing"

func TestGatePortFails(t *testing.T) {
	if Answer() != 7 {
		t.Fatal("wrong answer")
	}
}
`
	if err := os.WriteFile(testPath, []byte(failing), 0o644); err != nil {
		t.Fatal(err)
	}
	review := checkGateGoTest(dir)
	if review == nil || review.Passed {
		t.Fatalf("failing test passed gate review: %+v", review)
	}
	for _, want := range []string{"go test ./... failed", "TestGatePortFails", "wrong answer", "fix the failing tests"} {
		if !strings.Contains(review.Detail+" "+review.Fix, want) {
			t.Fatalf("failure review = %+v, want %q", review, want)
		}
	}

	passing := strings.Replace(failing, "!= 7", "!= 42", 1)
	if err := os.WriteFile(testPath, []byte(passing), 0o644); err != nil {
		t.Fatal(err)
	}
	review = checkGateGoTest(dir)
	if review == nil || !review.Passed || !strings.Contains(review.Detail, "go test ./... passed") {
		t.Fatalf("passing test review = %+v", review)
	}
}

func TestGateRunsGoTestsAndAuditsTheirOutcome(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testPath := filepath.Join(crate, "port_test.go")
	failing := "package port\n\nimport \"testing\"\n\nfunc TestGateCount(t *testing.T) {\n\tt.Fatal(\"intentional gate failure\")\n}\n"
	if err := os.WriteFile(testPath, []byte(failing), 0o644); err != nil {
		t.Fatal(err)
	}

	err := runDiff([]string{crate}, true)
	if err == nil || !strings.Contains(err.Error(), "gate: go test:") || !strings.Contains(err.Error(), "TestGateCount") {
		t.Fatalf("gate with a failing port test = %v", err)
	}
	entry := gateAuditEntryForTest(t, crate)
	if entry.Gate == nil || entry.Gate.Passed || !containsAuditName(entry.Gate.Failed, "go test") {
		t.Fatalf("failed go test audit = %+v, want go test in failed checks", entry.Gate)
	}

	passing := "package port\n\nimport \"testing\"\n\nfunc TestGateCount(t *testing.T) {\n\tif got, err := count(\"a b\"); err != nil || got != 1 {\n\t\tt.Fatalf(\"count = %v, %v\", got, err)\n\t}\n}\n"
	if err := os.WriteFile(testPath, []byte(passing), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runDiff([]string{crate}, true); err != nil {
		t.Fatalf("gate with a passing port test: %v", err)
	}
	entry = gateAuditEntryForTest(t, crate)
	if entry.Gate == nil || !entry.Gate.Passed || entry.Gate.ChecksPassed != entry.Gate.Checks {
		t.Fatalf("passed go test audit = %+v, want all checks passed", entry.Gate)
	}
	if containsAuditName(entry.Gate.Failed, "go test") || containsAuditName(entry.Gate.NotRun, "go test") {
		t.Fatalf("passed go test audit = %+v, want go test settled as passed", entry.Gate)
	}
}
