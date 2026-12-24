package androiddevice

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

func TestParseABIAcceptsExactlyTheSupportedNames(t *testing.T) {
	for _, want := range []ABI{Arm64, Armv7, X86_64, X86} {
		got, err := ParseABI(string(want))
		if err != nil || got != want || got.String() != string(want) {
			t.Fatalf("ParseABI(%q) = %q, %v", want, got, err)
		}
	}
	for _, bad := range []string{"", "arm64", "arm64-v8a/../x", "riscv64"} {
		if _, err := ParseABI(bad); err == nil || !strings.Contains(err.Error(), "unknown Android ABI") {
			t.Fatalf("ParseABI(%q) error = %v", bad, err)
		}
	}
}

func TestVersionKeyOrdersReleasesAndPrereleases(t *testing.T) {
	tests := []struct {
		newer string
		older string
	}{
		{newer: "35.0.0", older: "35.0.0-rc4"},
		{newer: "36.0.0-rc1", older: "35.0.0"},
		{newer: "35.0.1", older: "35.0.0"},
		{newer: "35.1.0", older: "35.0.9"},
	}
	for _, test := range tests {
		if got := versionKeyOf(test.newer).compare(versionKeyOf(test.older)); got <= 0 {
			t.Fatalf("versionKeyOf(%q) <= versionKeyOf(%q): %d", test.newer, test.older, got)
		}
		if got := versionKeyOf(test.older).compare(versionKeyOf(test.newer)); got >= 0 {
			t.Fatalf("versionKeyOf(%q) >= versionKeyOf(%q): %d", test.older, test.newer, got)
		}
	}
}

func makeSDK(t *testing.T, root string, buildTools, platforms []string) {
	t.Helper()
	for _, version := range buildTools {
		dir := filepath.Join(root, "build-tools", version)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "d8"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, version := range platforms {
		dir := filepath.Join(root, "platforms", version)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "android.jar"), []byte("jar"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSDKToolsSkipsBadEnvAndPicksNewestDirs(t *testing.T) {
	invalid := filepath.Join(t.TempDir(), "missing")
	sdk := t.TempDir()
	makeSDK(t, sdk,
		[]string{"35.0.0", "35.0.0-rc4", "36.0.0-rc1"},
		[]string{"android-35", "android-36"})
	t.Setenv("ANDROID_HOME", invalid)
	t.Setenv("ANDROID_SDK_ROOT", sdk)
	t.Setenv("HOME", t.TempDir())

	d8, jar, err := SDKTools()
	if err != nil {
		t.Fatal(err)
	}
	wantD8 := filepath.Join(sdk, "build-tools", "36.0.0-rc1", "d8")
	wantJar := filepath.Join(sdk, "platforms", "android-36", "android.jar")
	if d8 != wantD8 || jar != wantJar {
		t.Fatalf("SDKTools = %q, %q; want %q, %q", d8, jar, wantD8, wantJar)
	}
}

func TestSDKToolsReportsAMissingTool(t *testing.T) {
	sdk := t.TempDir()
	if err := os.MkdirAll(filepath.Join(sdk, "build-tools", "35.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sdk, "platforms", "android-35"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sdk, "platforms", "android-35", "android.jar"), []byte("jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANDROID_HOME", sdk)
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("HOME", t.TempDir())
	d8, jar, err := SDKTools()
	if d8 != "" || jar != "" || err == nil || !strings.Contains(err.Error(), "no d8 in the SDK's build-tools") {
		t.Fatalf("SDKTools = %q, %q, %v", d8, jar, err)
	}
}

func writeTool(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPackageBundlesClassesDexesWithInputJarsAndPackagesTheDex(t *testing.T) {
	sdk := t.TempDir()
	makeSDK(t, sdk, []string{"35.0.0"}, []string{"android-35"})
	logPath := filepath.Join(t.TempDir(), "tools.log")
	d8Path := writeTool(t, filepath.Join(sdk, "build-tools", "35.0.0"), "d8",
		"#!/bin/sh\nprintf 'd8 %s\\n' \"$*\" >> "+shellQuote(logPath)+"\nexit 0\n")
	bin := t.TempDir()
	writeTool(t, bin, "jar",
		"#!/bin/sh\nprintf 'jar %s\\n' \"$*\" >> "+shellQuote(logPath)+"\nexit 0\n")
	t.Setenv("ANDROID_HOME", sdk)
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, "dex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "dex", "stale.dex"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	classes := filepath.Join(t.TempDir(), "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		t.Fatal(err)
	}
	inputs := []string{"/tmp/a.jar", "/tmp/b.jar"}
	got, err := Package(context.Background(), classes, inputs, work)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(work, "driver.jar"); got != want {
		t.Fatalf("Package = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(work, "dex", "stale.dex")); !os.IsNotExist(err) {
		t.Fatalf("stale dex survived Package: %v", err)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("tool calls = %#v", lines)
	}
	inputJar := filepath.Join(work, "driver-classes.jar")
	wantJarInput := "jar cf " + inputJar + " -C " + classes + " ."
	if lines[0] != wantJarInput {
		t.Fatalf("first jar call = %q, want %q", lines[0], wantJarInput)
	}
	wantD8 := "d8 --min-api 26 --lib " + filepath.Join(sdk, "platforms", "android-35", "android.jar") +
		" --output " + filepath.Join(work, "dex") + " " + inputJar + " /tmp/a.jar /tmp/b.jar"
	if lines[1] != wantD8 {
		t.Fatalf("d8 call = %q, want %q", lines[1], wantD8)
	}
	wantJarOutput := "jar cf " + filepath.Join(work, "driver.jar") + " -C " + filepath.Join(work, "dex") + " classes.dex"
	if lines[2] != wantJarOutput {
		t.Fatalf("second jar call = %q, want %q", lines[2], wantJarOutput)
	}
	if d8Path == "" {
		t.Fatal("test did not create d8")
	}
}

func TestPackageReportsD8Failure(t *testing.T) {
	sdk := t.TempDir()
	makeSDK(t, sdk, []string{"35.0.0"}, []string{"android-35"})
	writeTool(t, filepath.Join(sdk, "build-tools", "35.0.0"), "d8", "#!/bin/sh\necho 'bad dex' >&2\nexit 3\n")
	bin := t.TempDir()
	writeTool(t, bin, "jar", "#!/bin/sh\nexit 0\n")
	t.Setenv("ANDROID_HOME", sdk)
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	got, err := Package(context.Background(), t.TempDir(), nil, t.TempDir())
	if got != "" || err == nil || !strings.Contains(err.Error(), "d8 (dex driver) failed: bad dex") {
		t.Fatalf("Package = %q, %v", got, err)
	}
}

func TestWorkDirClearsThePreviousAttempt(t *testing.T) {
	crate := t.TempDir()
	old := filepath.Join(crate, "work", "android-device", "record", "driver.jar")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir, err := WorkDir(crate, "record")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(crate, "work", "android-device", "record"); dir != want {
		t.Fatalf("WorkDir = %q, want %q", dir, want)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("previous attempt survived WorkDir: %v", err)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("WorkDir did not make %q: %v", dir, err)
	}
}

func TestCheckLanguageAcceptsOnlyJVMCrates(t *testing.T) {
	for _, language := range []recording.Language{recording.LangJava, recording.LangKotlin} {
		if err := CheckLanguage(language); err != nil {
			t.Fatalf("CheckLanguage(%q) = %v", language, err)
		}
	}
	err := CheckLanguage(recording.LangTS)
	if err == nil || err.Error() != "--profile android needs a JVM crate (Java or Kotlin), not TypeScript/JavaScript" {
		t.Fatalf("CheckLanguage(ts) = %v", err)
	}
	if err := CheckLanguage("python"); err == nil || !strings.Contains(err.Error(), "not Python") {
		t.Fatalf("CheckLanguage(python) = %v", err)
	}
	if err := CheckLanguage(""); err == nil || !strings.Contains(err.Error(), "not unknown") {
		t.Fatalf("CheckLanguage(empty) = %v", err)
	}
	// Existing language names keep upstream's spelling and unknown values stay as written.
	got := []string{}
	for _, language := range []recording.Language{"x", "powershell", "csharp", "swift"} {
		got = append(got, languageName(language))
	}
	if want := []string{"x", "PowerShell", "C#", "Swift"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("languageName = %#v, want %#v", got, want)
	}
}
