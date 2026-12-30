package diff

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeCachedDriverCacheFixture(t *testing.T, answer string) string {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/drivercache\n\ngo 1.24\n")
	write("port.go", "package port\n\nfunc Answer() string { return "+quoteGo(answer)+" }\n")
	write("cmd/godriver/main.go", `package main

import (
	"os"

	port "example.com/drivercache"
)

func main() {
	if err := os.WriteFile(os.Args[1], []byte(port.Answer()), 0o644); err != nil {
		panic(err)
	}
}
`)
	write("cases.jsonl", "{\"fn\":\"old\"}\n")
	return dir
}

func quoteGo(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }

// answerFromCache runs the generated driver through the unified cache and returns its answer,
// its executable path and that file's identity.
func answerFromCache(t *testing.T, dir string) (string, string, os.FileInfo) {
	t.Helper()
	cmd, err := cachedDriverCommand(dir)
	if err != nil {
		t.Fatalf("cachedDriverCommand: %v", err)
	}
	out := filepath.Join(t.TempDir(), "answer")
	run := exec.Command(cmd.Path, out)
	run.Dir = dir
	if raw, err := run.Output(); err != nil {
		t.Fatalf("run cached driver: %v: %s", err, raw)
	}
	info, err := os.Stat(cmd.Path)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(answer), cmd.Path, info
}

// The cache is reused while the compiled sources and the binary still match. Changing only the
// recording must not invalidate it: fuzz replaces cases.jsonl before every driver run.
func TestCachedDriverReusesAnUnchangedBinaryAndIgnoresRecordedCases(t *testing.T) {
	dir := writeCachedDriverCacheFixture(t, "one")
	got, firstPath, first := answerFromCache(t, dir)
	if got != "one" {
		t.Fatalf("first run answered %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte("{\"fn\":\"new\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, secondPath, second := answerFromCache(t, dir)
	if got != "one" {
		t.Fatalf("second run answered %q", got)
	}
	if firstPath != secondPath || !os.SameFile(first, second) {
		t.Fatal("changing only cases.jsonl rebuilt the cached driver")
	}
}

// A source edit must rebuild, and a hand-replaced binary must no longer match its seal.
func TestCachedDriverRebuildsAfterSourceOrBinaryTampering(t *testing.T) {
	dir := writeCachedDriverCacheFixture(t, "one")
	if got, _, _ := answerFromCache(t, dir); got != "one" {
		t.Fatalf("seed run answered %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "port.go"), []byte("package port\n\nfunc Answer() string { return \"two\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, secondPath, second := answerFromCache(t, dir)
	if got != "two" {
		t.Fatalf("after source edit the cached driver answered %q", got)
	}
	if err := os.WriteFile(secondPath, []byte("#!/bin/sh\nprintf tampered\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, thirdPath, third := answerFromCache(t, dir)
	if got != "two" {
		t.Fatalf("after replacing the binary the cache answered %q", got)
	}
	if thirdPath != secondPath || os.SameFile(second, third) {
		t.Fatal("a binary that no longer matches its seal was reused")
	}
}
