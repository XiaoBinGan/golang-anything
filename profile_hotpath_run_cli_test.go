package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfileHotpathCLIRunsAReplayableCrate(t *testing.T) {
	crate := filepath.Join(t.TempDir(), "crate-folder")
	files := map[string]string{
		"Cargo.toml": "[package]\nname = \"demo\"\nversion = \"0.1.0\"\n",
		"src/port.rs": `/// Port of ` + "`wordCount`" + `
pub fn word_count(s: String) -> usize {
    s.split(' ').count()
}
`,
		"src/lib.rs":  "pub mod port;\n",
		"cases.jsonl": "{\"fn\":\"wordCount\",\"args\":[\"a b\"],\"ok\":2}\n",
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
	fakeDir := t.TempDir()
	report := `{"functions_timing":{"time_elapsed":"2.00 ms","data":[{"name":"rust_anything_hotpath_demo::word_count","calls":3,"avg":"1µs","percentiles":{"p95":"2µs"},"total":"3µs","percent_total":"100","location":{"file":"src/port.rs","line":2}}]}}`
	fake := `#!/bin/sh
set -eu
mkdir -p "$CARGO_TARGET_DIR/release"
bin="$CARGO_TARGET_DIR/release/rust-anything-hotpath-demo"
cat > "$bin" <<'BIN'
#!/bin/sh
cat > "$HOTPATH_OUTPUT_PATH" <<'JSON'
__REPORT__
JSON
cat > "$2" <<'JSON'
{"replayed":1}
JSON
BIN
chmod +x "$bin"
`
	fake = strings.ReplaceAll(fake, "__REPORT__", report)
	if err := os.WriteFile(filepath.Join(fakeDir, "cargo"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CARGO_TARGET_DIR", filepath.Join(t.TempDir(), "target"))
	out, errOut := runWith(t, "profile", "--hotpath", crate)
	for _, want := range []string{
		"# hotpath profile: `" + crate + "`",
		"1 recorded case replayed in Rust, without the bridge (2.00 ms).",
		"| `word_count` | 3 | 1µs | 2µs | 3µs | 100 | - | - |",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("CLI output missing %q:\n%s\nstderr: %s", want, out, errOut)
		}
	}
}
