package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func writeWholeAppCLIFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAnalyzeWholeAppJSONTextAndOmittedDefault(t *testing.T) {
	root := t.TempDir()
	writeWholeAppCLIFile(t, root, "main.go", "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(Hello()) }\n\nfunc Hello() string { return \"hello\" }\n")

	out, errOut := runWith(t, "analyze", root, "--json", "--whole-app")
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("analyze stderr = %q", errOut)
	}
	var got struct {
		Root     string            `json:"root"`
		WholeApp *analyze.WholeApp `json:"whole_app"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("analyze JSON = %q: %v", out, err)
	}
	if got.Root == "" || got.WholeApp == nil {
		t.Fatalf("analyze --whole-app JSON lacks root or whole_app: %s", out)
	}
	if got.WholeApp.Shape != analyze.WholeAppCLI {
		t.Errorf("shape = %q, want cli", got.WholeApp.Shape)
	}
	if len(got.WholeApp.EntryPoints) != 1 || got.WholeApp.EntryPoints[0].Kind != analyze.WholeAppCLI ||
		got.WholeApp.EntryPoints[0].Path != "main.go" {
		t.Errorf("entry points = %+v", got.WholeApp.EntryPoints)
	}
	if len(got.WholeApp.Pieces) == 0 {
		t.Error("whole-app JSON has no ordered pieces")
	}

	plain, errOut := runWith(t, "analyze", root, "--json")
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("plain analyze stderr = %q", errOut)
	}
	if strings.Contains(plain, `"whole_app"`) {
		t.Errorf("plain analyze JSON grew a whole_app field: %s", plain)
	}

	text, errOut := runWith(t, "analyze", root, "--whole-app")
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("text analyze stderr = %q", errOut)
	}
	for _, want := range []string{
		"## Whole app",
		"Shape: **cli**.",
		"| `main.go` | cli |",
		"### Every dependency",
		"### Pieces, in port order",
		"### Decisions for the user",
		"**D1** (shape):",
		"Go CLI front door",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("whole-app text lacks %q:\n%s", want, text)
		}
	}
}

func TestAnalyzeWholeAppEmptyRepoPrintsNothingToPort(t *testing.T) {
	out, errOut := runWith(t, "analyze", t.TempDir(), "--whole-app")
	if strings.TrimSpace(errOut) != "" {
		t.Fatalf("analyze stderr = %q", errOut)
	}
	if !strings.Contains(out, "## Whole app") || !strings.Contains(out, "Nothing to port:") {
		t.Fatalf("empty whole-app text = %q", out)
	}
	if strings.Contains(out, "| --- |") && strings.Contains(out, "Shape: **") {
		t.Errorf("empty whole-app text printed a populated section: %s", out)
	}
}
