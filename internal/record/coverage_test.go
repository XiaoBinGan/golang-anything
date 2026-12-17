package record

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteNodeCoverageKeepsTheSmallestRangeCount(t *testing.T) {
	dir := t.TempDir()
	unit := filepath.Join(dir, "u.ts")
	src := "function f(x) {\n  if (x) {\n    return 1\n  }\n  return 2\n}\n"
	if err := os.WriteFile(unit, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	covDir := filepath.Join(dir, "v8cov")
	if err := os.MkdirAll(covDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lineStart := strings.Index(src, "    return 1")
	lineEnd := lineStart + len("    return 1")
	doc := fmt.Sprintf(`{"result":[{"url":"file://%s","functions":[{"ranges":[{"startOffset":0,"endOffset":%d,"count":1},{"startOffset":%d,"endOffset":%d,"count":0}]}]}]}`,
		unit, len(src), lineStart, lineEnd)
	if err := os.WriteFile(filepath.Join(covDir, "1.json"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	writeNodeCoverage(covDir, unit, dir)
	raw, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cov recordedCoverage
	if err := json.Unmarshal(raw, &cov); err != nil {
		t.Fatal(err)
	}
	// Six non-blank lines; the "return 1" line's innermost range has count 0, so five are covered.
	if !cov.Measured || cov.Total != 6 || cov.Covered != 5 {
		t.Fatalf("coverage = %+v, want measured 5/6", cov)
	}
}

func TestWritePythonCoverageCountsNonBlankLines(t *testing.T) {
	dir := t.TempDir()
	unit := filepath.Join(dir, "m.py")
	if err := os.WriteFile(unit, []byte("def f():\n    return 1\n\ndef g():\n    return 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines := filepath.Join(dir, "python-lines.json")
	if err := os.WriteFile(lines, []byte(`{"lines":[1,2,3]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	writePythonCoverage(lines, unit, dir)
	raw, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cov recordedCoverage
	if err := json.Unmarshal(raw, &cov); err != nil {
		t.Fatal(err)
	}
	// Four non-blank lines; lines 1 and 2 ran (3 is the blank one), so 2/4.
	if !cov.Measured || cov.Total != 4 || cov.Covered != 2 {
		t.Fatalf("coverage = %+v, want measured 2/4", cov)
	}
}

func TestWriteRubyCoverageCountsNonBlankLines(t *testing.T) {
	dir := t.TempDir()
	unit := filepath.Join(dir, "m.rb")
	if err := os.WriteFile(unit, []byte("def f\n  x = 1\n\n  x + 1\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lines := filepath.Join(dir, "ruby-lines.json")
	if err := os.WriteFile(lines, []byte(`{"lines":[1,2,4]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	writeRubyCoverage(lines, unit, dir)
	raw, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cov recordedCoverage
	if err := json.Unmarshal(raw, &cov); err != nil {
		t.Fatal(err)
	}
	// Four non-blank lines; lines 1, 2 and 4 ran, so 3/4.
	if !cov.Measured || cov.Total != 4 || cov.Covered != 3 {
		t.Fatalf("coverage = %+v, want measured 3/4", cov)
	}
}

func TestWritePHPCoverageCountsExecutedLines(t *testing.T) {
	dir := t.TempDir()
	unit := filepath.Join(dir, "m.php")
	src := "<?php\nfunction f($x) {\n    if ($x) {\n        return 1;\n    }\n    return 0;\n}\n"
	if err := os.WriteFile(unit, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cov := filepath.Join(dir, "php-lines.json")
	doc := fmt.Sprintf(`{%q: {"2": 1, "3": 1}}`, unit)
	if err := os.WriteFile(cov, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	writePHPCoverage(cov, unit, dir)
	raw, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got recordedCoverage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	// Seven non-blank lines; phpdbg reported lines 2 and 3 executed, so 2/7.
	if !got.Measured || got.Total != 7 || got.Covered != 2 {
		t.Fatalf("coverage = %+v, want measured 2/7", got)
	}
}

func TestWriteLCOVCoverageCountsExecutedLines(t *testing.T) {
	dir := t.TempDir()
	unit := filepath.Join(dir, "m.c")
	src := "int f(int n) {\n    if (n) {\n        return 1;\n    }\n    return 0;\n}\n"
	if err := os.WriteFile(unit, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	lcov := "SF:" + unit + "\nDA:2,1\nDA:3,0\nDA:5,2\nend_of_record\n"
	writeLCOVCoverage([]byte(lcov), unit, dir)
	raw, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got recordedCoverage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Measured || got.Total != 6 || got.Covered != 2 {
		t.Fatalf("coverage = %+v, want measured 2/6", got)
	}
}

func TestWriteJavaCoverageMatchesClassAndNestedClasses(t *testing.T) {
	dir := t.TempDir()
	unit := filepath.Join(dir, "Bar.java")
	src := "public class Bar {\n    public static int f(int n) {\n        if (n == 0) {\n            return 0;\n        }\n        return n;\n    }\n}\n"
	if err := os.WriteFile(unit, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	hits := "com/x/Bar:2\ncom/x/Bar$Inner:3\ncom/x/Other:4\ncom/x/Bar:5\n"
	path := filepath.Join(dir, "java-lines.txt")
	if err := os.WriteFile(path, []byte(hits), 0o644); err != nil {
		t.Fatal(err)
	}
	writeJavaCoverage(path, unit, dir)
	raw, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got recordedCoverage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	// Eight non-blank lines; lines 2, 3 and 5 are hit by Bar / Bar$Inner; com/x/Other is ignored.
	if !got.Measured || got.Total != 8 || got.Covered != 3 {
		t.Fatalf("coverage = %+v, want measured 3/8", got)
	}
}

func TestWriteKotlinCoverageMatchesFacadeAndNested(t *testing.T) {
	dir := t.TempDir()
	unit := filepath.Join(dir, "M.kt")
	src := "fun f(n: Int): Int {\n    if (n == 0) {\n        return 0\n    }\n    return n\n}\n"
	if err := os.WriteFile(unit, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	hits := "pkg/MKt:2\npkg/MKt$inner:3\npkg/OtherKt:4\n"
	path := filepath.Join(dir, "kotlin-lines.txt")
	if err := os.WriteFile(path, []byte(hits), 0o644); err != nil {
		t.Fatal(err)
	}
	writeKotlinCoverage(path, unit, dir)
	raw, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got recordedCoverage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	// Six non-blank lines; 2 and 3 are hit by MKt and its nested class; OtherKt is not this file.
	if !got.Measured || got.Total != 6 || got.Covered != 2 {
		t.Fatalf("coverage = %+v, want measured 2/6", got)
	}
}

func TestWritePowerShellCoverageCountsHitLines(t *testing.T) {
	dir := t.TempDir()
	unit := filepath.Join(dir, "m.ps1")
	src := "function Same($n) {\n    if ($n -eq 0) {\n        return 0\n    }\n    return $n\n}\n"
	if err := os.WriteFile(unit, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	lines := "\ufeff2\r\n5\r\n"
	if err := os.WriteFile(filepath.Join(dir, "powershell-lines.txt"), []byte(lines), 0o644); err != nil {
		t.Fatal(err)
	}
	writePowerShellCoverage(filepath.Join(dir, "powershell-lines.txt"), unit, dir)
	raw, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got recordedCoverage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Measured || got.Total != 6 || got.Covered != 2 {
		t.Fatalf("coverage = %+v, want measured 2/6", got)
	}
}

func TestWriteCoverageJSONStampsUnitAndSHA256(t *testing.T) {
	dir := t.TempDir()
	unit := filepath.Join(dir, "u.ts")
	if err := os.WriteFile(unit, []byte("function twice(n: number) { return n * 2 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeCoverageJSON(1, 2, true, "", dir, unit)
	raw, err := os.ReadFile(filepath.Join(dir, "coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cov struct {
		Covered  int    `json:"covered"`
		Measured bool   `json:"measured"`
		SHA256   string `json:"sha256"`
	}
	if err := json.Unmarshal(raw, &cov); err != nil {
		t.Fatal(err)
	}
	if !cov.Measured || len(cov.SHA256) != 64 {
		t.Errorf("coverage = %+v, want measured true and 64-char sha256", cov)
	}
}
