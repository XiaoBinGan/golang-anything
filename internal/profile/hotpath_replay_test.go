package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func hotpathTestLine(text, needle string) int {
	for i, line := range strings.Split(text, "\n") {
		if strings.Contains(line, needle) {
			return i + 1
		}
	}
	return 0
}

func TestHotpathCallArgsBorrowsMutatesStdoutAndPythonCustom(t *testing.T) {
	f := hotpathPortFn{Params: []hotpathPortParam{
		{Name: "stdout", Type: "&mut String"},
		{Name: "s", Type: "&str"},
		{Name: "maybe", Type: "Option<&str>"},
		{Name: "items", Type: "&[u8]"},
		{Name: "optional_items", Type: "Option<&[u8]>"},
		{Name: "n", Type: "i64"},
	}}
	decode, call := hotpathCallArgs(f, "Ran::Undecoded", "            ", false)
	for _, want := range []string{
		"let mut p0 = String::new();",
		"let Some(p1) = arg::<String>(args, 0) else { return Ran::Undecoded; };",
		"let Some(p2) = arg::<Option<String>>(args, 1)",
		"let Some(p3) = arg::<Vec<u8>>(args, 2)",
		"let Some(p4) = arg::<Option<Vec<u8>>>(args, 3)",
		"let Some(p5) = arg::<i64>(args, 4)",
	} {
		if !strings.Contains(decode, want) {
			t.Errorf("decode missing %q:\n%s", want, decode)
		}
	}
	if want := "&mut p0, &p1, p2.as_deref(), &p3, p4.as_deref(), p5"; call != want {
		t.Fatalf("call = %q, want %q", call, want)
	}

	widget := hotpathPortFn{Params: []hotpathPortParam{
		{Name: "w", Type: "Widget"},
		{Name: "plain", Type: "Vec<String>"},
	}}
	decode, call = hotpathCallArgs(widget, "Ran::Undecoded", "  ", true)
	if !strings.Contains(decode, "python_custom_arg::<Widget>(args, 0)") ||
		!strings.Contains(decode, "arg::<Vec<String>>(args, 1)") {
		t.Fatalf("Python readers:\n%s", decode)
	}
	if call != "p0, p1" {
		t.Fatalf("Python call = %q", call)
	}
}

func TestHotpathReplayMainDropsArmsAndMapsPiecesToTheirOwners(t *testing.T) {
	api := hotpathPort{
		Functions: []hotpathPortFn{
			{JSName: "add", RustName: "add", Params: []hotpathPortParam{{Name: "a", Type: "i64"}}, Ret: "i64"},
			{JSName: "later", RustName: "later", Async: true},
		},
		Classes: []hotpathPortClass{{
			JSName: "Counter", RustName: "Counter",
			Constructor: hotpathPortFn{JSName: "Counter.new", RustName: "new", Fallible: true},
			Methods: []hotpathPortFn{
				{JSName: "Counter.bump", RustName: "bump"},
				{JSName: "Counter.wait", RustName: "wait", Async: true},
			},
		}},
	}
	main := hotpathReplayMain(api, []string{"mod port;\n"}, []string{"use crate::helper::Thing;\n"}, nil, false)
	for _, want := range []string{
		"mod port;\n", "use crate::helper::Thing;\n", "use crate::port::*;\n",
		"const RA_PYTHON_INPUTS: bool = false;", "fn main() {",
		`(Some("add"), _)`, "black_box(port::add(p0));",
		`(None, Some("Counter"))`, "port::Counter::new()", "let Ok(mut o)",
		"black_box(o.bump());", "let _ = std::hint::black_box(o.bump());",
	} {
		if !strings.Contains(main.text, want) {
			t.Errorf("generated main missing %q:\n%s", want, main.text)
		}
	}
	if strings.Contains(main.text, "port::later") || strings.Contains(main.text, "o.wait") {
		t.Fatalf("an async function or method got a synchronous call:\n%s", main.text)
	}
	key, ok := main.pieceAt(hotpathTestLine(main.text, "port::add(p0)"))
	if !ok || key != hotpathFunctionKey("add") {
		t.Fatalf("add piece = %+v, %v", key, ok)
	}
	key, ok = main.pieceAt(hotpathTestLine(main.text, "o.bump()"))
	if !ok || key != hotpathMethodKey("Counter", "bump") {
		t.Fatalf("bump piece = %+v, %v", key, ok)
	}
	if _, ok := main.pieceAt(hotpathTestLine(main.text, "port::Counter::new()")); !ok {
		t.Fatal("class arm has no piece")
	}

	dropFn := map[hotpathKey]string{hotpathFunctionKey("add"): "signature unsupported"}
	withoutAdd := hotpathReplayMain(api, []string{"mod port;\n"}, nil, dropFn, false)
	if strings.Contains(withoutAdd.text, "port::add(") || !strings.Contains(withoutAdd.text, "port::Counter::new()") {
		t.Fatalf("dropping a function changed another arm:\n%s", withoutAdd.text)
	}
	dropMethod := map[hotpathKey]string{hotpathMethodKey("Counter", "bump"): "method unsupported"}
	withoutMethod := hotpathReplayMain(api, nil, nil, dropMethod, false)
	if strings.Contains(withoutMethod.text, "o.bump(") || !strings.Contains(withoutMethod.text, "port::Counter::new()") {
		t.Fatalf("dropping a method changed its constructor:\n%s", withoutMethod.text)
	}
	dropClass := map[hotpathKey]string{hotpathClassKey("Counter"): "class unsupported"}
	withoutClass := hotpathReplayMain(api, nil, nil, dropClass, false)
	if strings.Contains(withoutClass.text, "port::Counter") {
		t.Fatalf("dropping a class left its constructor or methods:\n%s", withoutClass.text)
	}
}

func TestHotpathBuildReplayDropsBadArmAndUnmeasuresBadFunction(t *testing.T) {
	shadow := t.TempDir()
	if err := os.MkdirAll(filepath.Join(shadow, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	source := "pub fn add(a: i64) -> i64 {\n    a\n}\n\npub fn keep() {}\n"
	instrumented, measured := instrumentHotpathSource(source)
	if err := os.WriteFile(filepath.Join(shadow, "src", "port.rs"), []byte(instrumented), 0o644); err != nil {
		t.Fatal(err)
	}
	api := parseHotpathPort(source)
	calls := 0
	build := func(shadowDir, _ string) ([]hotpathBuildError, error) {
		calls++
		mainRaw, err := os.ReadFile(filepath.Join(shadowDir, "src", "main.rs"))
		if err != nil {
			t.Fatal(err)
		}
		switch calls {
		case 1:
			return []hotpathBuildError{{
				file: "src/main.rs", line: hotpathTestLine(string(mainRaw), "port::add("),
				message: "add signature unsupported", rendered: "error: add",
			}}, nil
		case 2:
			return []hotpathBuildError{{
				file: "src/port.rs", line: 2,
				message: "attribute rejected", rendered: "error: attribute",
			}}, nil
		default:
			return nil, nil
		}
	}
	state, err := hotpathBuildReplay(shadow, filepath.Join(shadow, "target"), api,
		[]string{"mod port;\n"}, nil, false, map[string][]int{"src/port.rs": measured}, build)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("build calls = %d, want 3", calls)
	}
	if _, ok := state.Dropped[hotpathFunctionKey("add")]; !ok {
		t.Fatalf("dropped arms = %+v, want add", state.Dropped)
	}
	if len(state.Unmeasured) != 1 ||
		state.Unmeasured[0] != (HotpathLeft{Name: "src/port.rs:1 add", Why: "attribute rejected"}) {
		t.Fatalf("unmeasured = %+v", state.Unmeasured)
	}
	if strings.Contains(state.Main.text, "port::add(") {
		t.Fatalf("the failed arm remained in main.rs:\n%s", state.Main.text)
	}
	fixed, err := os.ReadFile(filepath.Join(shadow, "src", "port.rs"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(fixed), "#[hotpath::measure] pub fn add(") ||
		!strings.Contains(string(fixed), "#[hotpath::measure] pub fn keep(") {
		t.Fatalf("port after removing the failing measure:\n%s", fixed)
	}
}

func TestHotpathBuildReplayStopsWithoutProgressAndAtRoundLimit(t *testing.T) {
	shadow := t.TempDir()
	if err := os.MkdirAll(filepath.Join(shadow, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	api := hotpathPort{Functions: []hotpathPortFn{{JSName: "one", RustName: "one"}}}
	noProgress := func(shadowDir, _ string) ([]hotpathBuildError, error) {
		mainRaw, err := os.ReadFile(filepath.Join(shadowDir, "src", "main.rs"))
		if err != nil {
			t.Fatal(err)
		}
		return []hotpathBuildError{{
			file: "src/main.rs", line: hotpathTestLine(string(mainRaw), "#![allow(warnings)]"),
			message: "fixed code failed", rendered: "error: fixed code failed\nhelp: none",
		}}, nil
	}
	_, err := hotpathBuildReplay(shadow, filepath.Join(shadow, "target"), api, nil, nil, false, nil, noProgress)
	if err == nil || !strings.Contains(err.Error(), "error: fixed code failed") {
		t.Fatalf("fixed-code failure = %v", err)
	}

	calls := 0
	alwaysArmError := func(shadowDir, _ string) ([]hotpathBuildError, error) {
		calls++
		mainRaw, err := os.ReadFile(filepath.Join(shadowDir, "src", "main.rs"))
		if err != nil {
			t.Fatal(err)
		}
		return []hotpathBuildError{{
			file: "src/main.rs", line: hotpathTestLine(string(mainRaw), "port::one("),
			message: "one failed", rendered: "error: one failed",
		}}, nil
	}
	_, err = hotpathBuildReplay(shadow, filepath.Join(shadow, "target"), api, nil, nil, false, nil, alwaysArmError)
	if err == nil || !strings.Contains(err.Error(), "error: one failed") {
		t.Fatalf("arm failure = %v", err)
	}
	if calls != 2 {
		t.Fatalf("build calls after the arm was dropped = %d, want 2 (successful removal, then no progress)", calls)
	}
}

func TestHotpathRunReplayReadsTheReportAndPrefix(t *testing.T) {
	shadow := t.TempDir()
	if err := os.MkdirAll(filepath.Join(shadow, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "replay.sh")
	body := "#!/bin/sh\ncat > \"$HOTPATH_OUTPUT_PATH\" <<'JSON'\n" +
		`{"functions_timing":{"time_elapsed":"1.00 ms","data":[{"name":"rust_anything_hotpath_demo::run","calls":2,"avg":"1µs","percentiles":{"p95":"2µs"},"total":"2µs","percent_total":"100","location":{"file":"src/port.rs","line":3}}]}}` +
		"\nJSON\ncat > \"$2\" <<'JSON'\n" + `{"replayed":2}` + "\nJSON\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	report, err := hotpathRunReplay(shadow, script, "/tmp/cases.jsonl", "/tmp/original", "rust_anything_hotpath_demo")
	if err != nil {
		t.Fatal(err)
	}
	if report.Replay.Replayed != 2 || len(report.Functions) != 1 || report.Functions[0].Name != "run" {
		t.Fatalf("report = %+v", report)
	}
	if _, err := os.Stat(filepath.Join(shadow, "hotpath.json")); err != nil {
		t.Fatalf("replay did not write hotpath.json: %v", err)
	}
}

func TestHotpathReplayPatternUsesRustStringLiterals(t *testing.T) {
	got := hotpathReplayPattern("say \"hi\"", "r#type")
	want := `"say \"hi\"" | "type"`
	if got != want {
		t.Fatalf("pattern = %s, want %s", got, want)
	}
	if got := hotpathReplayPattern("line\nbreak", "line\nbreak"); got != `"line\nbreak"` {
		t.Fatalf("control escape = %s", got)
	}
}
