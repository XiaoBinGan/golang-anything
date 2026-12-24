package androiddevice

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fakeAndroidRecordADB = `
if [ "$1" = "-s" ]; then shift 2; fi
case "$1" in
shell)
  shift
  case "$1" in
  mkdir|rm) exit 0 ;;
  *) printf 'RA_EXIT=0\n' ;;
  esac
  ;;
push) exit 0 ;;
pull)
  case "$2" in
  */progress) cp "$FAKE_ADB_PROGRESS_SRC" "$3" ;;
  *) cp "$FAKE_ADB_OUT_SRC" "$3" ;;
  esac
  ;;
*) exit 0 ;;
esac
`

func TestRunRecordPushesInputsAndInstallsDeviceOutput(t *testing.T) {
	crate := t.TempDir()
	fixture := t.TempDir()
	driver := filepath.Join(fixture, "driver.jar")
	targets := filepath.Join(fixture, "targets.json")
	inputs := filepath.Join(fixture, "cases.json")
	outSrc := filepath.Join(fixture, "out.jsonl")
	progressSrc := filepath.Join(fixture, "progress")
	for path, text := range map[string]string{
		driver:      "driver",
		targets:     `{"add":"Calc"}`,
		inputs:      `[{"fn":"add","args":[1,2]},{"fn":"add","args":[2,3]}]`,
		outSrc:      "{\"fn\":\"add\",\"args\":[1,2],\"ok\":3}\n{\"fn\":\"add\",\"args\":[2,3],\"ok\":5}\n",
		progressSrc: "0\n1\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	logPath := installFakeADB(t, fakeAndroidRecordADB)
	t.Setenv("FAKE_ADB_OUT_SRC", outSrc)
	t.Setenv("FAKE_ADB_PROGRESS_SRC", progressSrc)
	result, err := RunRecord(context.Background(), RecordOptions{
		CrateDir: crate, Serial: "serial-1", DriverJar: driver, TargetsPath: targets, CasesPath: inputs,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Dropped) != 0 {
		t.Fatalf("dropped = %#v, want none", result.Dropped)
	}
	written, err := os.ReadFile(result.Destination)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(strings.TrimSpace(string(written)), "\n") + 1; got != 2 {
		t.Fatalf("installed %d cases, want 2:\n%s", got, written)
	}
	joined := strings.Join(commandLog(t, logPath), "\n")
	for _, want := range []string{"push " + driver, "push " + targets, "push " + inputs, "'rustanything.RustAnythingDriver' 'record'", "pull "} {
		if !strings.Contains(joined, want) {
			t.Errorf("adb calls lack %q:\n%s", want, joined)
		}
	}
}
