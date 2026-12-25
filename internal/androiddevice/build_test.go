package androiddevice

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fakeNDK(t *testing.T, name, api string, complete bool) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "source.properties"), []byte("Pkg.Desc=Android NDK\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !complete {
		return root
	}
	bin := filepath.Join(root, "toolchains", "llvm", "prebuilt", ndkHostTag(), "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	prefixes := []string{"aarch64-linux-android", "armv7a-linux-androideabi", "x86_64-linux-android", "i686-linux-android"}
	for _, prefix := range prefixes {
		names := []string{prefix + api + "-clang"}
		if runtime.GOOS == "windows" {
			names = []string{prefix + api + "-clang.exe", "clang.exe"}
		}
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

// testAndroidELF returns a minimal little-endian ELF64 shared object with one
// LOAD segment. It is all the Android build verifier reads: the program header
// with its alignment and, for the positive test, a real ELF header.
func testAndroidELF(t *testing.T, align uint64) []byte {
	t.Helper()
	const (
		headerSize  = 64
		programSize = 56
	)
	buf := make([]byte, headerSize+programSize)
	copy(buf[:4], "\x7fELF")
	buf[4] = byte(elf.ELFCLASS64)
	buf[5] = byte(elf.ELFDATA2LSB)
	buf[6] = byte(elf.EV_CURRENT)
	order := binary.LittleEndian
	order.PutUint16(buf[16:], uint16(elf.ET_DYN))
	order.PutUint16(buf[18:], uint16(elf.EM_AARCH64))
	order.PutUint32(buf[20:], uint32(elf.EV_CURRENT))
	order.PutUint64(buf[32:], headerSize)
	order.PutUint16(buf[52:], headerSize)
	order.PutUint16(buf[54:], programSize)
	order.PutUint16(buf[56:], 1)
	ph := buf[headerSize:]
	order.PutUint32(ph[0:], uint32(elf.PT_LOAD))
	order.PutUint32(ph[4:], uint32(elf.PF_R|elf.PF_X))
	order.PutUint64(ph[16:], 0)
	order.PutUint64(ph[32:], uint64(len(buf)))
	order.PutUint64(ph[40:], uint64(len(buf)))
	order.PutUint64(ph[48:], align)
	return buf
}

// fakeGoAndroidBuild writes a shell script standing in for the cross compiler.
// It records GOARCH in a side file and copies the ELF chosen by the test into
// the -o path.
func fakeGoAndroidBuild(t *testing.T, content []byte) string {
	t.Helper()
	bin := t.TempDir()
	elfPath := filepath.Join(t.TempDir(), "fixture.so")
	if err := os.WriteFile(elfPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
out=""
[ -n "$FAKE_ANDROID_GO_LOG" ] && printf '%s\n' "$*" >> "$FAKE_ANDROID_GO_LOG"
while [ $# -gt 0 ]; do
  if [ "$1" = "-o" ]; then shift; out="$1"; fi
  shift
done
[ -n "$out" ] || exit 9
cp "$FAKE_ANDROID_ELF" "$out"
`
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_ANDROID_ELF", elfPath)
	t.Setenv("GOROOT", "")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return elfPath
}

func androidBuildCrate(t *testing.T) string {
	t.Helper()
	crate := t.TempDir()
	if err := os.MkdirAll(filepath.Join(crate, "cmd", "portlib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "cmd", "portlib", "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return crate
}

func TestNDKRootPrefersNewestCompleteNDK(t *testing.T) {
	sdk := t.TempDir()
	for _, version := range []string{"25.1.1", "30.0.2", "99.0.0"} {
		root := filepath.Join(sdk, "ndk", version)
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "source.properties"), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
		if version != "99.0.0" {
			if err := os.MkdirAll(filepath.Join(root, "toolchains", "llvm", "prebuilt", ndkHostTag(), "bin"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	// The newest directory is an interrupted install: it has source.properties but no toolchain.
	t.Setenv("ANDROID_NDK_HOME", "")
	t.Setenv("ANDROID_NDK_ROOT", "")
	t.Setenv("ANDROID_HOME", sdk)
	t.Setenv("ANDROID_SDK_ROOT", "")
	got, err := NDKRoot("")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(got) != "30.0.2" {
		t.Fatalf("NDKRoot = %s, want the newest complete NDK 30.0.2", got)
	}
}

func TestNDKRootRejectsIncompleteExplicitNDK(t *testing.T) {
	root := fakeNDK(t, "bad", "26", false)
	if _, err := NDKRoot(root); err == nil || !strings.Contains(err.Error(), "is not a usable Android NDK") {
		t.Fatalf("NDKRoot incomplete error = %v", err)
	}
}

func TestBuildEnvMapsEveryABIToNDKClang(t *testing.T) {
	ndk := fakeNDK(t, "ndk", "26", true)
	tests := []struct {
		abi    ABI
		goarch string
		goarm  string
	}{
		{Arm64, "arm64", ""},
		{Armv7, "arm", "7"},
		{X86_64, "amd64", ""},
		{X86, "386", ""},
	}
	for _, test := range tests {
		env, err := BuildEnv(ndk, 26, test.abi)
		if err != nil {
			t.Fatalf("BuildEnv(%s): %v", test.abi, err)
		}
		joined := strings.Join(env, "\n")
		for _, want := range []string{"CGO_ENABLED=1", "GOOS=android", "GOARCH=" + test.goarch, "CGO_LDFLAGS=" + pageAlignmentFlags, "GOWORK=off"} {
			if !strings.Contains(joined, want) {
				t.Errorf("BuildEnv(%s) lacks %q:\n%s", test.abi, want, joined)
			}
		}
		if test.goarm != "" && !strings.Contains(joined, "GOARM="+test.goarm) {
			t.Errorf("BuildEnv(%s) lacks GOARM=%s", test.abi, test.goarm)
		}
	}
	env, err := BuildEnv(ndk, 26, Arm64)
	if err != nil {
		t.Fatal(err)
	}
	wantCC := "CC=" + filepath.Join(ndk, "toolchains", "llvm", "prebuilt", ndkHostTag(), "bin", "aarch64-linux-android26-clang")
	if !strings.Contains(strings.Join(env, "\n"), wantCC) {
		t.Fatalf("BuildEnv lacks %q: %v", wantCC, env)
	}
}

func TestBuildAndroidRunsGoForEachABIAndInstallsLibraries(t *testing.T) {
	ndk := fakeNDK(t, "ndk", "26", true)
	crate := androidBuildCrate(t)
	want := testAndroidELF(t, androidPageSize)
	elfPath := fakeGoAndroidBuild(t, want)
	out := filepath.Join(t.TempDir(), "jni")
	report, err := BuildAndroid(context.Background(), BuildOptions{
		CrateDir: crate, ABIs: []string{"arm64-v8a", "x86_64", "arm64-v8a"}, API: 26, NDK: ndk, Out: out,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Libraries) != 2 {
		t.Fatalf("libraries = %#v, want two distinct ABIs", report.Libraries)
	}
	for _, library := range report.Libraries {
		raw, err := os.ReadFile(library.Path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(raw, want) {
			t.Fatalf("%s does not hold the compiler output %s", library.Path, elfPath)
		}
		if err := checkPageSize(ABI(library.ABI), library.Path); err != nil {
			t.Fatalf("installed %s: %v", library.ABI, err)
		}
	}
}

func TestBuildAndroidRefusesMisaligned64BitLibraryAndKeepsPrevious(t *testing.T) {
	ndk := fakeNDK(t, "ndk", "26", true)
	crate := androidBuildCrate(t)
	fakeGoAndroidBuild(t, testAndroidELF(t, androidPageSize/4))
	out := t.TempDir()
	dest := filepath.Join(out, "arm64-v8a", "libport.so")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("previous library"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := BuildAndroid(context.Background(), BuildOptions{
		CrateDir: crate, ABIs: []string{"arm64-v8a"}, API: 26, NDK: ndk, Out: out,
	})
	if err == nil || !strings.Contains(err.Error(), "not 16 KB aligned") {
		t.Fatalf("misaligned build error = %v", err)
	}
	kept, readErr := os.ReadFile(dest)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(kept) != "previous library" {
		t.Fatalf("failed build replaced the installed library with %q", kept)
	}
}

func TestCheckPageSizeIgnores32BitABIButRejectsNonELF64(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.so")
	if err := os.WriteFile(bad, []byte("not an ELF"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPageSize(Armv7, bad); err != nil {
		t.Fatalf("32-bit ABI should not require 16 KB alignment: %v", err)
	}
	if err := checkPageSize(Arm64, bad); err == nil {
		t.Fatalf("non-ELF 64-bit output = nil")
	}
	good := filepath.Join(dir, "good.so")
	if err := os.WriteFile(good, testAndroidELF(t, androidPageSize), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkPageSize(X86_64, good); err != nil {
		t.Fatalf("aligned ELF = %v", err)
	}
}

func TestBuildAndroidRefusesLowAPIAndMissingPortlib(t *testing.T) {
	crate := t.TempDir()
	if _, err := BuildAndroid(context.Background(), BuildOptions{CrateDir: crate, API: 21}); err == nil || !strings.Contains(err.Error(), "API 26") {
		t.Fatalf("low API error = %v", err)
	}
	if _, err := BuildAndroid(context.Background(), BuildOptions{CrateDir: crate, API: 26}); err == nil || !strings.Contains(err.Error(), "cmd/portlib") {
		t.Fatalf("missing portlib error = %v", err)
	}
}

func TestBuildAndroidUsesManifestLibraryName(t *testing.T) {
	ndk := fakeNDK(t, "ndk", "26", true)
	crate := androidBuildCrate(t)
	manifest := `{"crate":"example.com/acme/demo-port","unit":"src/Demo.kt","files":["src/Demo.kt"],"lib_name":"demo_port"}`
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeGoAndroidBuild(t, testAndroidELF(t, androidPageSize))
	out := t.TempDir()
	report, err := BuildAndroid(context.Background(), BuildOptions{
		CrateDir: crate, ABIs: []string{"arm64-v8a"}, API: 26, NDK: ndk, Out: out,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(out, "arm64-v8a", "libdemo_port.so")
	if len(report.Libraries) != 1 || report.Libraries[0].Path != want {
		t.Fatalf("libraries = %#v, want %s", report.Libraries, want)
	}
	if _, err := os.Stat(filepath.Join(out, "arm64-v8a", "libport.so")); !os.IsNotExist(err) {
		t.Fatalf("generic libport.so was installed beside the manifest-named library: %v", err)
	}
}

func TestBuildAndroidRejectsInvalidManifestLibraryName(t *testing.T) {
	ndk := fakeNDK(t, "ndk", "26", true)
	crate := androidBuildCrate(t)
	manifest := `{"crate":"example.com/acme/demo-port","unit":"src/Demo.kt","files":["src/Demo.kt"],"lib_name":"bad-name"}`
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeGoAndroidBuild(t, testAndroidELF(t, androidPageSize))
	_, err := BuildAndroid(context.Background(), BuildOptions{
		CrateDir: crate, ABIs: []string{"arm64-v8a"}, API: 26, NDK: ndk, Out: t.TempDir(),
	})
	if err == nil || !strings.Contains(err.Error(), "invalid library name") {
		t.Fatalf("invalid lib_name error = %v", err)
	}
}

func TestBuildAndroidPassesTheGeneratedJNIOverlayToGo(t *testing.T) {
	ndk := fakeNDK(t, "ndk", "26", true)
	crate := androidBuildCrate(t)
	fakeGoAndroidBuild(t, testAndroidELF(t, androidPageSize))
	logPath := filepath.Join(t.TempDir(), "go.log")
	t.Setenv("FAKE_ANDROID_GO_LOG", logPath)
	if _, err := BuildAndroid(context.Background(), BuildOptions{
		CrateDir: crate, ABIs: []string{"arm64-v8a"}, API: 26, NDK: ndk, Out: t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	overlay := filepath.Join(crate, "work", "android-device", "jni", "overlay.json")
	if !strings.Contains(string(raw), "-overlay="+overlay) {
		t.Fatalf("go build did not receive the JNI overlay:\n%s", raw)
	}
	overlayRaw, err := os.ReadFile(overlay)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(overlayRaw), "golang_anything_android_jni.c") || !strings.Contains(string(overlayRaw), "android_jni_bridge.c") {
		t.Fatalf("overlay does not map the JNI shim: %s", overlayRaw)
	}
	if _, err := os.Stat(filepath.Join(crate, "cmd", "portlib", "golang_anything_android_jni.c")); !os.IsNotExist(err) {
		t.Fatalf("build wrote the JNI shim into the crate source tree: %v", err)
	}
}
