package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeNodeProjectFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNodeProjectCheckReportsMismatchMatchAndUnreadable(t *testing.T) {
	root := t.TempDir()
	inner := filepath.Join(root, "packages", "a")
	writeNodeProjectFile(t, filepath.Join(root, "package.json"), `{"engines":{"node":">= 24.16.0"}}`)

	old, ok := nodeProjectCheck(inner, "v22.23.5")
	if !ok {
		t.Fatal("project with a Node pin produced no check")
	}
	if old.Name != "node for this project" || old.OK {
		t.Fatalf("old Node check = %+v, want a failed node for this project check", old)
	}
	for _, want := range []string{"node v22.23.5", "`>= 24.16.0` (engines.node in", "package.json"} {
		if !strings.Contains(old.Note, want) {
			t.Errorf("mismatch note %q missing %q", old.Note, want)
		}
	}
	if old.Fix == "" {
		t.Error("mismatch check has no fix")
	}

	matched, ok := nodeProjectCheck(inner, "v24.16.0")
	if !ok || !matched.OK {
		t.Fatalf("matching Node check = %+v, %v; want OK", matched, ok)
	}
	if !strings.Contains(matched.Note, "node v24.16.0 matches") || !strings.Contains(matched.Note, "`>= 24.16.0`") {
		t.Errorf("matching note = %q", matched.Note)
	}

	if _, ok := nodeProjectCheck(inner, ""); ok {
		t.Error("missing Node should skip the project check")
	}
	if _, ok := nodeProjectCheck(t.TempDir(), "v24.16.0"); ok {
		t.Error("project without Node pins should skip the project check")
	}

	writeNodeProjectFile(t, filepath.Join(root, ".nvmrc"), "lts/iron\n")
	unread, ok := nodeProjectCheck(inner, "v24.16.0")
	if !ok || unread.OK {
		t.Fatalf("unreadable pin check = %+v, %v; want not OK", unread, ok)
	}
	if !strings.Contains(unread.Note, "could not read") || !strings.Contains(unread.Note, "lts/iron") || unread.Fix == "" {
		t.Errorf("unreadable notice = %+v", unread)
	}
}

func TestNodeProjectCheckToolVersionsFallback(t *testing.T) {
	root := t.TempDir()
	writeNodeProjectFile(t, filepath.Join(root, ".tool-versions"), "nodejs 18.1.0 22.23.1\n")
	matched, ok := nodeProjectCheck(root, "v22.23.1")
	if !ok || !matched.OK {
		t.Fatalf("tool-versions fallback check = %+v, %v; want OK", matched, ok)
	}
	missed, ok := nodeProjectCheck(root, "v20.1.0")
	if !ok || missed.OK || !strings.Contains(missed.Note, "`18.1.0 || 22.23.1` (.tool-versions in") {
		t.Fatalf("tool-versions mismatch check = %+v, %v", missed, ok)
	}
}

func installFakeNodeVersion(t *testing.T, version string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' '" + version + "'\n"
	path := filepath.Join(dir, "node")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestAnalyzeWarnsWhenRunningNodeMissesProjectRequirement(t *testing.T) {
	root := t.TempDir()
	writeNodeProjectFile(t, filepath.Join(root, "package.json"), `{"engines":{"node":">= 24.16.0"}}`)
	writeNodeProjectFile(t, filepath.Join(root, "unit.ts"), "export function add(a: number, b: number): number { return a + b }\n")
	installFakeNodeVersion(t, "v22.23.5")

	out, errOut := runWith(t, "analyze", "--json", root)
	if !strings.Contains(errOut, "warning: node v22.23.5 does not match") ||
		!strings.Contains(errOut, "`>= 24.16.0` (engines.node in") {
		t.Fatalf("analyze stderr = %q, want Node mismatch warning", errOut)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("analyze --json output is not JSON: %v\n%s", err, out)
	}
}

func TestAnalyzeStaysQuietWhenRunningNodeMatchesProjectRequirement(t *testing.T) {
	root := t.TempDir()
	writeNodeProjectFile(t, filepath.Join(root, "package.json"), `{"engines":{"node":">= 24.16.0"}}`)
	writeNodeProjectFile(t, filepath.Join(root, "unit.ts"), "export function add(a: number, b: number): number { return a + b }\n")
	installFakeNodeVersion(t, "v24.16.0")

	out, errOut := runWith(t, "analyze", "--json", root)
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("analyze stderr = %q, want no warning for a matching Node", errOut)
	}
	// An empty stderr is also what a command that failed before printing anything looks like. Read the
	// JSON so the quiet case proves the analysis ran, not just that it stayed silent.
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("analyze --json output is not JSON: %v\n%s", err, out)
	}
}
