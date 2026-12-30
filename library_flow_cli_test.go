package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/frontdoor"
)

func writeCLILibrarySource(t *testing.T, repo string) {
	t.Helper()
	path := filepath.Join(repo, "src", "text.ts")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(
		"export function twice(x: number) { return x * 2 }\nexport function join(a: string, b: string) { return a + b }\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeCLIReplayUnit(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"go.mod":      "module replayfixture\n\ngo 1.24\n",
		"port.go":     "package port\n",
		"answer.go":   "package port\n",
		"cases.jsonl": "{\"fn\":\"twice\",\"args\":[2],\"ok\":4}\n",
		"cmd/godriver/main.go": `package main
import "os"
func main() {
	data, err := os.ReadFile(os.Args[1])
	if err != nil { panic(err) }
	if err := os.WriteFile(os.Args[2], data, 0o644); err != nil { panic(err) }
}
`,
	}
	for rel, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func fakeCLICargo(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	path := filepath.Join(bin, "cargo")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestFrontDoorLibraryNewWireBuildAndReplayCLI(t *testing.T) {
	repo := t.TempDir()
	writeCLILibrarySource(t, repo)
	fakeCLICargo(t)

	out, errOut, err := runFrontDoorCaptured(t, "new", repo, "--library")
	if err != nil {
		t.Fatalf("front-door new --library: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "Library front door") || !strings.Contains(out, "public API units") ||
		!strings.Contains(out, "front-door wire") {
		t.Fatalf("library new stdout = %q", out)
	}
	dir := filepath.Join(repo, frontdoor.Dir)
	state, err := frontdoor.LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if state.Kind != frontdoor.AppLibrary || len(state.API) != 1 {
		t.Fatalf("library state = %+v", state)
	}
	api, err := state.APIUnits()
	if err != nil || len(api) != 1 || api[0].Unit != "src/text.ts" {
		t.Fatalf("library API = %+v, %v", api, err)
	}

	writeCLIReplayUnit(t, filepath.Join(repo, "unit-go"))
	out, errOut, err = runFrontDoorCaptured(t, "wire", dir,
		"--unit", "src/text.ts", "--crate", "unit-go", "--port", "../unit-go", "--check")
	if err != nil {
		t.Fatalf("materialized library wire: %v stderr=%q", err, errOut)
	}
	for _, want := range []string{
		`Wired library unit "src/text.ts" as "text" to unit-go`,
		"Updated crate: Cargo.toml, src/lib.rs",
		"Passed 1 of 1 cases",
		"Fallback rate: 0%",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("library wire stdout = %q, want %q", out, want)
		}
	}
	cargo, err := os.ReadFile(filepath.Join(dir, "Cargo.toml"))
	if err != nil || !strings.Contains(string(cargo), `"unit-go" = { path = "../unit-go" }`) {
		t.Fatalf("Cargo.toml = %q, %v", cargo, err)
	}
	lib, err := os.ReadFile(filepath.Join(dir, "src", "lib.rs"))
	if err != nil || !strings.Contains(string(lib), "pub use unit_go::port as text;") {
		t.Fatalf("src/lib.rs = %q, %v", lib, err)
	}
	state, err = frontdoor.LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Units) != 1 || state.Units[0].Unit == nil || *state.Units[0].Unit != "src/text.ts" {
		t.Fatalf("wired state = %+v", state.Units)
	}

	out, errOut, err = runFrontDoorCaptured(t, "replay", repo, "--case", "src/text.ts", "--json")
	if err != nil {
		t.Fatalf("front-door replay: %v stderr=%q", err, errOut)
	}
	var replay map[string]any
	if err := json.Unmarshal([]byte(out), &replay); err != nil {
		t.Fatalf("front-door replay JSON: %v\n%s", err, out)
	}
	if replay["passed"] != float64(1) || replay["total"] != float64(1) {
		t.Fatalf("front-door replay = %v", replay)
	}
	selection, _ := replay["selection"].(map[string]any)
	if selection["kind"] != "units" || selection["selected"] != float64(1) {
		t.Fatalf("front-door replay selection = %v", replay["selection"])
	}

	out, errOut, err = runFrontDoorCaptured(t, "build", repo, "--json")
	if err != nil {
		t.Fatalf("front-door build: %v stderr=%q", err, errOut)
	}
	var build map[string]any
	if err := json.Unmarshal([]byte(out), &build); err != nil {
		t.Fatalf("front-door build JSON: %v\n%s", err, out)
	}
	if build["package"] != frontdoor.LibraryPackageName(state.Name) {
		t.Fatalf("front-door build package = %v, want %q", build["package"], frontdoor.LibraryPackageName(state.Name))
	}
	if build["target"] != filepath.Join(dir, "target") {
		t.Fatalf("front-door build target = %v", build["target"])
	}

	out, errOut, err = runAppCaptured(t, "replay", repo, "--json")
	if err != nil {
		t.Fatalf("app replay library: %v stderr=%q", err, errOut)
	}
	var appReplay map[string]any
	if err := json.Unmarshal([]byte(out), &appReplay); err != nil {
		t.Fatalf("app replay JSON: %v\n%s", err, out)
	}
	if appReplay["passed"] != float64(1) || appReplay["total"] != float64(1) {
		t.Fatalf("app replay library = %v", appReplay)
	}
	fallback, _ := appReplay["fallback"].(map[string]any)
	if fallback["basis"] != "library_exports" || fallback["cases"] != float64(0) {
		t.Fatalf("app replay library fallback = %v", appReplay["fallback"])
	}

	out, errOut, err = runAppCaptured(t, "lift", repo)
	if err != nil {
		t.Fatalf("app lift library from repository root: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "Lifted:") {
		t.Fatalf("app lift library stdout = %q", out)
	}
	state, err = frontdoor.LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Lifted {
		t.Fatal("app lift did not mark the library lifted")
	}
	lib, err = os.ReadFile(filepath.Join(dir, "src", "lib.rs"))
	if err != nil || !strings.Contains(string(lib), "Written by `golang-anything front-door lift`") {
		t.Fatalf("lifted library src/lib.rs = %q, %v", lib, err)
	}
	if _, errOut, err = runAppCaptured(t, "lift", repo); err != nil {
		t.Fatalf("second app lift library: %v stderr=%q", err, errOut)
	}

	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{[]string{"--port", "9"}, "--port does not apply"},
		{[]string{"--timeout", "1"}, "--timeout does not apply"},
		{[]string{"--port", "9", "--timeout", "1", "--build", "true"}, "--build does not apply"},
		{[]string{"--port", "9", "--timeout", "0"}, "--timeout must be at least 1 second"},
	} {
		_, _, err := runAppCaptured(t, append([]string{"replay", repo, "--json"}, tc.flags...)...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("app replay library %v error = %v, want %q", tc.flags, err, tc.want)
		}
	}
}

func TestFrontDoorNewAutoDetectsALibrary(t *testing.T) {
	repo := t.TempDir()
	writeCLILibrarySource(t, repo)
	out, errOut, err := runFrontDoorCaptured(t, "new", repo)
	if err != nil {
		t.Fatalf("auto library new: %v stderr=%q", err, errOut)
	}
	if !strings.Contains(out, "Library front door") {
		t.Fatalf("auto library new stdout = %q", out)
	}
	state, err := frontdoor.LoadState(repo)
	if err != nil {
		t.Fatal(err)
	}
	if state.Kind != frontdoor.AppLibrary || len(state.API) != 1 {
		t.Fatalf("auto library state = %+v", state)
	}
}

func TestFrontDoorLibraryCommandHelp(t *testing.T) {
	out, _, err := runFrontDoorCaptured(t, "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"front-door build", "front-door replay", "--library", "--check"} {
		if !strings.Contains(out, want) {
			t.Errorf("front-door help missing %q", want)
		}
	}
	out, _, err = runFrontDoorCaptured(t, "wire", "--help")
	if err != nil || !strings.Contains(out, "--check") {
		t.Fatalf("wire --help = %q, %v", out, err)
	}
}

func TestLibraryFrontDoorDriftAndServeRefuseCLI(t *testing.T) {
	repo := t.TempDir()
	writeCLILibrarySource(t, repo)
	if out, errOut, err := runFrontDoorCaptured(t, "new", repo, "--library"); err != nil {
		t.Fatalf("front-door new --library: %v stderr=%q stdout=%q", err, errOut, out)
	}
	for _, args := range [][]string{
		{"drift", repo},
		{"drift", filepath.Join(repo, frontdoor.Dir)},
	} {
		_, _, err := runFrontDoorCaptured(t, args...)
		if err == nil || !strings.Contains(err.Error(), "is a library") ||
			!strings.Contains(err.Error(), "map --check") {
			t.Errorf("front-door %v error = %v", args, err)
		}
	}
	if _, _, err := runAppCaptured(t, "drift", repo); err == nil ||
		!strings.Contains(err.Error(), "is a library") {
		t.Errorf("app drift library error = %v", err)
	}
	err := serveFrontDoor(context.Background(), "front-door serve", frontDoorServeOptions{
		frontDoor: filepath.Join(repo, frontdoor.Dir),
		command:   []string{"sh", "-c", "exit 0"},
	})
	if err == nil || !strings.Contains(err.Error(), "is a library") ||
		!strings.Contains(err.Error(), "serve") {
		t.Errorf("front-door serve library error = %v", err)
	}
}
