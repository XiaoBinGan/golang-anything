package androiddevice

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeAndroidFile(t *testing.T, crate, rel, text string) {
	t.Helper()
	path := filepath.Join(crate, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// androidBuiltDiffFixture builds a real ELF fixture through BuildAndroid, so
// the provenance record is the one the build wrote, then arranges a fake adb
// that returns a matching answer.
func androidBuiltDiffFixture(t *testing.T) (crate, logPath string) {
	t.Helper()
	crate = androidBuildCrate(t)
	writeAndroidFile(t, crate, "golang-anything.json", `{"crate":"example.com/acme/demo-port","unit":"src/Demo.kt","files":["src/Demo.kt"]}`)
	writeAndroidFile(t, crate, "src/Demo.kt", "class Demo\n")
	writeAndroidFile(t, crate, "cases.jsonl", "{\"fn\":\"add\",\"args\":[1,2],\"ok\":3}\n")
	writeAndroidFile(t, crate, "work/android-device/diff/driver.jar", "driver")
	writeAndroidFile(t, crate, "answers.json", `[{"fn":"add","args":[1,2],"ok":3}]`)

	ndk := fakeNDK(t, "ndk", "26", true)
	fakeGoAndroidBuild(t, testAndroidELF(t, androidPageSize))
	if _, err := BuildAndroid(context.Background(), BuildOptions{
		CrateDir: crate, ABIs: []string{"arm64-v8a"}, API: 26, NDK: ndk,
	}); err != nil {
		t.Fatal(err)
	}
	logPath = installFakeADB(t, fakeAndroidDiffADB)
	t.Setenv("FAKE_ADB_PULL_SRC", filepath.Join(crate, "answers.json"))
	return crate, logPath
}

func TestDiffAcceptsFreshlyBuiltLibraryWithRecord(t *testing.T) {
	crate, _ := androidBuiltDiffFixture(t)
	out, err := Diff(context.Background(), DiffOptions{CrateDir: crate, Serial: "serial-1"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Cases != 1 || out.Matched != 1 {
		t.Fatalf("outcome = %+v, want one matching case", out)
	}
}

func TestDiffRefusesContentChangeWithPreservedTimestamp(t *testing.T) {
	crate, logPath := androidBuiltDiffFixture(t)
	source := filepath.Join(crate, "src", "Demo.kt")
	info, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	unchanged := info.ModTime()
	writeAndroidFile(t, crate, "src/Demo.kt", "class Demo { fun add() = 4 }\n")
	if err := os.Chtimes(source, unchanged, unchanged); err != nil {
		t.Fatal(err)
	}
	_, err = Diff(context.Background(), DiffOptions{CrateDir: crate, Serial: "serial-1"})
	if err == nil || !strings.Contains(err.Error(), "built from other contents") {
		t.Fatalf("changed-source error = %v", err)
	}
	if calls := strings.Join(commandLog(t, logPath), "\n"); strings.Contains(calls, "push ") {
		t.Fatalf("library built from other contents was pushed:\n%s", calls)
	}
}

func TestDiffRefusesReplacedLibraryWithNewerTimestamp(t *testing.T) {
	crate, _ := androidBuiltDiffFixture(t)
	lib := filepath.Join(crate, "jniLibs", "arm64-v8a", "libdemo_port.so")
	if err := os.WriteFile(lib, []byte("a different library"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(lib, future, future); err != nil {
		t.Fatal(err)
	}
	_, err := Diff(context.Background(), DiffOptions{CrateDir: crate, Serial: "serial-1"})
	if err == nil || !strings.Contains(err.Error(), "is not the arm64-v8a library the last build made") {
		t.Fatalf("replaced-library error = %v", err)
	}
}

func TestBuildAndroidRefusesSourcesChangedDuringCompile(t *testing.T) {
	crate := androidBuildCrate(t)
	writeAndroidFile(t, crate, "src/Demo.kt", "class Demo\n")
	writeAndroidFile(t, crate, "golang-anything.json", `{"crate":"example.com/acme/demo-port","unit":"src/Demo.kt","files":["src/Demo.kt"]}`)
	ndk := fakeNDK(t, "ndk", "26", true)
	elfPath := fakeGoAndroidBuild(t, testAndroidELF(t, androidPageSize))
	bin := t.TempDir()
	script := `#!/bin/sh
out=""
while [ $# -gt 0 ]; do
  if [ "$1" = "-o" ]; then shift; out="$1"; fi
  shift
done
cp "$FAKE_ANDROID_ELF" "$out"
printf 'class Changed\n' > "$FAKE_ANDROID_CHANGED_SOURCE"
`
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ANDROID_ELF", elfPath)
	t.Setenv("FAKE_ANDROID_CHANGED_SOURCE", filepath.Join(crate, "src", "Demo.kt"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	_, err := BuildAndroid(context.Background(), BuildOptions{
		CrateDir: crate, ABIs: []string{"arm64-v8a"}, API: 26, NDK: ndk,
	})
	if err == nil || !strings.Contains(err.Error(), "changed while building") {
		t.Fatalf("source-change error = %v", err)
	}
	lib := filepath.Join(crate, "jniLibs", "arm64-v8a", "libport.so")
	if _, statErr := os.Stat(lib); !os.IsNotExist(statErr) {
		t.Fatalf("library was installed from sources that changed during the build: %v", statErr)
	}
}
