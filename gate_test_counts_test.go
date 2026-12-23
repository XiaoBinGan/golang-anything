package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/audit"
)

func writePortTestFixture(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCountPortTestsCountsGoTestConstructs(t *testing.T) {
	dir := writePortTestFixture(t, map[string]string{
		"port_test.go": `package port

import (
	"errors"
	"testing"
)

// func TestComment(t *testing.T) { t.Fatal("not code"); t.Skip("not code") }
var _ = ` + "`func TestString(t *testing.T) { t.Fatal(\"not code\") }`" + `

func TestOne(t *testing.T) {
	t.Errorf("bad")
	t.Skipf("later")
}

func TestTwo(t *testing.T) {
	defer func() { _ = recover() }()
	t.Fatalf("bad")
}

func Test_Extra(t *testing.T) {
	t.SkipNow()
}

func TestUnnamed(*testing.T) {}

func helper(tb testing.TB) {
	tb.Error("bad")
}

func Testlower(t *testing.T) {
	t.Fatal("not a test: the first letter after Test is lower-case")
}

func TestMain(m *testing.M) {}

func TestExtra(t *testing.T, extra int) {}

func TestResult(t *testing.T) int { return 0 }

func TestGeneric[T any](t *testing.T) {}

func TestShadow(t *testing.T) {
	{
		t := errors.New("not the testing parameter")
		t.Error()
	}
}
`,
		"testdata/fixture_test.go": `package fixture
import "testing"
func TestFixtureOnly(t *testing.T) { t.Fatal("not the port's test") }
`,
		"vendor/vendor_test.go": `package vendor
import "testing"
func TestVendorOnly(t *testing.T) { t.Fatal("not the port's test") }
`,
		"nested/go.mod": "module example.com/nested\n\ngo 1.26\n",
		"nested/nested_test.go": `package nested
import "testing"
func TestNestedModule(t *testing.T) { t.Fatal("not this module's test") }
`,
		"_hidden/hidden_test.go": `package hidden
import "testing"
func TestHiddenOnly(t *testing.T) { t.Fatal("not the port's test") }
`,
		".hidden/hidden_test.go": `package hidden
import "testing"
func TestHiddenOnly(t *testing.T) { t.Fatal("not the port's test") }
`,
		"port.go": `package port
import "testing"
func TestNotInATestFile(t *testing.T) { t.Fatal("not a Go test file") }
`,
	})
	got := countPortTests(dir)
	// Testlower is a helper, not a discovered test, but its testing-parameter assertion still
	// counts: removing assertions from helpers weakens the suite just as much.
	want := portTestCounts{Tests: 5, Asserts: 4, Ignored: 2, PanicRecoveries: 1}
	if got != want {
		t.Fatalf("test counts = %+v, want %+v", got, want)
	}
}

func baselineWithPortCounts(counts portTestCounts) *knownDiffBaseline {
	return &knownDiffBaseline{
		Tests:           &counts.Tests,
		Asserts:         &counts.Asserts,
		Ignored:         &counts.Ignored,
		PanicRecoveries: &counts.PanicRecoveries,
	}
}

func TestPortTestsReviewReportsEveryWeakening(t *testing.T) {
	dir := writePortTestFixture(t, map[string]string{
		"port_test.go": `package port
import "testing"
func TestOne(t *testing.T) { t.Error("bad") }
`,
	})
	now := countPortTests(dir)
	if now != (portTestCounts{Tests: 1, Asserts: 1}) {
		t.Fatalf("fixture counts = %+v", now)
	}
	if got := checkPortTestsAgainst(dir, baselineWithPortCounts(now)); got == nil || !got.Passed || got.Skipped ||
		got.Detail != "1 test, 1 assertion, none removed since the last passing gate" {
		t.Fatalf("unchanged tests = %+v", got)
	}
	tests := []struct {
		name     string
		before   portTestCounts
		contains string
	}{
		{"removed test", portTestCounts{Tests: 2, Asserts: 1}, "tests 2 -> 1 since the last passing gate"},
		{"removed assertion", portTestCounts{Tests: 1, Asserts: 2}, "assertions 2 -> 1 since the last passing gate"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := checkPortTestsAgainst(dir, baselineWithPortCounts(tc.before))
			if got == nil || got.Passed || !strings.Contains(got.Detail, tc.contains) {
				t.Fatalf("review = %+v, want failure containing %q", got, tc.contains)
			}
		})
	}

	skipped := writePortTestFixture(t, map[string]string{
		"port_test.go": `package port
import "testing"
func TestOne(t *testing.T) { t.Skip("later"); t.Error("bad") }
`,
	})
	got := checkPortTestsAgainst(skipped, baselineWithPortCounts(now))
	if got == nil || got.Passed || got.Detail != "ignored 0 -> 1 since the last passing gate" {
		t.Fatalf("new skip = %+v, want ignored-count finding", got)
	}

	recovered := writePortTestFixture(t, map[string]string{
		"port_test.go": `package port
import "testing"
func TestOne(t *testing.T) { defer recover(); t.Error("bad") }
`,
	})
	got = checkPortTestsAgainst(recovered, baselineWithPortCounts(portTestCounts{Tests: 1, Asserts: 1}))
	if got == nil || got.Passed || got.Detail != "panic recoveries 0 -> 1 since the last passing gate" {
		t.Fatalf("new recover = %+v, want panic-recovery finding", got)
	}
}

func TestPortTestsReviewWithoutCountsDoesNotClaimAPass(t *testing.T) {
	dir := writePortTestFixture(t, map[string]string{
		"port_test.go": `package port
import "testing"
func TestOne(t *testing.T) { t.Error("bad") }
`,
	})
	got := checkPortTestsAgainst(dir, nil)
	if got == nil || !got.Passed || !got.Skipped ||
		got.Detail != "1 test, 1 assertion; saved as the baseline once gate passes" {
		t.Fatalf("missing baseline = %+v", got)
	}
	legacy := knownDiffBaseline{}
	got = checkPortTestsAgainst(dir, &legacy)
	if got == nil || !got.Passed || !got.Skipped ||
		!strings.Contains(got.Detail, "the saved baseline has no test counts") {
		t.Fatalf("count-less baseline = %+v", got)
	}
}

func TestSaveGateBaselineStoresAndChecksGoTestCounts(t *testing.T) {
	dir := writePortTestFixture(t, map[string]string{
		"port_test.go": `package port
import "testing"
func TestOne(t *testing.T) { t.Error("bad") }
func TestTwo(t *testing.T) { t.Skip("later") }
`,
	})
	writeKnownDiffTestFile(t, dir, "[]")
	if err := saveGateBaseline(dir, nil, []string{}, 0); err != nil {
		t.Fatal(err)
	}
	baseline := readKnownDiffBaseline(dir)
	if baseline == nil || baseline.Tests == nil || baseline.Asserts == nil ||
		baseline.Ignored == nil || baseline.PanicRecoveries == nil {
		t.Fatalf("saved baseline = %+v, want test counts", baseline)
	}
	want := portTestCounts{Tests: 2, Asserts: 1, Ignored: 1}
	if got, ok := testsBaselineCounts(baseline); !ok || got != want {
		t.Fatalf("saved counts = %+v (ok %v), want %+v", got, ok, want)
	}
	if got := checkPortTests(dir); got == nil || !got.Passed || got.Skipped {
		t.Fatalf("check after save = %+v, want a pass", got)
	}

	if err := os.WriteFile(filepath.Join(dir, "port_test.go"), []byte(`package port
import "testing"
func TestOne(t *testing.T) { t.Error("bad") }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := checkPortTests(dir)
	if got == nil || got.Passed || got.Detail != "tests 2 -> 1 since the last passing gate" {
		t.Fatalf("check after removing a test = %+v", got)
	}
	still := readKnownDiffBaseline(dir)
	if saved, ok := testsBaselineCounts(still); !ok || saved != want {
		t.Fatalf("a failed check changed the saved counts: %+v", still)
	}
}

func gateAuditEntryForTest(t *testing.T, dir string) audit.Entry {
	t.Helper()
	log, err := audit.ReadLog(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := len(log.Entries) - 1; i >= 0; i-- {
		entry := log.Entries[i]
		if entry.Command == "gate" && entry.Gate != nil {
			return entry
		}
	}
	t.Fatalf("no gate entry in %s", dir)
	return audit.Entry{}
}

func containsAuditName(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

// TestGateChecksGoTestCountsAndAuditsThem copies the sample crate, adds one Go test, and lets the
// real gate record its first baseline. Removing the assertion without removing the test is a
// typical way to make a suite pass; the second gate must fail and the audit entry must name the
// tests check.
func TestGateChecksGoTestCountsAndAuditsThem(t *testing.T) {
	repo := t.TempDir()
	crate := filepath.Join(repo, "testdata", "sample", "port-rs")
	copyFixtureTree(t, filepath.Join("testdata", "sample", "port-rs"), crate)
	copyFixtureTree(t, filepath.Join("testdata", "sample", "src", "text.ts"), filepath.Join(repo, "testdata", "sample", "src", "text.ts"))
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module github.com/XiaoBinGan/golang-anything\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testPath := filepath.Join(crate, "port_test.go")
	withAssertion := `package port
import "testing"
func TestCount(t *testing.T) {
	if _, err := count(""); err != nil {
		t.Fatalf("bad answer: %v", err)
	}
}
`
	if err := os.WriteFile(testPath, []byte(withAssertion), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runDiff([]string{crate}, true); err != nil {
		t.Fatalf("first gate with an unreviewed test baseline: %v", err)
	}
	baseline := readKnownDiffBaseline(crate)
	if got, ok := testsBaselineCounts(baseline); !ok || got.Tests != 1 || got.Asserts != 1 {
		t.Fatalf("first passing gate saved counts %+v (ok %v), want one test and one assertion", got, ok)
	}
	first := gateAuditEntryForTest(t, crate)
	if first.Gate == nil || !first.Gate.Passed || !containsAuditName(first.Gate.NotRun, "tests") {
		t.Fatalf("first gate audit = %+v, want a passed gate with tests not run", first.Gate)
	}

	withoutAssertion := `package port
import "testing"
func TestCount(t *testing.T) {
	_, _ = count("")
}
`
	if err := os.WriteFile(testPath, []byte(withoutAssertion), 0o644); err != nil {
		t.Fatal(err)
	}
	err := runDiff([]string{crate}, true)
	if err == nil || !strings.Contains(err.Error(), "gate: tests: assertions 1 -> 0 since the last passing gate") {
		t.Fatalf("second gate after weakening the test = %v", err)
	}
	after := gateAuditEntryForTest(t, crate)
	if after.Gate == nil || after.Gate.Passed || !containsAuditName(after.Gate.Failed, "tests") {
		t.Fatalf("failed gate audit = %+v, want tests in failed checks", after.Gate)
	}
	if got, ok := testsBaselineCounts(readKnownDiffBaseline(crate)); !ok || !reflect.DeepEqual(got, portTestCounts{Tests: 1, Asserts: 1}) {
		t.Fatalf("failed gate changed the saved counts: %+v (ok %v)", got, ok)
	}
}
