package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeGateSizeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeGateSizeManifest(t *testing.T, crate, unit string, files []string) {
	t.Helper()
	body := `{"schema":"golang-anything/port@1","unit":"` + unit + `","files":[`
	for i, file := range files {
		if i > 0 {
			body += ","
		}
		body += `"` + file + `"`
	}
	body += `],"exports":[]}`
	writeGateSizeFile(t, filepath.Join(crate, "golang-anything.json"), body)
}

func TestGateSizeCountsPortCodeButNotGeneratedOrTestFiles(t *testing.T) {
	root := t.TempDir()
	original := filepath.Join(root, "src", "add.py")
	writeGateSizeFile(t, original, "# comment\n\nx = 1\n\ny = 2\n")
	crate := filepath.Join(root, "go", "calc-go")
	writeGateSizeManifest(t, crate, "src/add.py", []string{"src/add.py"})
	writeGateSizeFile(t, filepath.Join(crate, "port.go"), "package port\n\nfunc Add() int {\n\treturn 1\n}\n")
	// Bridge files are generated and must not inflate the port size.
	writeGateSizeFile(t, filepath.Join(crate, "answer.go"), "package port\n"+strings.Repeat("var generated = 1\n", 50))
	writeGateSizeFile(t, filepath.Join(crate, "wire.go"), "package port\n"+strings.Repeat("var wire = 1\n", 50))
	// Tests and command scaffolding are not port code either.
	writeGateSizeFile(t, filepath.Join(crate, "port_test.go"), strings.Repeat("var testOnly = 1\n", 50))
	writeGateSizeFile(t, filepath.Join(crate, "cmd", "portctl", "main.go"), "package main\n"+strings.Repeat("var cli = 1\n", 50))

	got := checkGateSize(crate)
	want := "size: 4 lines of Go in 1 file for 2 lines of Python in 1 file the unit (2.0x)"
	if got != want {
		t.Fatalf("size note:\n got %q\nwant %q", got, want)
	}
}

func TestGateSizeReportsExcessAsReviewNote(t *testing.T) {
	root := t.TempDir()
	writeGateSizeFile(t, filepath.Join(root, "src", "tiny.py"), "x = 1\n")
	crate := filepath.Join(root, "go", "tiny-go")
	writeGateSizeManifest(t, crate, "src/tiny.py", []string{"src/tiny.py"})
	body := "package port\n\nfunc Big() {\n"
	for i := 0; i < 100; i++ {
		body += "\t_ = 1\n"
	}
	body += "}\n"
	writeGateSizeFile(t, filepath.Join(crate, "port.go"), body)

	got := checkGateSize(crate)
	if !strings.Contains(got, "over the 3.0x growth plus 50-line allowance, reported for review only") {
		t.Fatalf("expected an over-growth review note, got %q", got)
	}
	if !strings.Contains(got, "lines of Go in 1 file for 1 line of Python") {
		t.Fatalf("note should name both sides: %q", got)
	}
}

func TestGateSizeFindsAllOriginalFilesAndSkipsMissingSources(t *testing.T) {
	root := t.TempDir()
	writeGateSizeFile(t, filepath.Join(root, "src", "add.py"), "x = 1\n")
	writeGateSizeFile(t, filepath.Join(root, "src", "table.py"), "a = 1\nb = 2\n")
	crate := filepath.Join(root, "go", "calc-go")
	writeGateSizeManifest(t, crate, "src/add.py", []string{"src/add.py", "src/table.py", "../outside.py"})
	writeGateSizeFile(t, filepath.Join(crate, "port.go"), "package port\n\nfunc Add() int { return 1 }\n")

	got := checkGateSize(crate)
	if !strings.Contains(got, "for 3 lines of Python in 2 files") {
		t.Fatalf("expected both original files to be counted: %q", got)
	}

	empty := filepath.Join(root, "go", "missing-go")
	writeGateSizeManifest(t, empty, "src/missing.py", []string{"src/missing.py"})
	if note := checkGateSize(empty); note != "" {
		t.Fatalf("a crate without its original source should have no size note, got %q", note)
	}
}

func TestGateSizeSampleFixtureReportsWithoutFailing(t *testing.T) {
	note := checkGateSize(filepath.Join("testdata", "sample", "go-ports", "strings-py"))
	if !strings.HasPrefix(note, "size: ") || !strings.Contains(note, " of Go ") ||
		!strings.Contains(note, " of Python in ") {
		t.Fatalf("sample fixture size note: %q", note)
	}
}
