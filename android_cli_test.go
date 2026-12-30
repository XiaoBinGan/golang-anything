package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const cliFakeADB = `#!/bin/sh
printf '%s\n' "$*" >> "$ADB_LOG"
if [ "$1" = "-s" ]; then shift 2; fi
case "$1" in
shell)
  shift
  case "$1" in
  mkdir|rm) exit 0 ;;
  getprop) printf 'arm64-v8a\n' ;;
  *) printf 'RA_EXIT=0\n' ;;
  esac
  ;;
push) exit 0 ;;
pull) cp "$FAKE_ADB_PULL_SRC" "$3" ;;
*) exit 0 ;;
esac
`

func TestDiffAndroidCLIRunsDeviceDriver(t *testing.T) {
	crate := t.TempDir()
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
	write("jni-driver.jar", "driver")
	write("answers.json", `[{"fn":"add","args":[1,2],"ok":3}]`)
	bin := t.TempDir()
	logPath := filepath.Join(bin, "adb.log")
	if err := os.WriteFile(filepath.Join(bin, "adb"), []byte(cliFakeADB), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ADB_LOG", logPath)
	t.Setenv("FAKE_ADB_PULL_SRC", filepath.Join(crate, "answers.json"))
	t.Setenv("ANDROID_SERIAL", "")

	out, errOut := runWith(t, "diff", "--profile", "android", "--device", "serial-cli", "--android-driver", filepath.Join(crate, "jni-driver.jar"), crate)
	if !strings.Contains(out, "1/1 recorded cases match.") {
		t.Fatalf("diff output = %q, stderr = %q", out, errOut)
	}
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"push ", "libdemo_port.so", "RustAnythingDriver", "getprop ro.product.cpu.abi"} {
		if !strings.Contains(string(logged), want) {
			t.Errorf("adb calls lack %q:\n%s", want, logged)
		}
	}
}

func TestAndroidCLIRejectsGateAndHostOnlyFlags(t *testing.T) {
	if err := runDiff([]string{"gate", "--profile", "android"}, true); err == nil || !strings.Contains(err.Error(), "gate") {
		t.Fatalf("gate --profile android error = %v", err)
	}
	if err := runDiff([]string{"--profile", "bogus"}, false); err == nil || !strings.Contains(err.Error(), "unknown --profile") {
		t.Fatalf("diff bad profile error = %v", err)
	}
	if err := runRecord([]string{"--profile", "bogus"}); err == nil || !strings.Contains(err.Error(), "unknown --profile") {
		t.Fatalf("record bad profile error = %v", err)
	}
	if err := runRecord([]string{"--device", "serial"}); err == nil || !strings.Contains(err.Error(), "--device needs --profile android") {
		t.Fatalf("record host --device error = %v", err)
	}
}

func TestBuildAndroidCLIValidatesAPIAndPortlibBeforeHostBuild(t *testing.T) {
	crate := t.TempDir()
	if err := runBuild([]string{"--profile", "android", "--api", "21", crate}); err == nil || !strings.Contains(err.Error(), "API 26") {
		t.Fatalf("low API error = %v", err)
	}
	if err := runBuild([]string{"--profile", "android", crate}); err == nil || !strings.Contains(err.Error(), "cmd/portlib") {
		t.Fatalf("missing portlib error = %v", err)
	}
	if err := runBuild([]string{"--api", "26", crate}); err == nil || !strings.Contains(err.Error(), "need --profile android") {
		t.Fatalf("host Android flag error = %v", err)
	}
	if err := runBuild([]string{"--profile", "bogus", crate}); err == nil || !strings.Contains(err.Error(), "unknown --profile") {
		t.Fatalf("bad profile error = %v", err)
	}
}

func TestDiffAndroidCLIGeneratesJNIDriverWithoutAnOverride(t *testing.T) {
	crate := t.TempDir()
	write := func(rel, text string) {
		path := filepath.Join(crate, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("golang-anything.json", `{"crate":"example.com/acme/demo-port","unit":"src/Demo.java","language":"java","kind":"jni","symbols":["add"],"exports":[{"name":"add"}]}`)
	write("cases.jsonl", "{\"fn\":\"add\",\"args\":[1,2],\"ok\":3}\n")
	write("jniLibs/arm64-v8a/libdemo_port.so", "library")
	write("answers.json", `[{"fn":"add","args":[1,2],"ok":3}]`)

	sdk := t.TempDir()
	d8 := filepath.Join(sdk, "build-tools", "35.0.0", "d8")
	if err := os.MkdirAll(filepath.Dir(d8), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d8, []byte(`#!/bin/sh
out=.
while [ $# -gt 0 ]; do
  if [ "$1" = "--output" ]; then shift; out="$1"; fi
  shift
done
mkdir -p "$out"
printf 'dex\n' > "$out/classes.dex"
`), 0o755); err != nil {
		t.Fatal(err)
	}
	platform := filepath.Join(sdk, "platforms", "android-35")
	if err := os.MkdirAll(platform, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(platform, "android.jar"), []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "adb"), []byte(cliFakeADB), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "javac"), []byte(`#!/bin/sh
out=.
while [ $# -gt 0 ]; do
  if [ "$1" = "-d" ]; then shift; out="$1"; fi
  shift
done
mkdir -p "$out/rustanything"
printf 'class\n' > "$out/rustanything/RustAnythingDriver.class"
`), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "jar"), []byte(`#!/bin/sh
[ "$1" = cf ] || exit 2
mkdir -p "$(dirname "$2")"
printf 'jar\n' > "$2"
`), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ANDROID_HOME", sdk)
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ADB_LOG", filepath.Join(bin, "adb.log"))
	t.Setenv("FAKE_ADB_PULL_SRC", filepath.Join(crate, "answers.json"))
	t.Setenv("ANDROID_SERIAL", "")

	if err := runDiff([]string{"--profile", "android", "--device", "serial-gen", crate}, false); err != nil {
		t.Fatalf("diff with a generated driver: %v", err)
	}
	source, err := os.ReadFile(filepath.Join(crate, "work", "android-device", "diff", "src", "rustanything", "RustAnythingDriver.java"))
	if err != nil {
		t.Fatalf("CLI did not generate the JNI driver: %v", err)
	}
	for _, want := range []string{`LIB_NAME = "demo_port"`, `"add"`, "RustAnythingNative.call"} {
		if !strings.Contains(string(source), want) {
			t.Errorf("generated CLI driver lacks %q", want)
		}
	}
	logged, err := os.ReadFile(filepath.Join(bin, "adb.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"push ", filepath.Join(crate, "work", "android-device", "diff", "driver.jar"), "-Drust-anything.lib.demo_port=", "'rustanything.RustAnythingDriver' 'diff'"} {
		if !strings.Contains(string(logged), want) {
			t.Errorf("adb calls lack %q:\n%s", want, logged)
		}
	}
}
