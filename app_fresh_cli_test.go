package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAppRecordFreshAloneIsACLIRecording(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture uses a POSIX shell")
	}
	repo := t.TempDir()
	project := filepath.Join(repo, "fixtures", "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "config.txt"), []byte("name = demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tool := "#!/bin/sh\ncat config.txt\necho built > out.txt\n"
	if err := os.WriteFile(filepath.Join(repo, "tool.sh"), []byte(tool), 0o755); err != nil {
		t.Fatal(err)
	}
	inputs := filepath.Join(repo, "inputs.jsonl")
	if err := os.WriteFile(inputs, []byte(`{"name":"build","argv":[]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errOut := runWith(t, "app", "record", repo, "--inputs", inputs, "--no-traps",
		"--fresh", "fixtures/project/", "--", "sh", "tool.sh")
	if errOut != "" && !strings.Contains(out, "Wrote") {
		t.Fatalf("record output = %q\nerror = %q", out, errOut)
	}
	if !strings.Contains(out, "Wrote") {
		t.Fatalf("record did not report a written recording: %q (stderr %q)", out, errOut)
	}
	snapshot := filepath.Join(repo, "golang-anything-cases", "files", "config.txt")
	if raw, err := os.ReadFile(snapshot); err != nil || string(raw) != "name = demo\n" {
		t.Fatalf("CLI fresh snapshot = %q, %v", raw, err)
	}
	config, err := os.ReadFile(filepath.Join(repo, "golang-anything-cases", "golang-anything.json"))
	if err != nil || !strings.Contains(string(config), `"fresh": [`) || strings.Contains(string(config), `"http"`) {
		t.Fatalf("saved CLI config = %s, %v", config, err)
	}
	replay, replayErr := runWith(t, "app", "replay", repo)
	if replayErr != "" || !strings.Contains(replay, "cases replay identically") {
		t.Fatalf("replay output = %q\nerror = %q", replay, replayErr)
	}
}
