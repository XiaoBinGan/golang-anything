package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hotpathParityCrate lays out the crate from upstream tests/profile_hotpath.rs: public and
// private functions, a class, an async function, and an opaque argument type that the generated
// replay cannot decode.
func hotpathParityCrate(t *testing.T) string {
	t.Helper()
	crate := filepath.Join(t.TempDir(), "crate-folder")
	files := map[string]string{
		"Cargo.toml": `[package]
name = "demo"
version = "0.1.0"
edition = "2024"

[lib]
crate-type = ["cdylib", "rlib"]

[dependencies]
serde = "1"
serde_json = "1"
`,
		"src/lib.rs": `pub mod port;

#[unsafe(no_mangle)]
pub extern "C" fn glue() {}
`,
		"src/port.rs": `use serde_json::Value;

/// Port of ` + "`wordCount`" + `
pub fn word_count(text: String, options: Value) -> Result<f64, String> {
    if options.get("fail").is_some() {
        return Err("fail".into());
    }
    Ok(words(&text).len() as f64)
}

fn words(text: &str) -> Vec<String> {
    text.split_whitespace().map(norm).collect()
}

fn norm(w: &str) -> String {
    w.to_lowercase()
}

pub fn scale(x: f64, by: Option<f64>) -> f64 {
    if x.is_infinite() {
        panic!("infinite");
    }
    x * by.unwrap_or(1.0)
}

pub fn joined(parts: &[String]) -> String {
    parts.join("-")
}

pub struct Opaque(u8);

pub fn opaque(o: Opaque) -> u8 {
    o.0
}

pub async fn later(x: f64) -> f64 {
    x
}

/// Port of class ` + "`Counter`" + `
pub struct Counter {
    n: f64,
}

impl Counter {
    pub fn new(start: f64) -> Self {
        Self { n: start }
    }

    pub fn add(&mut self, by: f64) -> f64 {
        self.n += by;
        self.n
    }
}
`,
		"cases.jsonl": `{"fn":"wordCount","args":["Hello World 0",{}],"ok":3}
{"class":"Counter","ctor":[1],"calls":[{"method":"add","args":[2]},{"method":"add","args":[3]}]}
{"fn":"gone","args":[1],"ok":1}
`,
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

// installHotpathParityCargo fakes cargo for the upstream fixture. The first build rejects the
// arm for Opaque, as rustc does when its serde bound is missing; the second succeeds and the
// replay binary writes the report hotpath produces for the fixture's 55 replayed cases.
func installHotpathParityCargo(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	report := `{"functions_timing":{"time_elapsed":"2.00 ms","data":[` +
		`{"name":"rust_anything_hotpath_demo::port::scale","calls":3,"avg":"1µs","percentiles":{"p95":"2µs"},"total":"3µs","percent_total":"30","location":{"file":"src/port.rs","line":19}},` +
		`{"name":"rust_anything_hotpath_demo::port::word_count","calls":51,"avg":"1µs","percentiles":{"p95":"2µs"},"total":"51µs","percent_total":"50","location":{"file":"src/port.rs","line":4}},` +
		`{"name":"rust_anything_hotpath_demo::port::words","calls":50,"avg":"1µs","percentiles":{"p95":"2µs"},"total":"50µs","percent_total":"10","location":{"file":"src/port.rs","line":11}},` +
		`{"name":"rust_anything_hotpath_demo::port::norm","calls":150,"avg":"1µs","percentiles":{"p95":"2µs"},"total":"150µs","percent_total":"5","location":{"file":"src/port.rs","line":15}},` +
		`{"name":"rust_anything_hotpath_demo::port::joined","calls":1,"avg":"1µs","percentiles":{"p95":"1µs"},"total":"1µs","percent_total":"1","location":{"file":"src/port.rs","line":26}},` +
		`{"name":"rust_anything_hotpath_demo::port::Counter::add","calls":2,"avg":"1µs","percentiles":{"p95":"2µs"},"total":"2µs","percent_total":"4","location":{"file":"src/port.rs","line":50}}` +
		`]},"functions_alloc":{"data":[{"name":"rust_anything_hotpath_demo::port::words","total":"4.7 KB","avg":"96 B"}]}}`
	replay := `{"replayed":55,"undecoded":{"scale":1},"unknown":{"gone":1,"later":1,"opaque":1},"panicked":{"scale":1}}`
	script := `#!/bin/sh
set -eu
manifest=""
previous=""
for arg in "$@"; do
  if [ "$previous" = "--manifest-path" ]; then manifest="$arg"; fi
  previous="$arg"
done
shadow=$(dirname "$manifest")
if grep -q 'port::opaque' "$shadow/src/main.rs"; then
  line=$(grep -n 'port::opaque' "$shadow/src/main.rs" | head -n 1 | cut -d: -f1)
  printf '{"reason":"compiler-message","manifest_path":"%s","message":{"level":"error","message":"the trait bound Opaque: DeserializeOwned is not satisfied","rendered":"the trait bound Opaque: DeserializeOwned is not satisfied","spans":[{"is_primary":true,"file_name":"src/main.rs","line_start":%s}]}}\n' "$manifest" "$line"
  exit 101
fi
mkdir -p "$CARGO_TARGET_DIR/release"
bin="$CARGO_TARGET_DIR/release/rust-anything-hotpath-demo"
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
`
	script = strings.ReplaceAll(script, "__REPORT__", report)
	script = strings.ReplaceAll(script, "__REPLAY__", replay)
	if err := os.WriteFile(filepath.Join(dir, "cargo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CARGO_TARGET_DIR", filepath.Join(t.TempDir(), "target"))
}

func TestRunHotpathCoversEveryPortFunctionFromReplayedCases(t *testing.T) {
	crate := hotpathParityCrate(t)
	portBefore, err := os.ReadFile(filepath.Join(crate, "src", "port.rs"))
	if err != nil {
		t.Fatal(err)
	}
	manifestBefore, err := os.ReadFile(filepath.Join(crate, "Cargo.toml"))
	if err != nil {
		t.Fatal(err)
	}
	installHotpathParityCargo(t)

	report, err := RunHotpath(crate)
	if err != nil {
		t.Fatal(err)
	}
	if report.Schema != HotpathSchema || report.Replay.Replayed != 55 {
		t.Fatalf("report = %+v", report)
	}
	rows := map[string]HotpathRow{}
	for _, row := range report.Functions {
		rows[row.Name] = row
	}
	for name, calls := range map[string]uint64{
		"port::word_count":   51,
		"port::words":        50,
		"port::norm":         150,
		"port::scale":        3,
		"port::joined":       1,
		"port::Counter::add": 2,
	} {
		if rows[name].Calls != calls {
			t.Errorf("%s calls = %d, want %d (report %+v)", name, rows[name].Calls, calls, report)
		}
	}
	words := rows["port::words"]
	if words.P95 == "" || words.AllocTotal == nil || *words.AllocTotal != "4.7 KB" ||
		words.At == nil || *words.At != "src/port.rs:11" {
		t.Fatalf("words row = %+v", words)
	}
	for name := range rows {
		if strings.HasSuffix(name, "main") {
			t.Errorf("replay harness function was reported: %q", name)
		}
	}
	if report.Replay.Undecoded["scale"] != 1 || report.Replay.Panicked["scale"] != 1 {
		t.Fatalf("scale outcomes = %+v", report.Replay)
	}
	for _, name := range []string{"gone", "later", "opaque"} {
		if report.Replay.Unknown[name] != 1 {
			t.Errorf("unknown[%s] = %d, want 1 (replay %+v)", name, report.Replay.Unknown[name], report.Replay)
		}
	}
	var left []string
	for _, item := range report.NotReplayed {
		left = append(left, item.Name)
	}
	if strings.Join(left, ",") != "later,opaque" {
		t.Fatalf("not replayed = %v, want [later opaque]", left)
	}

	portAfter, err := os.ReadFile(filepath.Join(crate, "src", "port.rs"))
	if err != nil {
		t.Fatal(err)
	}
	manifestAfter, err := os.ReadFile(filepath.Join(crate, "Cargo.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(portAfter) != string(portBefore) || string(manifestAfter) != string(manifestBefore) {
		t.Fatal("RunHotpath changed the original crate")
	}
	copyPort, err := os.ReadFile(filepath.Join(crate, "target", "hotpath", "src", "port.rs"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(copyPort), "#[hotpath::measure] fn norm(") {
		t.Fatalf("shadow port was not instrumented:\n%s", copyPort)
	}
}

func TestRunHotpathRefusesMissingCasesBeforeStaging(t *testing.T) {
	crate := hotpathParityCrate(t)
	if err := os.Remove(filepath.Join(crate, "cases.jsonl")); err != nil {
		t.Fatal(err)
	}
	_, err := RunHotpath(crate)
	if err == nil || !strings.Contains(err.Error(), "no cases.jsonl") ||
		!strings.Contains(err.Error(), "golang-anything record") {
		t.Fatalf("missing cases error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(crate, "target", "hotpath")); !os.IsNotExist(statErr) {
		t.Fatalf("missing cases staged a shadow tree: %v", statErr)
	}
}
