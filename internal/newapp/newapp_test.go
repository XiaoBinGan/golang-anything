package newapp

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/app"
	"github.com/XiaoBinGan/golang-anything/internal/spec"
)

func TestNewCreatesSkeleton(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my-tool")
	out, err := New(dir, "")
	if err != nil || out.Name != "my-tool" || len(out.Files) != 5 {
		t.Fatalf("outcome=%+v err=%v", out, err)
	}
	want := []string{"go.mod", "main.go", "spec/SPEC.md", "spec/cases/hello.json", "spec/cases/golang-anything.json"}
	if !reflect.DeepEqual(out.Files, want) {
		t.Fatalf("files=%v want %v", out.Files, want)
	}
	for _, f := range want {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Fatalf("missing %s: %v", f, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw), "module example.com/my-tool\n\ngo 1.24\n"; got != want {
		t.Fatalf("go.mod=%q want %q", got, want)
	}
	config, err := app.LoadConfig(dir)
	if err != nil || config == nil {
		t.Fatalf("LoadConfig: config=%+v err=%v", config, err)
	}
	if want := app.NewConfig("my-tool"); !reflect.DeepEqual(*config, want) {
		t.Fatalf("config=%#v want %#v", *config, want)
	}
	if _, err := New(dir, ""); err == nil {
		t.Fatal("non-empty directory accepted")
	}
}

func TestNewConfigSelectsSpecCasesAndIsIgnoredBySpec(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	out, err := New(dir, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	specDir := filepath.Join(dir, "spec", "cases")
	if got := app.CasesDir(dir); got != specDir {
		t.Fatalf("CasesDir=%q want %q", got, specDir)
	}
	if got := app.ConfigPath(dir); got != filepath.Join(specDir, app.ConfigFile) {
		t.Fatalf("ConfigPath=%q", got)
	}
	config, err := app.LoadConfig(dir)
	if err != nil || config == nil || config.Name != out.Name {
		t.Fatalf("LoadConfig: config=%+v err=%v", config, err)
	}
	config.Name = "renamed"
	if err := app.SaveConfig(dir, *config); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, app.Dir, app.ConfigFile)); !os.IsNotExist(err) {
		t.Fatalf("SaveConfig wrote the legacy folder: %v", err)
	}
	config, err = app.LoadConfig(dir)
	if err != nil || config == nil || config.Name != "renamed" {
		t.Fatalf("reloaded config=%+v err=%v", config, err)
	}
	files, err := spec.CaseFiles(dir)
	if err != nil || !reflect.DeepEqual(files, []string{"hello"}) {
		t.Fatalf("CaseFiles=%v err=%v", files, err)
	}
}

func TestNewGeneratedAppPassesGoTest(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "My.Tool")
	out, err := New(dir, "")
	if err != nil || out.Name != "My.Tool" {
		t.Fatalf("outcome=%+v err=%v", out, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw), "module example.com/my.tool\n\ngo 1.24\n"; got != want {
		t.Fatalf("go.mod=%q want %q", got, want)
	}
	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go test in generated app failed: %v\n%s", err, out)
	}
}

func TestNewRejectsInvalidNames(t *testing.T) {
	names := []string{
		"a/b",
		"a\\b",
		"line\nbreak",
		"two words",
		"tab\tname",
		"\x00name",
		"../escape",
		".",
		"..",
		"trailing.",
		"café",
		"-leading",
		"   ",
	}
	for i, name := range names {
		t.Run(fmt.Sprintf("case%d", i), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "app")
			if _, err := New(dir, name); err == nil {
				t.Fatalf("invalid name %q accepted", name)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("invalid name %q left files behind: %v", name, err)
			}
		})
	}
}

func TestNewRejectsEmptyTargetAndEmptyDerivedName(t *testing.T) {
	if _, err := New("", "app"); err == nil {
		t.Fatal("empty target folder accepted")
	}
	if _, err := New(".", ""); err == nil {
		t.Fatal("'.' target with no usable basename accepted")
	}
	if _, err := New(filepath.Join(t.TempDir(), "app"), " "); err == nil {
		t.Fatal("whitespace name accepted")
	}
}

func TestNewAcceptedNames(t *testing.T) {
	for _, name := range []string{"app", "my_tool", "my.tool", "MyTool", "tool2"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "out")
			out, err := New(dir, name)
			if err != nil || out.Name != name {
				t.Fatalf("name %q: outcome=%+v err=%v", name, out, err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(string(raw), "module example.com/"+strings.ToLower(name)+"\n") {
				t.Fatalf("go.mod=%q", raw)
			}
		})
	}
}
