package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// installFakeHotpathCargo puts a cargo command first on PATH. A successful build creates a
// release binary that writes the fixture's hotpath report and replay summary, so RunHotpath's
// real staging, build loop, execution and parsing are exercised without the crates.io hotpath
// dependency.
func installFakeHotpathCargo(t *testing.T, packageName, reportJSON, replayJSON string) {
	t.Helper()
	dir := t.TempDir()
	fake := `#!/bin/sh
set -eu
mkdir -p "$CARGO_TARGET_DIR/release"
bin="$CARGO_TARGET_DIR/release/__PACKAGE__"
cat > "$bin" <<'BIN'
#!/bin/sh
set -eu
cat > "$HOTPATH_OUTPUT_PATH" <<'JSON'
__REPORT__
JSON
cat > "$2" <<'JSON'
__REPLAY__
JSON
BIN
chmod +x "$bin"
printf '%s\n' '{"reason":"build-finished","success":true}'
`
	fake = strings.ReplaceAll(fake, "__PACKAGE__", packageName)
	fake = strings.ReplaceAll(fake, "__REPORT__", reportJSON)
	fake = strings.ReplaceAll(fake, "__REPLAY__", replayJSON)
	if err := os.WriteFile(filepath.Join(dir, "cargo"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CARGO_TARGET_DIR", filepath.Join(t.TempDir(), "target"))
}

func hotpathRunTestCrate(t *testing.T) string {
	t.Helper()
	crate := filepath.Join(t.TempDir(), "crate-folder")
	files := map[string]string{
		"Cargo.toml": "[package]\nname = \"demo\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n[dependencies]\nhelper = { path = \"../helper\" }\n",
		"src/port.rs": `/// Port of ` + "`wordCount`" + `
pub fn word_count(s: String) -> usize {
    s.split(' ').count()
}

/// Port of ` + "`later`" + `
pub async fn later(s: String) -> usize {
    s.len()
}
`,
		"src/lib.rs":         "pub mod port;\n",
		"src/other.rs":       "pub fn untouched() {}\n",
		"cases.jsonl":        "{\"fn\":\"wordCount\",\"args\":[\"a b\"],\"ok\":2}\n",
		"Cargo.lock":         "# fixture lock\n",
		"rust-anything.json": "{\"language\":\"js\"}\n",
	}
	for name, content := range files {
		path := filepath.Join(crate, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return crate
}

func TestRunHotpathStagesBuildsReplaysAndReportsAsyncLeftOut(t *testing.T) {
	crate := hotpathRunTestCrate(t)
	report := `{"functions_timing":{"time_elapsed":"1.50 ms","data":[` +
		`{"name":"rust_anything_hotpath_demo::word_count","calls":2,"avg":"1µs","percentiles":{"p95":"2µs"},"total":"2µs","percent_total":"90","location":{"file":"src/port.rs","line":2}},` +
		`{"name":"rust_anything_hotpath_demo::untouched","calls":1,"avg":"1µs","percentiles":{"p95":"1µs"},"total":"1µs","percent_total":"10","location":{"file":"src/other.rs","line":1}}` +
		`]},"functions_alloc":{"data":[{"name":"rust_anything_hotpath_demo::word_count","total":"8 B","avg":"4 B"}]}}`
	installFakeHotpathCargo(t, "rust-anything-hotpath-demo", report, `{"replayed":1,"undecoded":{"wordCount":1}}`)

	got, err := RunHotpath(crate)
	if err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(crate)
	if err != nil {
		t.Fatal(err)
	}
	if got.CrateDir != abs || got.Schema != HotpathSchema || got.Elapsed != "1.50 ms" {
		t.Fatalf("report header = %+v", got)
	}
	if got.Replay.Replayed != 1 || got.Replay.Undecoded["wordCount"] != 1 {
		t.Fatalf("replay = %+v", got.Replay)
	}
	if len(got.Functions) != 2 || got.Functions[0].Name != "word_count" || got.Functions[1].Name != "untouched" {
		t.Fatalf("functions = %+v", got.Functions)
	}
	first := got.Functions[0]
	if first.At == nil || *first.At != "src/port.rs:2" || first.AllocTotal == nil || *first.AllocTotal != "8 B" ||
		first.AllocAvg == nil || *first.AllocAvg != "4 B" || first.P95 != "2µs" || first.Percent != "90" {
		t.Fatalf("full timing/allocation/location row = %+v", first)
	}
	if len(got.NotReplayed) != 1 || got.NotReplayed[0].Name != "later" ||
		!strings.Contains(got.NotReplayed[0].Why, "async") {
		t.Fatalf("not replayed = %+v", got.NotReplayed)
	}
	if len(got.Unmeasured) != 0 {
		t.Fatalf("unmeasured = %+v", got.Unmeasured)
	}

	shadow := filepath.Join(crate, "target", "hotpath")
	manifest, err := os.ReadFile(filepath.Join(shadow, "Cargo.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifest), `hotpath = { version = "0.33"`) ||
		!strings.Contains(string(manifest), filepath.Join(crate, "..", "helper")) {
		t.Fatalf("shadow manifest:\n%s", manifest)
	}
	if lock, err := os.ReadFile(filepath.Join(shadow, "Cargo.lock")); err != nil || string(lock) != "# fixture lock\n" {
		t.Fatalf("shadow lock = %q, err = %v", lock, err)
	}
	if _, err := os.Stat(filepath.Join(shadow, "src", "lib.rs")); !os.IsNotExist(err) {
		t.Errorf("lib.rs should not be copied to the shadow: err=%v", err)
	}
	mainRaw, err := os.ReadFile(filepath.Join(shadow, "src", "main.rs"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mainRaw), "black_box(port::word_count(p0))") ||
		strings.Contains(string(mainRaw), "port::later") {
		t.Fatalf("generated replay main:\n%s", mainRaw)
	}
	shadowPort, err := os.ReadFile(filepath.Join(shadow, "src", "port.rs"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(shadowPort), "#[hotpath::measure] pub fn word_count(") {
		t.Fatalf("shadow port was not instrumented:\n%s", shadowPort)
	}
	original, err := os.ReadFile(filepath.Join(crate, "src", "port.rs"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(original), "#[hotpath::measure]") {
		t.Fatalf("RunHotpath changed the original port:\n%s", original)
	}
	for _, name := range []string{"hotpath.json", "replay.json"} {
		if _, err := os.Stat(filepath.Join(shadow, name)); err != nil {
			t.Errorf("replay output %s: %v", name, err)
		}
	}
}

func TestRunHotpathRequiresPortAndCasesAndReadsPythonManifest(t *testing.T) {
	dir := t.TempDir()
	if _, err := RunHotpath(dir); err == nil || !strings.Contains(err.Error(), "no src/port.rs") {
		t.Fatalf("missing port error = %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "port.rs"), []byte("pub fn run() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RunHotpath(dir); err == nil || !strings.Contains(err.Error(), "no cases.jsonl") {
		t.Fatalf("missing cases error = %v", err)
	}

	python, err := hotpathCratePython(dir)
	if err != nil || python {
		t.Fatalf("no manifest: python=%v err=%v", python, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(`{"language":"js"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rust-anything.json"), []byte(`{"language":"python"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	python, err = hotpathCratePython(dir)
	if err != nil || !python {
		t.Fatalf("upstream manifest should win: python=%v err=%v", python, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "rust-anything.json"), []byte(`{`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := hotpathCratePython(dir); err == nil || !strings.Contains(err.Error(), "rust-anything.json") {
		t.Fatalf("malformed manifest error = %v", err)
	}
}
