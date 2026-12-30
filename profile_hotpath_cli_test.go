package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/profile"
)

// hotpathCLICrate lays out a crate the way an upstream `profile --hotpath` run leaves it: a
// Cargo.toml whose package name differs from the folder, and the report and replay summary under
// target/hotpath. Nothing is built or run, so the test does not need cargo.
func hotpathCLICrate(t *testing.T) string {
	t.Helper()
	crate := filepath.Join(t.TempDir(), "crate-folder")
	shadow := filepath.Join(crate, "target", "hotpath")
	if err := os.MkdirAll(shadow, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "Cargo.toml"),
		[]byte("[package]\nname = \"my-hot-app\"\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hotpathJSON := `{"functions_timing":{"time_elapsed":"2.00 ms","data":[
	  {"name":"my_hot_app::word_count","calls":50,"avg":"1µs","percentiles":{"p95":"2µs"},"total":"50µs","percent_total":"90","location":{"file":"src/port.rs","line":4}},
	  {"name":"my_hot_app::norm","calls":100,"avg":"500ns","percentiles":{"p95":"1µs"},"total":"50µs","percent_total":"10","location":{"file":"src/port.rs","line":9}}
	]},"functions_alloc":{"data":[{"name":"my_hot_app::word_count","total":"64 B","avg":"16 B"}]}}`
	if err := os.WriteFile(filepath.Join(shadow, "hotpath.json"), []byte(hotpathJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shadow, "replay.json"),
		[]byte(`{"replayed":3,"undecoded":{"wordCount":1}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return crate
}

func TestProfileHotpathCLIPrintsTheExistingReportAsMarkdown(t *testing.T) {
	crate := hotpathCLICrate(t)
	out, _ := runWith(t, "profile", "--hotpath", crate)
	for _, want := range []string{
		"# hotpath profile: `" + crate + "`",
		"3 recorded cases replayed in Rust, without the bridge (2.00 ms).",
		"| `word_count` | 50 | 1µs | 2µs | 50µs | 90 | 64 B | 16 B |",
		"| `norm` | 100 | 500ns | 1µs | 50µs | 10 | - | - |",
		"Cases left out: 1 with arguments the replay could not decode (`wordCount` 1).",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("markdown missing %q:\n%s", want, out)
		}
	}
}

func TestProfileHotpathCLIPrintsTheReportAsJSONAfterTheCrate(t *testing.T) {
	crate := hotpathCLICrate(t)
	out, _ := runWith(t, "profile", "--hotpath", crate, "--json")
	var rep profile.HotpathReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("JSON output: %v\n%s", err, out)
	}
	if rep.Schema != profile.HotpathSchema || rep.Replay.Replayed != 3 || len(rep.Functions) != 2 {
		t.Fatalf("report = %+v", rep)
	}
	if rep.Functions[0].Name != "word_count" || rep.Functions[1].Name != "norm" {
		t.Fatalf("package-name prefix was not stripped: %+v", rep.Functions)
	}
	if rep.Replay.Undecoded["wordCount"] != 1 {
		t.Fatalf("replay summary = %+v", rep.Replay)
	}
}

func TestProfileHotpathCLIConflictsAndMissingReport(t *testing.T) {
	crate := hotpathCLICrate(t)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"pprof", []string{"--hotpath", "--pprof", "cpu.pb.gz", crate}, "either --hotpath or --pprof"},
		{"workload", []string{"--hotpath", crate, "--", "node", "x.js"}, "either --hotpath or a workload"},
		{"command", []string{"--hotpath", "--command", "node x.js", crate}, "either --hotpath or a workload"},
		{"missing", []string{"--hotpath", filepath.Join(t.TempDir(), "absent")}, "reading hotpath report"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := runProfile(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

// A --timeout on `profile --hotpath` bounds the build and replay, as it bounds a live workload.
func TestProfileHotpathThreadsTimeoutIntoTheReplayContext(t *testing.T) {
	crate := t.TempDir()
	if err := os.MkdirAll(filepath.Join(crate, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "src", "port.rs"), []byte("pub fn hot() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := runProfile([]string{"--hotpath", "--timeout", "1ns", crate})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("hotpath timeout error = %v, want context deadline exceeded", err)
	}
}
