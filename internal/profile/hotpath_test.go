package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseHotpathAttributesInclusiveTimingAndExclusiveAllocations(t *testing.T) {
	hotpathJSON := `{
	  "functions_timing": {
	    "time_elapsed": "1.25 ms",
	    "data": [
	      {"name":"app::sort::run","calls":52,"avg":"24µs","percentiles":{"p95":"41µs"},"total":"1.2ms","percent_total":"60.5","location":{"file":"src/port.rs","line":10}},
	      {"name":"app::sort::inner","calls":7,"avg":"3µs","percentiles":{"p95":"5µs"},"total":"21µs","percent_total":"1.0","location":{"file":"src/port.rs","line":22}},
	      {"name":"app::sort::main_wrap","calls":1,"avg":"1s","percentiles":{"p95":"1s"},"total":"1s","percent_total":"100","location":{"file":"src/main.rs","line":3}},
	      {"name":"app::sort::no_location","calls":1},
	      {"calls":1,"location":{"file":"src/port.rs","line":1}}
	    ]
	  },
	  "functions_alloc": {"data":[
	    {"name":"app::sort::run","total":"1.5 KB","avg":"30 B"},
	    {"name":"app::sort::main_wrap","total":"9 KB","avg":"9 KB"}
	  ]}
	}`
	replayJSON := `{"replayed":50,"undecoded":{"app::sort::run":1},"unknown":{"gone":1},"panicked":{"app::sort::boom":2}}`

	rep, err := ParseHotpath(HotpathOptions{CrateDir: "/x/app", CrateIdent: "app"},
		[]byte(hotpathJSON), []byte(replayJSON))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Schema != HotpathSchema || rep.CrateDir != "/x/app" || rep.Elapsed != "1.25 ms" {
		t.Fatalf("report header = %+v", rep)
	}
	if rep.Replay.Replayed != 50 || rep.Replay.Undecoded["app::sort::run"] != 1 ||
		rep.Replay.Unknown["gone"] != 1 || rep.Replay.Panicked["app::sort::boom"] != 2 {
		t.Fatalf("replay = %+v", rep.Replay)
	}
	if len(rep.Functions) != 3 {
		t.Fatalf("rows = %+v; the main harness row and the nameless row must be dropped", rep.Functions)
	}
	run := rep.Functions[0]
	if run.Name != "sort::run" || run.Calls != 52 || run.Avg != "24µs" || run.P95 != "41µs" ||
		run.Total != "1.2ms" || run.Percent != "60.5" {
		t.Fatalf("inclusive timing row = %+v", run)
	}
	if run.AllocTotal == nil || *run.AllocTotal != "1.5 KB" || run.AllocAvg == nil || *run.AllocAvg != "30 B" {
		t.Fatalf("own allocation attribution = %+v", run)
	}
	if run.At == nil || *run.At != "src/port.rs:10" {
		t.Fatalf("location = %v", run.At)
	}
	inner := rep.Functions[1]
	if inner.Name != "sort::inner" || inner.AllocTotal != nil || inner.AllocAvg != nil {
		t.Fatalf("a function without an allocation row must not borrow another's = %+v", inner)
	}
	if inner.At == nil || *inner.At != "src/port.rs:22" {
		t.Fatalf("location = %v", inner.At)
	}
	noLocation := rep.Functions[2]
	if noLocation.Name != "sort::no_location" || noLocation.Calls != 1 || noLocation.Total != "" || noLocation.At != nil {
		t.Fatalf("missing optional fields must take upstream's zero values = %+v", noLocation)
	}

	md := rep.Markdown()
	for _, want := range []string{
		"# hotpath profile: `/x/app`\n\n50 recorded cases replayed in Rust, without the bridge (1.25 ms).\n\n",
		"| Function | Calls | Avg | P95 | Total | % | Allocated | Avg alloc |\n",
		"| `sort::run` | 52 | 24µs | 41µs | 1.2ms | 60.5 | 1.5 KB | 30 B |",
		"| `sort::inner` | 7 | 3µs | 5µs | 21µs | 1.0 | - | - |",
		"Times are inclusive (a function's total holds the functions it calls)",
		"allocations are each function's own.",
		"## Not covered",
		"- Cases left out: 1 with arguments the replay could not decode (`app::sort::run` 1).",
		"- Cases left out: 1 with no function the replay calls (`gone` 1).",
		"- Cases left out: 2 with a panic (`app::sort::boom` 2).",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown is missing %q:\n%s", want, md)
		}
	}
}

func TestParseHotpathDefaultsAndRejectsInvalidReplayCounts(t *testing.T) {
	rep, err := ParseHotpath(HotpathOptions{CrateDir: "/x/app", CrateIdent: "app"}, []byte(`{}`), []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Schema != HotpathSchema || len(rep.Functions) != 0 || rep.Elapsed != "" {
		t.Fatalf("empty report = %+v", rep)
	}
	if rep.Replay.Replayed != 0 || rep.Replay.Undecoded == nil || rep.Replay.Unknown == nil || rep.Replay.Panicked == nil {
		t.Fatalf("missing replay tables must be empty, not nil: %+v", rep.Replay)
	}
	if md := rep.Markdown(); !strings.HasSuffix(md,
		"0 recorded cases replayed in Rust, without the bridge ().\n\nNo measured function of the port ran.\n") {
		t.Fatalf("empty report markdown:\n%s", md)
	}

	for _, tc := range []struct {
		name, replay, want string
	}{
		{"negative replayed", `{"replayed":-1}`, "replayed is negative"},
		{"negative undecoded", `{"undecoded":{"f":-2}}`, `undecoded["f"] is negative`},
		{"negative unknown", `{"unknown":{"f":-1}}`, `unknown["f"] is negative`},
		{"negative panicked", `{"panicked":{"f":-3}}`, `panicked["f"] is negative`},
		{"broken replay", `{`, "hotpath replay summary"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseHotpath(HotpathOptions{CrateDir: "/x/app"}, []byte(`{}`), []byte(tc.replay))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
	if _, err := ParseHotpath(HotpathOptions{CrateDir: "/x/app"}, []byte(`{`), []byte(`{}`)); err == nil ||
		!strings.Contains(err.Error(), "hotpath report") {
		t.Fatalf("broken hotpath JSON error = %v", err)
	}

	sorted, err := ParseHotpath(HotpathOptions{CrateDir: "/x/app"}, []byte(`{}`),
		[]byte(`{"replayed":1,"unknown":{"b":1,"a":2}}`))
	if err != nil {
		t.Fatal(err)
	}
	if md := sorted.Markdown(); !strings.Contains(md, "(`a` 2, `b` 1)") {
		t.Fatalf("names in a count group must be sorted:\n%s", md)
	}
}

func TestHotpathMarkdownSingularReplayAndLeftLists(t *testing.T) {
	rep := HotpathReport{
		CrateDir: "/x/app",
		Elapsed:  "1.00 ms",
		Replay:   HotpathReplay{Replayed: 1},
		NotReplayed: []HotpathLeft{
			{Name: "app::later", Why: "async: the replay calls the port synchronously"},
		},
		Unmeasured: []HotpathLeft{
			{Name: "src/port.rs:7 words", Why: "does not compile under the attribute"},
		},
	}
	md := rep.Markdown()
	wantPrefix := "# hotpath profile: `/x/app`\n\n1 recorded case replayed in Rust, without the bridge (1.00 ms).\n\n"
	if !strings.HasPrefix(md, wantPrefix) {
		t.Fatalf("one case must read singular:\n%s", md)
	}
	for _, want := range []string{
		"- `app::later` is not replayed: async: the replay calls the port synchronously\n",
		"- `src/port.rs:7 words` is not measured: does not compile under the attribute\n",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown is missing %q:\n%s", want, md)
		}
	}
	rep.Replay.Replayed = 55
	if md := rep.Markdown(); !strings.HasPrefix(md,
		"# hotpath profile: `/x/app`\n\n55 recorded cases replayed in Rust, without the bridge (1.00 ms).\n\n") {
		t.Fatalf("many cases must read plural:\n%s", md)
	}
}

func TestReplayCasesCountsOutcomesByNameAndRecoversPanics(t *testing.T) {
	cases := strings.Join([]string{
		`{"fn":"ok","args":[1]}`,
		`{"fn":"ok","args":[2]}`,
		`{"class":"Counter","ctor":[1],"calls":[{"method":"add","args":[2]}]}`,
		`{"fn":"","class":"Counter"}`,
		`{"fn":"bad"}`,
		`{"fn":"bad"}`,
		`{"fn":"panic"}`,
		`{"fn":"unknown"}`,
		`{"fn":"weird"}`,
		`[1,2]`,
		`not json`,
		``,
	}, "\n") + "\n"
	replay := ReplayCases([]byte(cases), func(value any) HotpathOutcome {
		object, ok := value.(map[string]any)
		if !ok {
			return HotpathUnknown
		}
		fn, fnIsString := object["fn"].(string)
		class, _ := object["class"].(string)
		switch {
		case fnIsString && fn == "panic":
			panic("boom")
		case fnIsString && fn == "ok":
			return HotpathReplayed
		case !fnIsString && class == "Counter":
			return HotpathReplayed
		case fnIsString && fn == "bad":
			return HotpathUndecoded
		case fnIsString && fn == "" && class == "Counter":
			return HotpathUndecoded
		case fnIsString && fn == "weird":
			return HotpathOutcome(99)
		default:
			return HotpathUnknown
		}
	})
	if replay.Replayed != 3 {
		t.Fatalf("replayed = %d, want 3: %+v", replay.Replayed, replay)
	}
	if replay.Undecoded["bad"] != 2 || replay.Undecoded[""] != 1 || len(replay.Undecoded) != 2 {
		t.Fatalf("undecoded = %+v", replay.Undecoded)
	}
	if replay.Unknown["unknown"] != 1 || replay.Unknown["weird"] != 1 || replay.Unknown[""] != 1 ||
		len(replay.Unknown) != 3 {
		t.Fatalf("unknown = %+v", replay.Unknown)
	}
	if replay.Panicked["panic"] != 1 || len(replay.Panicked) != 1 {
		t.Fatalf("panicked = %+v", replay.Panicked)
	}
	if nilRun := ReplayCases([]byte(`{"fn":"ok"}`), nil); nilRun.Replayed != 0 || len(nilRun.Unknown) != 0 {
		t.Fatalf("nil run = %+v", nilRun)
	}
}

func TestReadHotpathReadsTheShadowLayoutAndFallsBackToTheDirectoryName(t *testing.T) {
	crate := filepath.Join(t.TempDir(), "my-app")
	shadow := filepath.Join(crate, "target", "hotpath")
	if err := os.MkdirAll(shadow, 0o755); err != nil {
		t.Fatal(err)
	}
	hotpathJSON := `{"functions_timing":{"time_elapsed":"2.00 ms","data":[
	  {"name":"my_app::double","calls":4,"avg":"1µs","percentiles":{"p95":"2µs"},"total":"4µs","percent_total":"80","location":{"file":"src/port.rs","line":3}},
	  {"name":"my_app::helper","calls":4,"avg":"500ns","percentiles":{"p95":"1µs"},"total":"2µs","percent_total":"20","location":{"file":"src/port.rs","line":8}}
	]},"functions_alloc":{"data":[{"name":"my_app::helper","total":"64 B","avg":"16 B"}]}}`
	if err := os.WriteFile(filepath.Join(shadow, "hotpath.json"), []byte(hotpathJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shadow, "replay.json"), []byte(`{"replayed":4}`), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := ReadHotpath(crate, "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.CrateDir != crate {
		t.Fatalf("crate dir = %q, want %q", rep.CrateDir, crate)
	}
	if len(rep.Functions) != 2 || rep.Functions[0].Name != "double" || rep.Functions[1].Name != "helper" {
		t.Fatalf("directory-derived crate prefix was not stripped: %+v", rep.Functions)
	}
	if rep.Functions[1].AllocTotal == nil || *rep.Functions[1].AllocTotal != "64 B" {
		t.Fatalf("allocation attribution = %+v", rep.Functions[1])
	}
	if rep.Replay.Replayed != 4 || rep.Elapsed != "2.00 ms" {
		t.Fatalf("report = %+v", rep)
	}

	if _, err := ReadHotpath(filepath.Join(t.TempDir(), "missing"), ""); err == nil ||
		!strings.Contains(err.Error(), "reading hotpath report") {
		t.Fatalf("missing report error = %v", err)
	}
}

// hotpath names every function with Cargo's package ident, which need not equal the crate folder.
func TestReadHotpathPrefersTheCargoPackageNameAndKeepsAnExplicitIdent(t *testing.T) {
	crate := filepath.Join(t.TempDir(), "crate-folder")
	shadow := filepath.Join(crate, "target", "hotpath")
	if err := os.MkdirAll(shadow, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "Cargo.toml"),
		[]byte("[workspace]\nmembers = []\n\n[package]\nname = \"my-hot-app\" # the package, not the folder\nversion = \"0.1.0\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hotpathJSON := `{"functions_timing":{"time_elapsed":"1.00 ms","data":[
	  {"name":"my_hot_app::double","calls":4,"avg":"1µs","percentiles":{"p95":"2µs"},"total":"4µs","percent_total":"80"}
	]}}`
	if err := os.WriteFile(filepath.Join(shadow, "hotpath.json"), []byte(hotpathJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shadow, "replay.json"), []byte(`{"replayed":4}`), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := ReadHotpath(crate, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Functions) != 1 || rep.Functions[0].Name != "double" {
		t.Fatalf("package-name prefix was not stripped: %+v", rep.Functions)
	}

	explicit, err := ReadHotpath(crate, "other_ident")
	if err != nil {
		t.Fatal(err)
	}
	if len(explicit.Functions) != 1 || explicit.Functions[0].Name != "my_hot_app::double" {
		t.Fatalf("explicit ident changed the prefix: %+v", explicit.Functions)
	}
}
