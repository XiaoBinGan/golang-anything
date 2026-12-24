package profile

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestHotpathCopySourcesSkipsHarnessFilesAndInstrumentsPortOnly(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "shadow", "src")
	port := "pub fn words(s: &str) -> usize {\n    s.len()\n}\n\nfn helper() {}\n"
	files := map[string]string{
		"src/lib.rs":           "pub fn hidden() {}\n",
		"src/main.rs":          "fn main() {}\n",
		"src/bin/tool.rs":      "fn main() {}\n",
		"src/port.rs":          port,
		"src/port/mod.rs":      "pub fn nested() {}\n",
		"src/port/data.txt":    "not rust\n",
		"src/other.rs":         "pub fn untouched() {}\n",
		"src/assets/file.bin":  "\x00\x01binary\xff",
		"src/assets/empty.txt": "",
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	measured, err := hotpathCopySources(src, dst)
	if err != nil {
		t.Fatal(err)
	}
	wantMeasured := map[string][]int{"src/port.rs": {1, 5}, "src/port/mod.rs": {1}}
	if !reflect.DeepEqual(measured, wantMeasured) {
		t.Fatalf("measured = %#v, want %#v", measured, wantMeasured)
	}
	for _, skipped := range []string{"lib.rs", "main.rs", "bin/tool.rs"} {
		if _, err := os.Stat(filepath.Join(dst, filepath.FromSlash(skipped))); !os.IsNotExist(err) {
			t.Errorf("harness file %s should not be copied: err=%v", skipped, err)
		}
	}
	for name, content := range files {
		if name == "src/port.rs" || name == "src/port/mod.rs" ||
			strings.HasPrefix(name, "src/lib.rs") || strings.HasPrefix(name, "src/main.rs") ||
			strings.HasPrefix(name, "src/bin/") {
			continue
		}
		got, err := os.ReadFile(filepath.Join(dst, filepath.FromSlash(strings.TrimPrefix(name, "src/"))))
		if err != nil || string(got) != content {
			t.Errorf("copied %s = %q, err=%v; want %q", name, got, err, content)
		}
	}
	gotPort, err := os.ReadFile(filepath.Join(dst, "port.rs"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotPort), "#[hotpath::measure] pub fn words(") ||
		!strings.Contains(string(gotPort), "\n#[hotpath::measure] fn helper(") ||
		strings.Count(string(gotPort), "#[hotpath::measure]") != 2 {
		t.Fatalf("instrumented port.rs:\n%s", gotPort)
	}
	originalPort, err := os.ReadFile(filepath.Join(src, "port.rs"))
	if err != nil || string(originalPort) != port {
		t.Fatalf("instrumentation changed the original source: %q, err=%v", originalPort, err)
	}
	if _, err := hotpathCopySources(filepath.Join(root, "missing"), dst); err == nil ||
		!strings.Contains(err.Error(), "copying hotpath sources") {
		t.Fatalf("missing source error = %v", err)
	}
}

func TestHotpathShadowManifestKeepsDepsFeaturesAndRelease(t *testing.T) {
	crate := filepath.Join(t.TempDir(), "demo-app")
	manifest := `[package]
name = "demo-app"
version = "0.1.0"
edition = "2021"

[dependencies]
serde = "1"
helper = { path = "../helper", features = ["x"] }
hotpath = "0.1"

[dependencies.localdep]
path = "./local"
features = ["f"]

[features]
default = ["x"]
x = []

[target.'cfg(unix)'.dependencies]
unixdep = { path = "vendor/unix" }

[target.'cfg(windows)'.dependencies.win]
path = '/not-a-double-quoted-path'

[profile.release]
lto = true
`
	packageName, out, err := hotpathShadowManifest(manifest, crate)
	if err != nil {
		t.Fatal(err)
	}
	if packageName != "rust-anything-hotpath-demo-app" {
		t.Fatalf("package = %q", packageName)
	}
	for _, want := range []string{
		`name = "rust-anything-hotpath-demo-app"`,
		`version = "0.0.0"`, `edition = "2021"`, `publish = false`, "[workspace]",
		"[[bin]]", `path = "src/main.rs"`,
		`hotpath = { version = "0.33", features = ["hotpath", "hotpath-alloc"] }`,
		`helper = { path = "` + filepath.Join(crate, "..", "helper") + `", features = ["x"] }`,
		`serde = "1"`, `[dependencies.localdep]`,
		`path = "` + filepath.Join(crate, "local") + `"`,
		"[features]", `default = ["x"]`, "[profile.release]", "lto = true",
		"[target.'cfg(unix)'.dependencies]",
		`unixdep = { path = "` + filepath.Join(crate, "vendor", "unix") + `" }`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("shadow manifest missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "hotpath = {") != 1 || strings.Count(out, `hotpath = "0.1"`) != 0 {
		t.Errorf("hotpath dependency was not replaced exactly once:\n%s", out)
	}
	if strings.Count(out, `serde = "1"`) != 1 || strings.Count(out, `serde_json = "1"`) != 1 {
		t.Errorf("serde dependencies were duplicated or missing:\n%s", out)
	}
}

func TestHotpathShadowManifestAddsDependenciesAndRejectsWorkspaceInheritance(t *testing.T) {
	packageName, out, err := hotpathShadowManifest("[package]\nname = \"demo\"\n", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if packageName != "rust-anything-hotpath-demo" {
		t.Fatalf("package = %q", packageName)
	}
	for _, want := range []string{`hotpath = { version = "0.33"`, `serde = "1"`, `serde_json = "1"`, `edition = "2021"`} {
		if !strings.Contains(out, want) {
			t.Errorf("minimal manifest missing %q:\n%s", want, out)
		}
	}
	if _, _, err := hotpathShadowManifest("[package]\nname = \"demo\"\nversion.workspace = true\n", t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "inherits settings from a workspace") {
		t.Fatalf("workspace error = %v", err)
	}
	if _, _, err := hotpathShadowManifest("[dependencies]\nserde = \"1\"\n", t.TempDir()); err == nil ||
		!strings.Contains(err.Error(), "no package name") {
		t.Fatalf("missing package name error = %v", err)
	}
}

func TestHotpathManifestSectionsKeepMultiLineArraysInsideTheirKey(t *testing.T) {
	manifest := `[package]
name = "demo"
edition = "2021"

[features]
default = [
  ["a", "b"],
  ["c", "d"],
]
extra = [
  "a",
]

[profile.release]
lto = true
`
	_, out, err := hotpathShadowManifest(manifest, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[features]", "default = [", `["a", "b"],`, `["c", "d"],`, "[profile.release]", "lto = true"} {
		if !strings.Contains(out, want) {
			t.Errorf("multi-line features missing %q:\n%s", want, out)
		}
	}
	if strings.Count(out, "[profile.release]") != 1 {
		t.Fatalf("the release section was lost after the multi-line arrays:\n%s", out)
	}
}
