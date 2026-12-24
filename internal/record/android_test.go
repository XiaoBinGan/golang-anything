package record

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func writeFakeAndroidTools(t *testing.T, calls int) (bin, logPath string) {
	t.Helper()
	bin = t.TempDir()
	logPath = filepath.Join(bin, "adb.log")
	files := map[string]string{
		"javac": `#!/bin/sh
out="."
while [ $# -gt 0 ]; do
  if [ "$1" = "-d" ]; then shift; out="$1"; fi
  shift
done
mkdir -p "$out"
printf 'class Recorder {}\n' > "$out/Recorder.class"
`,
		"jar": `#!/bin/sh
[ "$1" = "cf" ] || exit 2
mkdir -p "$(dirname "$2")"
printf 'jar fixture\n' > "$2"
`,
		"adb": `#!/bin/sh
printf '%s\n' "$*" >> ` + shellQuoteForTest(logPath) + `
if [ "$1" = "-s" ]; then shift 2; fi
case "$1" in
shell)
  shift
  case "$1" in
  mkdir|rm) exit 0 ;;
  getprop) printf 'arm64-v8a\n' ;;
  *)
    i=0
    while [ "$i" -lt ` + intString(calls) + ` ]; do
      printf '{"fn":"twice","args":[0],"ok":0}\n'
      i=$((i+1))
    done
    printf 'RA_EXIT=0\n'
    ;;
  esac
  ;;
push) exit 0 ;;
*) exit 0 ;;
esac
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin, logPath
}

func shellQuoteForTest(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func intString(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}

func TestRunAndroidRecordsThroughDeviceAndInstallsCases(t *testing.T) {
	root := t.TempDir()
	unitPath := filepath.Join(root, "src", "Calc.java")
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unitPath, []byte(`public final class Calc {
    public static int twice(int n) { return n * 2; }
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := analyze.Run(root)
	if err != nil {
		t.Fatal(err)
	}
	var unit analyze.Unit
	for _, candidate := range report.Units {
		if candidate.ID == "src/Calc.java" {
			unit = candidate
		}
	}
	if unit.ID == "" {
		t.Fatalf("Java unit not analyzed: %+v", report.Units)
	}
	// planCalls emits the paired walk plus the bounded cross product.
	const calls = 17
	bin, logPath := writeFakeAndroidTools(t, calls)
	sdk := t.TempDir()
	d8Dir := filepath.Join(sdk, "build-tools", "35.0.0")
	platform := filepath.Join(sdk, "platforms", "android-35")
	if err := os.MkdirAll(d8Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(platform, 0o755); err != nil {
		t.Fatal(err)
	}
	d8 := `#!/bin/sh
out="."
while [ $# -gt 0 ]; do
  if [ "$1" = "--output" ]; then shift; out="$1"; fi
  shift
done
mkdir -p "$out"
printf 'dex\n' > "$out/classes.dex"
`
	if err := os.WriteFile(filepath.Join(d8Dir, "d8"), []byte(d8), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(platform, "android.jar"), []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANDROID_HOME", sdk)
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("ANDROID_NDK_HOME", "")
	t.Setenv("ANDROID_NDK_ROOT", "")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	crate := filepath.Join(root, "crate")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	sum, err := RunAndroid(AndroidOptions{Options: Options{CrateDir: crate, Unit: unit}, Device: "serial-test"})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Cases != calls || sum.Functions != 1 {
		t.Fatalf("summary = %+v, want %d cases for one function", sum, calls)
	}
	written, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(strings.TrimSpace(string(written)), "\n") + 1; got != calls {
		t.Fatalf("cases.jsonl has %d lines, want %d:\n%s", got, calls, written)
	}
	if _, err := os.Stat(filepath.Join(crate, "recorded-from.json")); err != nil {
		t.Fatalf("recorded-from.json missing: %v", err)
	}
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(logged)
	for _, want := range []string{"shell mkdir ", "push ", "Recorder"} {
		if !strings.Contains(text, want) {
			t.Errorf("adb calls lack %q:\n%s", want, text)
		}
	}
}

func TestRunAndroidRefusesNonJVMUnitBeforeDevice(t *testing.T) {
	root := t.TempDir()
	unitPath := filepath.Join(root, "src", "add.ts")
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unitPath, []byte("export function add(a: number, b: number) { return a + b }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := analyze.Run(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Units) == 0 {
		t.Fatal("TypeScript unit not analyzed")
	}
	crate := filepath.Join(root, "crate")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := RunAndroid(AndroidOptions{Options: Options{CrateDir: crate, Unit: report.Units[0]}}); err == nil || !strings.Contains(err.Error(), "JVM crate") {
		t.Fatalf("non-JVM error = %v", err)
	}
}
