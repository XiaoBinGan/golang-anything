package androiddevice

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeAndroidDiffADB = `
if [ "$1" = "-s" ]; then shift 2; fi
case "$1" in
shell)
  shift
  case "$1" in
  mkdir|rm) exit 0 ;;
  getprop) printf '%s\n' "${FAKE_ADB_ABI-arm64-v8a}" ;;
  *) printf '%s\n' "${FAKE_ADB_DRIVER_OUT-RA_EXIT=0}" ;;
  esac
  ;;
push) exit 0 ;;
pull)
  if [ "${FAKE_ADB_PULL_SKIP:-0}" = "1" ]; then exit 0; fi
  cp "$FAKE_ADB_PULL_SRC" "$3"
  ;;
*) exit 0 ;;
esac
`

// installFakeDriverTools provides the host tools the generated driver needs:
// javac produces a class marker, jar packages it, and d8 emits classes.dex.
// No JDK or Android SDK is required on the machine running these tests.
func installFakeDriverTools(t *testing.T) (bin, sdk string) {
	t.Helper()
	sdk = t.TempDir()
	makeSDK(t, sdk, []string{"35.0.0"}, []string{"android-35"})
	bin = t.TempDir()
	writeTool(t, filepath.Join(sdk, "build-tools", "35.0.0"), "d8",
		"#!/bin/sh\nout=\".\"\nwhile [ $# -gt 0 ]; do\n  if [ \"$1\" = \"--output\" ]; then shift; out=\"$1\"; fi\n  shift\ndone\nmkdir -p \"$out\"\nprintf 'dex\\n' > \"$out/classes.dex\"\n")
	writeTool(t, bin, "javac", `#!/bin/sh
out="."
sources=""
while [ $# -gt 0 ]; do
  if [ "$1" = "-d" ]; then shift; out="$1"; continue; fi
  case "$1" in
  -*) ;;
  *) sources="$sources $1" ;;
  esac
  shift
done
[ -n "$out" ] || exit 2
mkdir -p "$out/rustanything"
printf 'class marker\n' > "$out/rustanything/RustAnythingDriver.class"
printf '%s\n' "$sources" > "$out/sources.txt"
`)
	writeTool(t, bin, "jar", `#!/bin/sh
[ "$1" = "cf" ] || exit 2
mkdir -p "$(dirname "$2")"
printf 'jar marker\n' > "$2"
`)
	t.Setenv("ANDROID_HOME", sdk)
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return bin, sdk
}

func androidDiffFixture(t *testing.T, answer string) (crate, logPath string) {
	t.Helper()
	crate = t.TempDir()
	installFakeDriverTools(t)
	write := func(rel, text string) {
		path := filepath.Join(crate, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("golang-anything.json", `{"crate":"example.com/acme/demo-port","unit":"src/Demo.kt","files":["src/Demo.kt"]}`)
	write("cases.jsonl", "{\"fn\":\"add\",\"args\":[1,2],\"ok\":3}\n")
	write("jniLibs/arm64-v8a/libdemo_port.so", "library")
	write("answers.json", answer)
	logPath = installFakeADB(t, fakeAndroidDiffADB)
	t.Setenv("FAKE_ADB_PULL_SRC", filepath.Join(crate, "answers.json"))
	return crate, logPath
}

func TestDiffRunsGeneratedAndroidDriverAndMatchesAnswers(t *testing.T) {
	crate, logPath := androidDiffFixture(t, `[{"fn":"add","args":[1,2],"ok":3}]`)
	out, err := Diff(context.Background(), DiffOptions{CrateDir: crate, Serial: "serial-1"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Cases != 1 || out.Matched != 1 || len(out.Mismatch) != 0 {
		t.Fatalf("outcome = %+v, want one matching case", out)
	}
	joined := strings.Join(commandLog(t, logPath), "\n")
	for _, want := range []string{
		"shell getprop ro.product.cpu.abi",
		"push " + filepath.Join(crate, "work", "android-device", "diff", "driver.jar"),
		"push " + filepath.Join(crate, "jniLibs", "arm64-v8a", "libdemo_port.so"),
		"-Drust-anything.lib.demo_port=",
		"'rustanything.RustAnythingDriver' 'diff'",
		"pull ",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("adb calls lack %q:\n%s", want, joined)
		}
	}
}

func TestDiffReportsADeviceAnswerMismatch(t *testing.T) {
	crate, _ := androidDiffFixture(t, `[{"fn":"add","args":[1,2],"ok":4}]`)
	out, err := Diff(context.Background(), DiffOptions{CrateDir: crate, Serial: "serial-1"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Matched != 0 || len(out.Mismatch) != 1 || out.Mismatch[0].Fn != "add" {
		t.Fatalf("outcome = %+v, want one mismatch for add", out)
	}
}

func TestDiffGeneratesDriverAndRejectsNonJVMUnit(t *testing.T) {
	crate, logPath := androidDiffFixture(t, `[{"fn":"add","args":[1,2],"ok":3}]`)
	out, err := Diff(context.Background(), DiffOptions{CrateDir: crate, Serial: "serial-1"})
	if err != nil || out.Matched != 1 {
		t.Fatalf("generated driver diff = %+v, %v", out, err)
	}
	work := filepath.Join(crate, "work", "android-device", "diff")
	source, err := os.ReadFile(filepath.Join(work, "src", "rustanything", "RustAnythingDriver.java"))
	if err != nil {
		t.Fatalf("generated driver source missing: %v", err)
	}
	nativeSource, nativeErr := os.ReadFile(filepath.Join(work, "src", "rustanything", "RustAnythingNative.java"))
	if nativeErr != nil {
		t.Fatalf("generated native source missing: %v", nativeErr)
	}
	sourceText := string(source) + string(nativeSource)
	for _, want := range []string{"native", "System.load", "rust-anything.lib.", "RustAnythingNative.call"} {
		if !strings.Contains(sourceText, want) {
			t.Errorf("generated driver lacks %q", want)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(work, "driver.jar")); err != nil || string(raw) != "jar marker\n" {
		t.Fatalf("dexed driver.jar = %q, %v", raw, err)
	}
	logged := strings.Join(commandLog(t, logPath), "\n")
	if !strings.Contains(logged, "push "+filepath.Join(work, "driver.jar")) {
		t.Errorf("generated driver.jar was not pushed:\n%s", logged)
	}
	// A non-JVM manifest is refused before any adb or tool command.
	crate2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(crate2, "golang-anything.json"), []byte(`{"crate":"example.com/acme/demo","unit":"src/add.ts"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Diff(context.Background(), DiffOptions{CrateDir: crate2}); err == nil || !strings.Contains(err.Error(), "JVM crate") {
		t.Fatalf("non-JVM error = %v", err)
	}
}

func TestReadDriverAnswersAcceptsJSONLAndWrapper(t *testing.T) {
	dir := t.TempDir()
	jsonl := filepath.Join(dir, "diff.json")
	if err := os.WriteFile(jsonl, []byte("{\"fn\":\"a\",\"args\":[1],\"ok\":2}\n{\"fn\":\"b\",\"args\":[],\"error\":\"bad\"}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	answers, err := readDriverAnswers(jsonl)
	if err != nil || len(answers) != 2 || answers[0].Fn != "a" || answers[1].Err != "bad" {
		t.Fatalf("JSONL answers = %#v, %v", answers, err)
	}
	wrapped := filepath.Join(dir, "wrapped.json")
	if err := os.WriteFile(wrapped, []byte(`{"answers":[{"fn":"a","args":[1],"ok":2}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	answers, err = readDriverAnswers(wrapped)
	if err != nil || len(answers) != 1 || answers[0].Fn != "a" {
		t.Fatalf("wrapped answers = %#v, %v", answers, err)
	}
}

func TestDiffRefusesLibraryOlderThanSources(t *testing.T) {
	crate, logPath := androidDiffFixture(t, `[{"fn":"add","args":[1,2],"ok":3}]`)
	source := filepath.Join(crate, "src", "Demo.kt")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("class Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	sourceTime := now.Add(-time.Hour)
	libTime := now.Add(-2 * time.Hour)
	if err := os.Chtimes(source, sourceTime, sourceTime); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(crate, "jniLibs", "arm64-v8a", "libdemo_port.so")
	if err := os.Chtimes(lib, libTime, libTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(crate, "golang-anything.json"), libTime, libTime); err != nil {
		t.Fatal(err)
	}
	_, err := Diff(context.Background(), DiffOptions{CrateDir: crate, Serial: "serial-1"})
	if err == nil || !strings.Contains(err.Error(), "older than the crate's sources") {
		t.Fatalf("stale library error = %v", err)
	}
	if calls := strings.Join(commandLog(t, logPath), "\n"); strings.Contains(calls, "push ") {
		t.Fatalf("stale library was pushed to the device:\n%s", calls)
	}
}

func TestDiffAcceptsLibraryNewerThanSources(t *testing.T) {
	crate, _ := androidDiffFixture(t, `[{"fn":"add","args":[1,2],"ok":3}]`)
	source := filepath.Join(crate, "src", "Demo.kt")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("class Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := os.Chtimes(source, now.Add(-2*time.Hour), now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(filepath.Join(crate, "golang-anything.json"), now.Add(-2*time.Hour), now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(crate, "jniLibs", "arm64-v8a", "libdemo_port.so")
	if err := os.Chtimes(lib, now, now); err != nil {
		t.Fatal(err)
	}
	out, err := Diff(context.Background(), DiffOptions{CrateDir: crate, Serial: "serial-1"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Cases != 1 || out.Matched != 1 {
		t.Fatalf("outcome = %+v, want one matching case", out)
	}
}

func TestDiffDoesNotReusePreviousResultWhenPullWritesNothing(t *testing.T) {
	crate, _ := androidDiffFixture(t, `[]`)
	work := filepath.Join(crate, "work", "android-device", "diff")
	// A fixed path an earlier build wrote must not answer a run whose own pull
	// wrote no file. WorkDir removes the old result before the attempt.
	stale := `[{"fn":"add","args":[1,2],"ok":3}]`
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "diff.json"), []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ADB_PULL_SKIP", "1")
	_, err := Diff(context.Background(), DiffOptions{CrateDir: crate, Serial: "serial-1"})
	if err == nil {
		t.Fatalf("diff succeeded with no fresh answers; it read a stale result")
	}
	if !strings.Contains(err.Error(), "diff-android-") {
		t.Fatalf("diff error does not name the fresh result path: %v", err)
	}
}

func TestFreshDiffResultNeverReusesAPath(t *testing.T) {
	work := t.TempDir()
	first := freshDiffResult(work)
	second := freshDiffResult(work)
	if first == second {
		t.Fatalf("two runs were given the same result path %s", first)
	}
	if filepath.Base(first) == "diff.json" || filepath.Base(second) == "diff.json" {
		t.Fatalf("fresh result fell back to the legacy fixed name: %s, %s", first, second)
	}
}
