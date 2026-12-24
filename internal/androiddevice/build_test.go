package androiddevice

import (
	"context"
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
		for _, want := range []string{"CGO_ENABLED=1", "GOOS=android", "GOARCH=" + test.goarch, "GOWORK=off"} {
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
	crate := t.TempDir()
	if err := os.MkdirAll(filepath.Join(crate, "cmd", "portlib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crate, "cmd", "portlib", "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := `#!/bin/sh
out=""
while [ $# -gt 0 ]; do
  if [ "$1" = "-o" ]; then shift; out="$1"; fi
  shift
done
[ -n "$out" ] || exit 9
printf '%s:%s\n' "$GOOS" "$GOARCH" > "$out"
`
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOROOT", "")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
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
		if !strings.HasPrefix(string(raw), "android:") {
			t.Fatalf("%s contains %q, want the fake Go build output", library.Path, raw)
		}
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
