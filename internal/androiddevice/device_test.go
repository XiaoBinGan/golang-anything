package androiddevice

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeADBScript = `
if [ "$1" = "-s" ]; then shift 2; fi
case "$1" in
devices)
  printf 'List of devices attached\n'
  printf '%s\n' "$FAKE_ADB_DEVICES"
  ;;
shell)
  shift
  case "$1" in
  mkdir)
    printf '%s' "${FAKE_ADB_MKDIR_ERR-}" >&2
    exit "${FAKE_ADB_MKDIR_EXIT-0}"
    ;;
  getprop)
    printf '%s\n' "${FAKE_ADB_ABI-arm64-v8a}"
    ;;
  rm)
    printf '%s' "${FAKE_ADB_RM_ERR-}" >&2
    exit "${FAKE_ADB_RM_EXIT-0}"
    ;;
  *)
    printf '%s\n' "${FAKE_ADB_DRIVER_OUT-RA_EXIT=0}"
    ;;
  esac
  ;;
push)
  printf '%s' "${FAKE_ADB_PUSH_ERR-}" >&2
  exit "${FAKE_ADB_PUSH_EXIT-0}"
  ;;
pull)
  if [ -n "${FAKE_ADB_PULL_SRC-}" ]; then
    cp "$FAKE_ADB_PULL_SRC" "$3"
  fi
  printf '%s' "${FAKE_ADB_PULL_ERR-}" >&2
  exit "${FAKE_ADB_PULL_EXIT-0}"
  ;;
*)
  exit 0
  ;;
esac
`

// installFakeADB puts an executable named adb first on PATH. Its body sees the
// arguments after the optional -s serial, and every call is logged with "$*".
func installFakeADB(t *testing.T, body string) (logPath string) {
	t.Helper()
	dir := t.TempDir()
	logPath = filepath.Join(dir, "adb.log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + shellQuote(logPath) + "\n" + body
	if err := os.WriteFile(filepath.Join(dir, "adb"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ANDROID_SERIAL", "")
	return logPath
}

func commandLog(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func TestExplicitSerialDoesNotNeedADB(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ANDROID_SERIAL", "from-environment")
	got, err := Select(context.Background(), "emulator-5554")
	if err != nil || got != "emulator-5554" {
		t.Fatalf("Select explicit = %q, %v", got, err)
	}
}

func TestSerialFallsBackToEnvironment(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("ANDROID_SERIAL", "  serial-with-spaces  ")
	got, err := Select(context.Background(), "")
	if err != nil || got != "  serial-with-spaces  " {
		t.Fatalf("Select environment = %q, %v", got, err)
	}
}

func TestSelectUsesTheOnlyDeviceAndRejectsOtherCounts(t *testing.T) {
	logPath := installFakeADB(t, fakeADBScript)
	tests := []struct {
		name    string
		devices string
		want    string
		wantErr []string
	}{
		{name: "one", devices: "emulator-5554\tdevice", want: "emulator-5554"},
		{name: "none", devices: "", wantErr: []string{"no connected Android device", "--device <serial>"}},
		{name: "offline is not connected", devices: "emulator-5554\toffline", wantErr: []string{"no connected Android device"}},
		{name: "many", devices: "emulator-5554\tdevice\nemulator-5556\tdevice", wantErr: []string{"2 Android devices connected", "emulator-5554, emulator-5556", "--device <serial>"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("FAKE_ADB_DEVICES", test.devices)
			got, err := Select(context.Background(), "")
			if test.want != "" && (err != nil || got != test.want) {
				t.Fatalf("Select = %q, %v; want %q", got, err, test.want)
			}
			if len(test.wantErr) == 0 {
				return
			}
			if err == nil {
				t.Fatalf("Select succeeded with %q", got)
			}
			for _, part := range test.wantErr {
				if !strings.Contains(err.Error(), part) {
					t.Fatalf("error = %q, want %q", err, part)
				}
			}
		})
	}
	if got := commandLog(t, logPath); len(got) != len(tests) {
		t.Fatalf("adb calls = %#v, want %d", got, len(tests))
	}
}

func TestSelectReportsADBListFailure(t *testing.T) {
	installFakeADB(t, "#!/bin/sh\necho 'adb server died' >&2\nexit 1\n")
	got, err := Select(context.Background(), "")
	if got != "" || err == nil || !strings.Contains(err.Error(), "adb device list failed: adb server died") {
		t.Fatalf("Select = %q, %v", got, err)
	}
}

func TestSelectSaysWhenADBIsMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	got, err := Select(context.Background(), "")
	if got != "" || err == nil || !strings.Contains(err.Error(), "is adb on PATH?") {
		t.Fatalf("Select = %q, %v", got, err)
	}
}

func TestTwoRunsGetTwoScratchFolders(t *testing.T) {
	a, b := ScratchDir(), ScratchDir()
	if a == b {
		t.Fatalf("ScratchDir returned %q twice", a)
	}
	for _, dir := range []string{a, b} {
		if !strings.HasPrefix(dir, "/data/local/tmp/rust-anything-") {
			t.Fatalf("scratch dir = %q", dir)
		}
	}
}

func TestConnectMovesFilesReadsABIAndCleansUp(t *testing.T) {
	logPath := installFakeADB(t, fakeADBScript)
	d, err := Connect(context.Background(), "serial-1")
	if err != nil {
		t.Fatal(err)
	}
	if d.Serial != "serial-1" || !strings.HasPrefix(d.Dir, "/data/local/tmp/rust-anything-") {
		t.Fatalf("device = %#v", d)
	}
	remote, err := d.Push(context.Background(), "/tmp/a file.jar", "driver.jar")
	if err != nil || remote != d.Dir+"/driver.jar" {
		t.Fatalf("Push = %q, %v", remote, err)
	}
	source := filepath.Join(t.TempDir(), "progress")
	if err := os.WriteFile(source, []byte("0\n1 invalid\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ADB_PULL_SRC", source)
	local := filepath.Join(t.TempDir(), "pulled")
	if err := d.Pull(context.Background(), d.Dir+"/progress", local); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(local); err != nil || string(raw) != "0\n1 invalid\n" {
		t.Fatalf("pulled = %q, %v", raw, err)
	}
	abi, err := d.ABI(context.Background())
	if err != nil || abi != "arm64-v8a" {
		t.Fatalf("ABI = %q, %v", abi, err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}

	calls := commandLog(t, logPath)
	want := []string{
		"-s serial-1 shell mkdir " + d.Dir,
		"-s serial-1 push /tmp/a file.jar " + d.Dir + "/driver.jar",
		"-s serial-1 pull " + d.Dir + "/progress " + local,
		"-s serial-1 shell getprop ro.product.cpu.abi",
		"-s serial-1 shell rm -rf " + d.Dir,
	}
	if len(calls) != len(want) {
		t.Fatalf("adb calls = %#v, want %#v", calls, want)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("adb call %d = %q, want %q", i, calls[i], want[i])
		}
	}
}

func TestConnectReportsMkdirFailure(t *testing.T) {
	logPath := installFakeADB(t, fakeADBScript)
	t.Setenv("FAKE_ADB_MKDIR_EXIT", "1")
	t.Setenv("FAKE_ADB_MKDIR_ERR", "permission denied")
	d, err := Connect(context.Background(), "serial-1")
	if d != nil || err == nil || !strings.Contains(err.Error(), "adb device scratch directory failed: permission denied") {
		t.Fatalf("Connect = %#v, %v", d, err)
	}
	if calls := commandLog(t, logPath); len(calls) != 1 {
		t.Fatalf("Connect made calls %#v after mkdir failed", calls)
	}
}

func TestCloseReturnsAndCachesCleanupFailure(t *testing.T) {
	logPath := installFakeADB(t, fakeADBScript)
	d := &Device{Serial: "serial-1", Dir: "/data/local/tmp/scratch"}
	t.Setenv("FAKE_ADB_RM_EXIT", "1")
	t.Setenv("FAKE_ADB_RM_ERR", "rm failed")
	first := d.Close()
	second := d.Close()
	if first == nil || second == nil || first.Error() != second.Error() {
		t.Fatalf("Close = %v, then %v", first, second)
	}
	if !strings.Contains(first.Error(), "device cleanup failed: rm failed") {
		t.Fatalf("Close error = %q", first)
	}
	if calls := commandLog(t, logPath); len(calls) != 1 {
		t.Fatalf("Close ran cleanup %d times", len(calls))
	}
}

func TestABIRejectsAnEmptyAnswer(t *testing.T) {
	installFakeADB(t, fakeADBScript)
	t.Setenv("FAKE_ADB_ABI", "  ")
	d := &Device{Serial: "serial-1", Dir: "/data/local/tmp/scratch"}
	abi, err := d.ABI(context.Background())
	if abi != "" || err == nil || !strings.Contains(err.Error(), "did not report ro.product.cpu.abi") {
		t.Fatalf("ABI = %q, %v", abi, err)
	}
}

func TestPullIfWrittenDistinguishesAbsentFromCancelled(t *testing.T) {
	logPath := installFakeADB(t, fakeADBScript)
	d := &Device{Serial: "serial-1", Dir: "/data/local/tmp/scratch"}
	local := filepath.Join(t.TempDir(), "progress")
	source := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(source, []byte("0\n1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("FAKE_ADB_PULL_SRC", source)
	text, present, err := d.PullIfWritten(context.Background(), d.Dir+"/progress", local)
	if err != nil || !present || text != "0\n1\n" {
		t.Fatalf("PullIfWritten present = %q, %v, %v", text, present, err)
	}

	t.Setenv("FAKE_ADB_PULL_SRC", "")
	t.Setenv("FAKE_ADB_PULL_EXIT", "1")
	t.Setenv("FAKE_ADB_PULL_ERR", "remote No such file")
	text, present, err = d.PullIfWritten(context.Background(), d.Dir+"/progress", filepath.Join(t.TempDir(), "absent"))
	if err != nil || present || text != "" {
		t.Fatalf("PullIfWritten absent = %q, %v, %v", text, present, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, present, err = d.PullIfWritten(ctx, d.Dir+"/progress", filepath.Join(t.TempDir(), "cancelled"))
	if present || err == nil || !strings.Contains(err.Error(), "Android recording was cancelled") {
		t.Fatalf("PullIfWritten cancelled = %v, %v", present, err)
	}
	// The cancelled call is stopped before adb runs; the present and absent calls
	// are the two that must have reached the fake.
	if got := len(commandLog(t, logPath)); got != 2 {
		t.Fatalf("PullIfWritten made %d adb calls, want 2", got)
	}
}

func TestDriverQuotesShellArgumentsAndReadsExitCode(t *testing.T) {
	logPath := installFakeADB(t, fakeADBScript)
	t.Setenv("FAKE_ADB_DRIVER_OUT", "driver output\nRA_EXIT=0")
	d := &Device{Serial: "serial-1", Dir: "/data/local/tmp/scratch"}
	err := d.Driver(context.Background(), "/data/driver's.jar",
		[]Property{{Key: "rust-anything.lib.sample", Value: "a=b"}},
		"record",
		[]string{"/data/cases.jsonl", "arg'; touch /tmp/pwned"},
		"/data/progress")
	if err != nil {
		t.Fatal(err)
	}
	calls := commandLog(t, logPath)
	if len(calls) != 1 {
		t.Fatalf("adb calls = %#v", calls)
	}
	for _, part := range []string{
		"CLASSPATH='/data/driver'\\''s.jar'",
		"RUST_ANYTHING_PROGRESS='/data/progress'",
		"'-Drust-anything.lib.sample=a=b'",
		"app_process -Dfile.encoding=UTF-8",
		"'/system/bin' 'rustanything.RustAnythingDriver' 'record'",
		"'/data/cases.jsonl' 'arg'\\''; touch /tmp/pwned'",
		"2>&1; echo RA_EXIT=$?",
	} {
		if !strings.Contains(calls[0], part) {
			t.Fatalf("driver script %q lacks %q", calls[0], part)
		}
	}
	if strings.Contains(calls[0], "RUST_ANYTHING_PROGRESS='/data/progress' /system") {
		t.Fatalf("env assignment did not precede app_process: %q", calls[0])
	}
}

func TestDriverReportsNonZeroAndMissingExitCodes(t *testing.T) {
	installFakeADB(t, fakeADBScript)
	d := &Device{Serial: "serial-1", Dir: "/data/local/tmp/scratch"}
	for _, test := range []struct {
		name string
		out  string
		want []string
	}{
		{name: "nonzero", out: "java.lang.IllegalStateException: boom\nRA_EXIT=2", want: []string{"exit 2", "boom"}},
		{name: "missing", out: "no exit marker", want: []string{"exit missing", "no exit marker"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("FAKE_ADB_DRIVER_OUT", test.out)
			err := d.Driver(context.Background(), "/data/driver.jar", nil, "diff", []string{"case"}, "")
			if err == nil {
				t.Fatal("Driver succeeded")
			}
			for _, part := range test.want {
				if !strings.Contains(err.Error(), part) {
					t.Fatalf("error = %q, want %q", err, part)
				}
			}
		})
	}
}

func TestRunADBRespectsAShorterCallerDeadline(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nwhile :; do :; done\n"
	if err := os.WriteFile(filepath.Join(dir, "adb"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err := runADB(ctx, "", []string{"devices"}, "device list", time.Hour)
	if err == nil {
		t.Fatal("runADB succeeded after its caller's deadline")
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("runADB ignored the caller's deadline and took %s", elapsed)
	}
}
