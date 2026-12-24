package androiddevice

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
  cp "$FAKE_ADB_PULL_SRC" "$3"
  ;;
*) exit 0 ;;
esac
`

func androidDiffFixture(t *testing.T, answer string) (crate, logPath string) {
	t.Helper()
	crate = t.TempDir()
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
	write("work/android-device/diff/driver.jar", "driver")
	write("answers.json", answer)
	logPath = installFakeADB(t, fakeAndroidDiffADB)
	t.Setenv("FAKE_ADB_PULL_SRC", filepath.Join(crate, "answers.json"))
	return crate, logPath
}

func TestDiffRunsPrebuiltAndroidDriverAndMatchesAnswers(t *testing.T) {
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

func TestDiffRequiresDriverAndDeviceJVMUnit(t *testing.T) {
	crate, _ := androidDiffFixture(t, `[]`)
	if err := os.Remove(filepath.Join(crate, "work", "android-device", "diff", "driver.jar")); err != nil {
		t.Fatal(err)
	}
	if _, err := Diff(context.Background(), DiffOptions{CrateDir: crate, Serial: "serial-1"}); err == nil || !strings.Contains(err.Error(), "no Android diff driver") {
		t.Fatalf("missing driver error = %v", err)
	}
	// A non-JVM manifest is refused before any adb command.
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
