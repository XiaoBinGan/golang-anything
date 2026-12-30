package androiddevice

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

func manifestCrate(t *testing.T, manifest string) string {
	t.Helper()
	crate := t.TempDir()
	if err := os.WriteFile(filepath.Join(crate, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return crate
}

func TestCheckAndroidManifestValidatesLanguageKindAndSymbols(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
		language recording.Language
		symbols  []string
		explicit bool
		wantErr  string
	}{
		{
			name:     "java jni with matching symbols",
			manifest: `{"crate":"example.com/acme/demo-port","unit":"src/Demo.java","language":"java","kind":"jni","symbols":["add","addTwo"],"exports":[{"name":"add"},{"name":"addTwo"}]}`,
			language: "java", symbols: []string{"add", "addTwo"}, explicit: true,
		},
		{
			name:     "kotlin ffi with exports only derives symbols",
			manifest: `{"crate":"example.com/acme/demo-port","unit":"src/Demo.kt","language":"Kotlin","kind":"ffi","exports":[{"name":"add"},{"name":"blocked","blocked":"needs a function"}]}`,
			language: "kotlin", symbols: []string{"add"}, explicit: true,
		},
		{
			name:     "legacy manifest keeps name dispatch",
			manifest: `{"crate":"example.com/acme/demo-port","unit":"src/Demo.kt","files":["src/Demo.kt"]}`,
			language: "kotlin", explicit: false,
		},
		{
			name:     "language disagrees with unit",
			manifest: `{"unit":"src/Demo.java","language":"kotlin"}`,
			wantErr:  "does not match its unit",
		},
		{
			name:     "non JVM language",
			manifest: `{"unit":"src/add.ts","language":"typescript"}`,
			wantErr:  "manifest language is java or kotlin",
		},
		{
			name:     "non JNI kind",
			manifest: `{"unit":"src/Demo.java","language":"java","kind":"napi"}`,
			wantErr:  "JNI crate (manifest kind jni or ffi)",
		},
		{
			name:     "invalid symbol",
			manifest: `{"unit":"src/Demo.java","symbols":["add-two"]}`,
			wantErr:  "not a Java/Kotlin identifier",
		},
		{
			name:     "duplicate symbol",
			manifest: `{"unit":"src/Demo.java","symbols":["add","add"]}`,
			wantErr:  "repeats Android symbol",
		},
		{
			name:     "duplicate export",
			manifest: `{"unit":"src/Demo.java","exports":[{"name":"add"},{"name":"add"}]}`,
			wantErr:  "repeats export",
		},
		{
			name:     "symbol misses export",
			manifest: `{"unit":"src/Demo.java","symbols":["add"],"exports":[{"name":"add"},{"name":"addTwo"}]}`,
			wantErr:  "missing: addTwo",
		},
		{
			name:     "symbol names unknown export",
			manifest: `{"unit":"src/Demo.java","symbols":["add","other"],"exports":[{"name":"add"}]}`,
			wantErr:  "extra: other",
		},
		{
			name:     "blocked export cannot be a JNI symbol",
			manifest: `{"unit":"src/Demo.java","symbols":["add","blocked"],"exports":[{"name":"add"},{"name":"blocked","blocked":"needs a callback"}]}`,
			wantErr:  `lists blocked export "blocked"`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, present, err := CheckAndroidManifest(manifestCrate(t, test.manifest))
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("CheckAndroidManifest error = %v, want %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !present {
				t.Fatal("present manifest reported missing")
			}
			if got.Language != test.language || got.Explicit != test.explicit {
				t.Fatalf("manifest = %+v, want language %q explicit %v", got, test.language, test.explicit)
			}
			if test.explicit && !reflect.DeepEqual(got.Symbols, test.symbols) {
				t.Fatalf("symbols = %#v, want %#v", got.Symbols, test.symbols)
			}
		})
	}
}

func TestCheckAndroidManifestAcceptsAMissingManifest(t *testing.T) {
	_, present, err := CheckAndroidManifest(t.TempDir())
	if err != nil || present {
		t.Fatalf("missing manifest = present %v, error %v", present, err)
	}
}

func TestGenerateDriverSourcesCompileForJavaAndKotlin(t *testing.T) {
	javac, _ := exec.LookPath("javac")
	for _, language := range []recording.Language{"java", "kotlin"} {
		t.Run(string(language), func(t *testing.T) {
			sources, err := GenerateDriverSources(language, "demo_port", []string{"add", "add_two"}, true)
			if err != nil {
				t.Fatal(err)
			}
			if len(sources) != 2 {
				t.Fatalf("sources = %d, want native and driver", len(sources))
			}
			driver := sources["rustanything/RustAnythingDriver.java"]
			for _, want := range []string{`LIB_NAME = "demo_port"`, `"add"`, `"add_two"`, "HashSet", "RustAnythingNative.call", "System.load"} {
				if !strings.Contains(driver, want) {
					t.Errorf("driver lacks %q", want)
				}
			}
			if !strings.Contains(sources["rustanything/RustAnythingNative.java"], "private static native byte[] answer") {
				t.Fatal("native wrapper has no JNI entry")
			}
			if javac == "" {
				t.Skip("javac is not installed; source checks still ran")
			}
			work := t.TempDir()
			paths, err := writeDriverSources(work, sources)
			if err != nil {
				t.Fatal(err)
			}
			classes := filepath.Join(work, "classes")
			if err := os.MkdirAll(classes, 0o755); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"-encoding", "UTF-8", "-d", classes}, paths...)
			out, err := exec.Command(javac, args...).CombinedOutput()
			if err != nil {
				t.Fatalf("javac generated driver: %v\n%s", err, out)
			}
			for _, class := range []string{"RustAnythingDriver.class", "RustAnythingNative.class"} {
				if _, err := os.Stat(filepath.Join(classes, "rustanything", class)); err != nil {
					t.Fatalf("javac did not produce %s: %v", class, err)
				}
			}
		})
	}
}

func TestGenerateDriverSourcesRejectsInvalidInputs(t *testing.T) {
	if _, err := GenerateDriverSources("python", "demo", nil, false); err == nil || !strings.Contains(err.Error(), "JVM crate") {
		t.Fatalf("language error = %v", err)
	}
	if _, err := GenerateDriverSources("java", "bad-name", nil, false); err == nil || !strings.Contains(err.Error(), "invalid library name") {
		t.Fatalf("library error = %v", err)
	}
	if _, err := GenerateDriverSources("java", "demo", []string{"bad-name"}, true); err == nil || !strings.Contains(err.Error(), "not a Java/Kotlin identifier") {
		t.Fatalf("symbol error = %v", err)
	}
}

func TestGenerateDriverWithoutSymbolsAllowsTheLegacyDispatcher(t *testing.T) {
	sources, err := GenerateDriverSources("kotlin", "legacy_port", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	driver := sources["rustanything/RustAnythingDriver.java"]
	if !strings.Contains(driver, "private static final Set<String> SYMBOLS = null;") {
		t.Fatal("legacy driver restricted names instead of dispatching by registry name")
	}
}

func TestAndroidJNIOverlayAddsTheShimWithoutTouchingSources(t *testing.T) {
	crate := androidBuildCrate(t)
	overlay, err := androidJNIOverlay(crate)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(overlay)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Replace map[string]string `json:"Replace"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	found := false
	for virtual, backing := range doc.Replace {
		if filepath.Base(virtual) != "golang_anything_android_jni.c" {
			continue
		}
		found = true
		resolvedCrate, err := filepath.EvalSymlinks(crate)
		if err != nil {
			t.Fatal(err)
		}
		wantVirtual := filepath.Join(resolvedCrate, "cmd", "portlib", "golang_anything_android_jni.c")
		if virtual != wantVirtual {
			t.Fatalf("overlay virtual path = %s, want canonical %s", virtual, wantVirtual)
		}
		shim, err := os.ReadFile(backing)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Java_rustanything_RustAnythingNative_answer", "go_answer_into", "GetByteArrayRegion"} {
			if !strings.Contains(string(shim), want) {
				t.Errorf("JNI shim lacks %q", want)
			}
		}
		if _, err := os.Stat(virtual); !os.IsNotExist(err) {
			t.Fatalf("JNI shim was written into the source tree: %v", err)
		}
	}
	if !found {
		t.Fatalf("overlay has no JNI shim: %s", raw)
	}
}

func TestGeneratedJNIDriverRunsAgainstAHostSharedLibrary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the host shared-library JNI fixture is Unix-only")
	}
	javac, _ := exec.LookPath("javac")
	java, _ := exec.LookPath("java")
	goTool, _ := exec.LookPath("go")
	if javac == "" || java == "" || goTool == "" {
		t.Skip("javac, java and go are needed for the host JNI fixture")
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
	javaHome := ""
	for _, line := range strings.Split(string(show), "\n") {
		if at := strings.Index(line, "java.home = "); at >= 0 {
			javaHome = strings.TrimSpace(line[at+len("java.home = "):])
		}
	}
	if javaHome == "" {
		t.Skip("the Java runtime did not report java.home")
	}
	include := filepath.Join(javaHome, "include")
	if _, err := os.Stat(filepath.Join(include, "jni.h")); err != nil {
		t.Skipf("JNI headers are not installed under %s", include)
	}
	platformInclude := filepath.Join(include, runtime.GOOS)
	if runtime.GOOS == "darwin" {
		platformInclude = filepath.Join(include, "darwin")
	}
	if info, err := os.Stat(platformInclude); err != nil || !info.IsDir() {
		t.Skipf("JNI platform headers are not installed under %s", platformInclude)
	}

	root := t.TempDir()
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	write := func(rel, text string) {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module androidjnitest\n\ngo 1.26\n")
	write("p/main.go", `package main

/*
#include <stdlib.h>
*/
import "C"
import "unsafe"

//export go_answer_into
func go_answer_into(name *C.char, nameLen C.int, args *C.char, argsLen C.int, out *C.char, outCap C.int) C.int {
	reply := []byte("{\"ok\":[1,2,3]}")
	dst := unsafe.Slice((*byte)(unsafe.Pointer(out)), int(outCap))
	if len(reply) > len(dst) {
		return -C.int(len(reply))
	}
	copy(dst, reply)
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
	libName := "libport.so"
	if runtime.GOOS == "darwin" {
		libName = "libport.dylib"
	}
	lib := filepath.Join(root, libName)
	build := exec.Command(goTool, "build", "-buildmode=c-shared", "-overlay="+overlay, "-o", lib, "./p")
	build.Dir = root
	build.Env = append(os.Environ(),
		"CGO_ENABLED=1",
		"CGO_CFLAGS=-I"+include+" -I"+platformInclude,
		"GOWORK=off",
	)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the host JNI library: %v\n%s", err, out)
	}

	sources, err := GenerateDriverSources("kotlin", "port", []string{"add"}, true)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(root, "driver")
	paths, err := writeDriverSources(work, sources)
	if err != nil {
		t.Fatal(err)
	}
	classes := filepath.Join(work, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javac, append([]string{"-encoding", "UTF-8", "-d", classes}, paths...)...).CombinedOutput(); err != nil {
		t.Fatalf("javac generated driver: %v\n%s", err, out)
	}
	cases := filepath.Join(root, "cases.jsonl")
	if err := os.WriteFile(cases, []byte("{\"fn\":\"add\",\"args\":[1,2],\"ok\":0}\n{\"fn\":\"other\",\"args\":[],\"ok\":0}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	targets := filepath.Join(root, "targets.json")
	if err := os.WriteFile(targets, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outFile := filepath.Join(root, "out.jsonl")
	run := exec.Command(java, "-cp", classes, "-Drust-anything.lib.port="+lib,
		"rustanything.RustAnythingDriver", "diff", targets, cases, outFile)
	run.Env = append(os.Environ(), "LD_LIBRARY_PATH="+root, "DYLD_LIBRARY_PATH="+root)
	if out, err := run.CombinedOutput(); err != nil {
		t.Fatalf("run generated JNI driver: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(got) != 2 {
		t.Fatalf("driver wrote %d answers, want 2:\n%s", len(got), raw)
	}
	if got[0] != `{"fn":"add","args":[1,2],"ok":[1,2,3]}` {
		t.Fatalf("native answer = %s", got[0])
	}
	if got[1] != `{"fn":"other","args":[],"error":"not ported: other"}` {
		t.Fatalf("symbol-restricted answer = %s", got[1])
	}
}

func TestGeneratedDriverJSONAndReplayShapes(t *testing.T) {
	javac, javacErr := exec.LookPath("javac")
	java, javaErr := exec.LookPath("java")
	if javacErr != nil || javaErr != nil {
		t.Skip("javac and java are needed to run the generated driver codec")
	}
	sources, err := GenerateDriverSources("java", "demo_port", []string{"value", "fail"}, true)
	if err != nil {
		t.Fatal(err)
	}
	// This test exercises the Java JSON layer and the reply shape, not d8, ART or JNI.
	driver := sources["rustanything/RustAnythingDriver.java"]
	start := strings.Index(driver, "    static {")
	if start < 0 {
		t.Fatal("generated driver has no static library block to remove for the host test")
	}
	end := strings.Index(driver[start:], "\n    }\n")
	if end < 0 {
		t.Fatal("generated driver static library block has no closing brace")
	}
	driver = driver[:start] + driver[start+end+len("\n    }\n"):]
	sources["rustanything/RustAnythingDriver.java"] = driver
	sources["rustanything/RustAnythingNative.java"] = `package rustanything;

public final class RustAnythingNative {
    public static String call(String name, String args) {
        if ("value".equals(name)) return "{\"ok\":null}";
        if ("fail".equals(name)) return "{\"error\":\"bad\"}";
        return "{\"ok\":1}";
    }
}
`
	work := t.TempDir()
	paths, err := writeDriverSources(work, sources)
	if err != nil {
		t.Fatal(err)
	}
	checker := filepath.Join(work, "CheckDriver.java")
	if err := os.WriteFile(checker, []byte(`import java.lang.reflect.Method;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.Map;

public class CheckDriver {
    static void eq(String what, Object got, Object want) {
        if (!got.equals(want)) throw new AssertionError(what + ": " + got + " != " + want);
    }

    public static void main(String[] args) throws Exception {
        ClassLoader loader = Thread.currentThread().getContextClassLoader();
        Class<?> json = Class.forName("rustanything.RustAnythingDriver$Json", false, loader);
        Method parse = json.getDeclaredMethod("parse", String.class);
        parse.setAccessible(true);
        Method write = json.getDeclaredMethod("write", Object.class);
        write.setAccessible(true);
        Method message = json.getDeclaredMethod("message", String.class);
        message.setAccessible(true);
        Method quote = json.getDeclaredMethod("quote", String.class);
        quote.setAccessible(true);

        Object lone = parse.invoke(null, "\"\\ud83d\"");
        eq("lone string", write.invoke(null, lone), "{\"$utf16\":[55357]}");
        Object keyed = parse.invoke(null, "{\"\\ud83d\":1}");
        String replacement = String.valueOf((char) 0xFFFD);
        eq("map key", write.invoke(null, keyed), "{\"" + replacement + "\":1}");
        Object bad = parse.invoke(null, "\"bad:\\ud83d\"");
        eq("error text", quote.invoke(null, message.invoke(null, bad)), "\"bad:" + replacement + "\"");

        Class<?> driver = Class.forName("rustanything.RustAnythingDriver", false, loader);
        Method answer = driver.getDeclaredMethod("answer", Map.class);
        answer.setAccessible(true);
        Map<String, Object> row = new LinkedHashMap<String, Object>();
        row.put("fn", "value");
        row.put("args", Arrays.asList(1));
        eq("ok null", answer.invoke(null, row), "{\"fn\":\"value\",\"args\":[1],\"ok\":null}");
        row = new LinkedHashMap<String, Object>();
        row.put("fn", "fail");
        row.put("args", Arrays.asList());
        eq("error", answer.invoke(null, row), "{\"fn\":\"fail\",\"args\":[],\"error\":\"bad\"}");
    }
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	classes := filepath.Join(work, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		t.Fatal(err)
	}
	build := append([]string{"-encoding", "UTF-8", "-d", classes}, append(paths, checker)...)
	if out, err := exec.Command(javac, build...).CombinedOutput(); err != nil {
		t.Fatalf("javac generated driver checker: %v\n%s", err, out)
	}
	if out, err := exec.Command(java, "-cp", classes, "CheckDriver").CombinedOutput(); err != nil {
		t.Fatalf("generated driver checker: %v\n%s", err, out)
	}
}
