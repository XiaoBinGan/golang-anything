package androiddevice

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type hostJVMFixture struct {
	java    string
	javac   string
	include string
	platInc string
}

// findHostJVM skips when a complete JDK (javac, java and JNI headers) is not
// installed. The real Android paths need a C compiler as well as a JVM.
func findHostJVM(t *testing.T) hostJVMFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the host JVM Android fixture is Unix-only")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java is not installed")
	}
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac is not installed")
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not installed")
	}
	if cc, err := exec.Command(goTool, "env", "CC").Output(); err != nil {
		t.Skipf("cannot ask go for its C compiler: %v", err)
	} else if _, err := exec.LookPath(strings.TrimSpace(string(cc))); err != nil {
		t.Skipf("the host JNI fixture needs a C compiler: %v", err)
	}
	show, err := exec.Command(java, "-XshowSettings:properties", "-version").CombinedOutput()
	if err != nil {
		t.Skipf("cannot inspect the Java runtime: %v", err)
	}
	home := ""
	for _, line := range strings.Split(string(show), "\n") {
		if at := strings.Index(line, "java.home = "); at >= 0 {
			home = strings.TrimSpace(line[at+len("java.home = "):])
		}
	}
	if home == "" {
		t.Skip("the Java runtime did not report java.home")
	}
	include := filepath.Join(home, "include")
	platInc := filepath.Join(include, runtime.GOOS)
	if _, err := os.Stat(filepath.Join(include, "jni.h")); err != nil {
		t.Skipf("JNI headers are not installed under %s", include)
	}
	if info, err := os.Stat(platInc); err != nil || !info.IsDir() {
		t.Skipf("JNI platform headers are not installed under %s", platInc)
	}
	java, _ = filepath.Abs(java)
	javac, _ = filepath.Abs(javac)
	return hostJVMFixture{java: java, javac: javac, include: include, platInc: platInc}
}

// buildHostJNI builds the same c-shared library and generated JNI shim that
// BuildAndroid compiles for a device, but for the host architecture. The Go
// entry point reports a small answer, an answer larger than the shim's initial
// 4 KiB buffer, a non-ASCII answer and an error.
func buildHostJNI(t *testing.T, jvm hostJVMFixture) string {
	t.Helper()
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	write := func(rel, text string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module androidhostjni\n\ngo 1.24\n")
	write("p/main.go", `package main

/*
#include <stdlib.h>
*/
import "C"
import (
	"strings"
	"unsafe"
)

//export go_answer_into
func go_answer_into(name *C.char, nameLen C.int, args *C.char, argsLen C.int, out *C.char, outCap C.int) C.int {
	reply := ""
	switch string(unsafe.Slice((*byte)(unsafe.Pointer(name)), int(nameLen))) {
	case "add":
		reply = "{\"ok\":3}"
	case "echo":
		reply = "{\"ok\":\"" + "héllo 😀 " + strings.Repeat("x", 5000) + "\"}"
	case "bad":
		reply = "{\"error\":\"boom\"}"
	default:
		reply = "{\"error\":\"fixture: unknown function\"}"
	}
	if len(reply) > int(outCap) {
		return -C.int(len(reply))
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(out)), int(outCap)), reply)
	return C.int(len(reply))
}

func main() {}
`)
	shim := filepath.Join(root, "shim.c")
	if err := os.WriteFile(shim, []byte(androidJNIBridgeC), 0o644); err != nil {
		t.Fatal(err)
	}
	overlayRaw, err := json.Marshal(map[string]any{"Replace": map[string]string{
		filepath.Join(root, "p", "golang_anything_android_jni.c"): shim,
	}})
	if err != nil {
		t.Fatal(err)
	}
	overlay := filepath.Join(root, "overlay.json")
	if err := os.WriteFile(overlay, overlayRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	name := "libport.so"
	if runtime.GOOS == "darwin" {
		name = "libport.dylib"
	}
	lib := filepath.Join(root, name)
	build := exec.Command("go", "build", "-buildmode=c-shared", "-overlay="+overlay, "-o", lib, "./p")
	build.Dir = root
	build.Env = append(os.Environ(),
		"CGO_ENABLED=1",
		"CGO_CFLAGS=-I"+jvm.include+" -I"+jvm.platInc,
		"GOWORK=off",
	)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the host JNI library: %v\n%s", err, out)
	}
	return lib
}

// installHostAdbSDK supplies a fake d8/adb and a host app_process. javac, jar
// and java are the real tools, so Diff's generated sources, JNI shim, driver
// JAR and answer comparison run end to end; only dexing and device transport
// are substituted.
func installHostAdbSDK(t *testing.T, jvm hostJVMFixture) {
	t.Helper()
	realJar, err := exec.LookPath("jar")
	if err != nil {
		t.Skip("jar is not installed")
	}
	realJar, _ = filepath.Abs(realJar)
	bin := t.TempDir()
	hostFiles := t.TempDir()
	appProcessBin := t.TempDir()
	write := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Diff looks up javac and jar through PATH. Pin javac to the same JDK
	// that supplies jni.h and runs the driver, even if PATH's javac differs.
	write(bin, "javac", `#!/bin/sh
exec "$REAL_JAVAC" "$@"
`)
	write(bin, "jar", `#!/bin/sh
[ "$1" = cf ] || exec "$REAL_JAR" "$@"
out="$2"; shift 2
if [ "$1" = "-C" ] && [ "$3" = "classes.dex" ]; then
  cp "$2/classes.dex" "$out"
  exit $?
fi
exec "$REAL_JAR" cf "$out" "$@"
`)
	sdk := t.TempDir()
	d8 := filepath.Join(sdk, "build-tools", "35.0.0", "d8")
	if err := os.MkdirAll(filepath.Dir(d8), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d8, []byte(`#!/bin/sh
out="."
input=""
while [ $# -gt 0 ]; do
  case "$1" in
  --output) shift; out="$1" ;;
  --min-api|--lib) shift ;;
  -*) ;;
  *) input="$1" ;;
  esac
  shift
done
[ -n "$input" ] || exit 2
mkdir -p "$out" || exit $?
cp "$input" "$out/classes.dex"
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
	write(appProcessBin, "app_process", `#!/bin/sh
props=""
while [ $# -gt 0 ]; do
  case "$1" in
  -D*) props="$props $1"; shift ;;
  /system/bin) shift; break ;;
  *) shift ;;
  esac
done
class="$1"; shift
exec "$REAL_JAVA" -Dfile.encoding=UTF-8 $props -cp "$CLASSPATH" "$class" "$@"
`)
	write(bin, "adb", `#!/bin/sh
printf '%s\n' "$*" >> "$ADB_LOG"
if [ "$1" = "-s" ]; then shift 2; fi
case "$1" in
push)
  cp "$2" "$FAKE_HOST_FILES/$(basename "$3")" || exit $?
  ;;
pull)
  cp "$FAKE_HOST_FILES/$(basename "$2")" "$3" || exit $?
  ;;
shell)
  shift
  case "$1" in
  mkdir|rm) exit 0 ;;
  getprop) printf 'arm64-v8a\n'; exit 0 ;;
  esac
  script="$1"
  cp="${script#*CLASSPATH=\'}"; cp="${cp%%\'*}"
  script=$(printf '%s' "$script" | sed "s|$(dirname "$cp")|$FAKE_HOST_FILES|g")
  PATH="$FAKE_APP_PROCESS_BIN:$PATH" eval "$script"
  ;;
esac
`)
	t.Setenv("REAL_JAVA", jvm.java)
	t.Setenv("REAL_JAVAC", jvm.javac)
	t.Setenv("REAL_JAR", realJar)
	t.Setenv("FAKE_HOST_FILES", hostFiles)
	t.Setenv("FAKE_APP_PROCESS_BIN", appProcessBin)
	t.Setenv("ANDROID_HOME", sdk)
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ADB_LOG", filepath.Join(bin, "adb.log"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestDiffGeneratedJARAndJNIOnHostJVM(t *testing.T) {
	jvm := findHostJVM(t)
	lib := buildHostJNI(t, jvm)
	installHostAdbSDK(t, jvm)

	crate := t.TempDir()
	write := func(rel, text string) {
		t.Helper()
		path := filepath.Join(crate, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("golang-anything.json", `{"crate":"example.com/acme/demo-port","unit":"src/Demo.java","files":["src/Demo.java"],"lib_name":"demo_port","language":"java","kind":"jni","symbols":["add","echo","bad"],"exports":[{"name":"add"},{"name":"echo"},{"name":"bad"},{"name":"other","blocked":"not ported"}]}`)
	write("src/Demo.java", "public final class Demo {}\n")
	write("cases.jsonl", strings.Join([]string{
		`{"fn":"add","args":[1,2],"ok":3}`,
		`{"fn":"echo","args":["héllo 😀"],"ok":"héllo 😀 ` + strings.Repeat("x", 5000) + `"}`,
		`{"fn":"bad","args":[],"error":"boom"}`,
		`{"fn":"other","args":[],"error":"not ported: other"}`,
	}, "\n")+"\n")
	dest := filepath.Join(crate, "jniLibs", "arm64-v8a", "libdemo_port.so")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	libBytes, err := os.ReadFile(lib)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, libBytes, 0o755); err != nil {
		t.Fatal(err)
	}

	out, err := Diff(context.Background(), DiffOptions{CrateDir: crate, Serial: "serial-host"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Cases != 4 || out.Matched != 4 || len(out.Mismatch) != 0 {
		t.Fatalf("outcome = %+v, want all four recorded calls matched through generated JAR + JNI", out)
	}
	work := filepath.Join(crate, "work", "android-device", "diff")
	jarPath := filepath.Join(work, "driver.jar")
	if info, err := os.Stat(jarPath); err != nil || info.Size() == 0 {
		t.Fatalf("generated driver JAR = %v, %v", info, err)
	}
	// The packaged JAR must actually hold the generated classes, not a marker.
	jarList := exec.Command("jar", "tf", jarPath)
	if raw, err := jarList.CombinedOutput(); err != nil || !strings.Contains(string(raw), "rustanything/RustAnythingDriver.class") {
		t.Fatalf("generated driver JAR is not a JVM JAR: %v\n%s", err, raw)
	}
}
