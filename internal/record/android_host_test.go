package record

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

// hostAndroidTools installs only the pieces an Android device would provide:
// adb and the SDK's d8. javac, kotlinc, jar and java stay real, and the fake
// adb runs the packaged JAR on the host JVM instead of app_process. The JAR is
// not dexed (there is no device), but the generated recorder, compiler output,
// JSONL on stdout, adb exit marker and host accounting are all real.
func hostAndroidTools(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the host JVM Android fixture is Unix-only")
	}
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac is not installed")
	}
	javac, _ = filepath.Abs(javac)
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java is not installed")
	}
	java, err = filepath.Abs(java)
	if err != nil {
		t.Fatal(err)
	}
	realJar, err := exec.LookPath("jar")
	if err != nil {
		t.Skip("jar is not installed")
	}
	realJar, err = filepath.Abs(realJar)
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	hostJars := t.TempDir()
	appProcessBin := t.TempDir()
	write := func(dir, name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Wrap the real compilers only to record their arguments. The recorder
	// must target Java 8 bytecode for d8 and must hand Kotlin the caller's
	// CLASSPATH; the compiled code is still produced by javac/kotlinc.
	write(bin, "javac", `#!/bin/sh
printf 'javac %s\n' "$*" >> "$JVM_TOOL_LOG"
exec "$REAL_JAVAC" "$@"
`)
	if kotlinc, err := exec.LookPath("kotlinc"); err == nil {
		kotlinc, _ = filepath.Abs(kotlinc)
		write(bin, "kotlinc", `#!/bin/sh
printf 'kotlinc %s\n' "$*" >> "$JVM_TOOL_LOG"
exec "$REAL_KOTLINC" "$@"
`)
		t.Setenv("REAL_KOTLINC", kotlinc)
	}
	emptyDir := t.TempDir()
	classpathJar := filepath.Join(t.TempDir(), "deps.jar")
	if out, err := exec.Command(realJar, "cf", classpathJar, "-C", emptyDir, ".").CombinedOutput(); err != nil {
		t.Fatalf("creating empty classpath JAR: %v\n%s", err, out)
	}
	t.Setenv("REAL_JAVAC", javac)
	t.Setenv("CLASSPATH", classpathJar)
	t.Setenv("JVM_TOOL_LOG", filepath.Join(bin, "jvm-tools.log"))
	// d8 is the one Android-only step. Pretend the input JAR already holds a
	// dex: Package only forwards the input and packages classes.dex. Its real
	// jar call is kept below, so the final JAR is a real JVM-readable archive.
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
	// The generated recorder is tested with real host classes, so keeping the
	// last input JAR (the Kotlin runtime, or the classes for Java) is enough.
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
	// app_process keeps the -D properties, drops the ART runtime path, then
	// starts the generated class from the CLASSPATH shell variable.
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
  cp "$2" "$FAKE_HOST_JARS/$(basename "$3")" || exit $?
  ;;
shell)
  shift
  case "$1" in
  mkdir|rm) exit 0 ;;
  getprop) printf 'arm64-v8a\n'; exit 0 ;;
  esac
  script="$1"
  cp="${script#*CLASSPATH=\'}"; cp="${cp%%\'*}"
  script=$(printf '%s' "$script" | sed "s|$(dirname "$cp")|$FAKE_HOST_JARS|g")
  PATH="$FAKE_APP_PROCESS_BIN:$PATH" eval "$script"
  ;;
esac
`)
	t.Setenv("REAL_JAVA", java)
	t.Setenv("REAL_JAR", realJar)
	t.Setenv("FAKE_HOST_JARS", hostJars)
	t.Setenv("FAKE_APP_PROCESS_BIN", appProcessBin)
	t.Setenv("ANDROID_HOME", sdk)
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("ADB_LOG", filepath.Join(bin, "adb.log"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestRunAndroidRecorderEndToEndOnHostJVM(t *testing.T) {
	hostAndroidTools(t)
	tests := []struct {
		name      string
		file      string
		src       string
		functions int
		inputs    []string
		want      []string
	}{
		{
			name:      "java",
			file:      "Calc.java",
			functions: 5,
			src: `import java.util.*;
public final class Calc {
    public static String label(String value) { return "[" + value + "]"; }
    public static int[] pair(int n) { return new int[] { n, n + 1 }; }
    public static List<String> words(String value) { return Arrays.asList(value, "x"); }
    public static Map<String, Integer> counts(int n) {
        Map<String, Integer> out = new LinkedHashMap<String, Integer>();
        out.put("n", n);
        return out;
    }
    public static int failAt(int n) {
        throw new IllegalArgumentException("bad\tline\r" + ((char) 1) + n);
    }
}
`,
			want: []string{
				`{"fn":"label","args":["hello"],"ok":"[hello]"}`,
				`{"fn":"pair","args":[2],"ok":[2,3]}`,
				`{"fn":"words","args":["a"],"ok":["a","x"]}`,
				`{"fn":"counts","args":[7],"ok":{"n":7}}`,
				`{"fn":"failAt","args":[3],"error":"IllegalArgumentException: bad\tline\r\u00013"}`,
			},
			inputs: []string{
				`{"fn":"label","args":["hello"]}`,
				`{"fn":"pair","args":[2]}`,
				`{"fn":"words","args":["a"]}`,
				`{"fn":"counts","args":[7]}`,
				`{"fn":"failAt","args":[3]}`,
			},
		},
		{
			name:      "kotlin",
			file:      "Calc.kt",
			functions: 2,
			// The analyzer exposes scalar returns for Kotlin; array/list/map
			// return encoding is covered by the generated-source test below.
			src: `fun label(value: String): String = "[" + value + "]"
fun failAt(n: Int): Int = throw IllegalArgumentException("bad\tline\r" + '\u0001' + n)
`,
			inputs: []string{
				`{"fn":"label","args":["hello"]}`,
				`{"fn":"failAt","args":[3]}`,
			},
			want: []string{
				`{"fn":"label","args":["hello"],"ok":"[hello]"}`,
				`{"fn":"failAt","args":[3],"error":"IllegalArgumentException: bad\tline\r\u00013"}`,
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.name == "kotlin" {
				if _, err := exec.LookPath("kotlinc"); err != nil {
					t.Skip("kotlinc is not installed")
				}
			}
			root := t.TempDir()
			unitPath := filepath.Join(root, "src", test.file)
			if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(unitPath, []byte(test.src), 0o644); err != nil {
				t.Fatal(err)
			}
			report, err := analyze.Run(root)
			if err != nil {
				t.Fatal(err)
			}
			var unit analyze.Unit
			for _, candidate := range report.Units {
				if candidate.ID == "src/"+test.file {
					unit = candidate
				}
			}
			if unit.ID == "" {
				t.Fatalf("unit %s was not analyzed: %+v", test.file, report.Units)
			}
			inputs := filepath.Join(root, "inputs.jsonl")
			if err := os.WriteFile(inputs, []byte(strings.Join(test.inputs, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			crate := filepath.Join(root, "crate")
			if err := os.MkdirAll(crate, 0o755); err != nil {
				t.Fatal(err)
			}
			sum, err := RunAndroid(AndroidOptions{Options: Options{CrateDir: crate, Unit: unit, Inputs: inputs}, Device: "serial-host"})
			if err != nil {
				t.Fatal(err)
			}
			if sum.Cases == 0 || sum.Functions != test.functions {
				t.Fatalf("summary = %+v, want recorded cases for %d functions", sum, test.functions)
			}
			raw, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			text := string(raw)
			for _, want := range test.want {
				if !strings.Contains(text, want) {
					t.Errorf("host JVM recorder output lacks %s:\n%s", want, text)
				}
			}
			if _, err := os.Stat(filepath.Join(crate, "recorded-from.json")); err != nil {
				t.Fatalf("recording metadata missing: %v", err)
			}
			logged, err := os.ReadFile(os.Getenv("JVM_TOOL_LOG"))
			if err != nil {
				t.Fatalf("compiler arguments were not logged: %v", err)
			}
			if test.name == "java" {
				for _, want := range []string{"-encoding UTF-8", "-source 8", "-target 8"} {
					if !strings.Contains(string(logged), want) {
						t.Errorf("javac recorder invocation lacks %q:\n%s", want, logged)
					}
				}
			} else if strings.Contains(string(logged), "kotlinc ") && !strings.Contains(string(logged), "-cp "+os.Getenv("CLASSPATH")) {
				t.Errorf("kotlinc recorder invocation lacks the caller classpath:\n%s", logged)
			}
		})
	}
}

// The analyzer currently exposes scalar Kotlin returns, so this reaches the
// generated Kotlin recorder's container encoder directly. Unit.kt is real and
// compiled by kotlinc; only the export plan is supplied by the test.
func TestGeneratedKotlinRecorderEncodesContainersAndControlErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the generated Kotlin fixture is Unix-only")
	}
	kotlinc, err := exec.LookPath("kotlinc")
	if err != nil {
		t.Skip("kotlinc is not installed")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java is not installed")
	}
	plan := map[string]planEntry{
		"Pair":   {Path: "Pair", Types: []string{"int"}, Returns: "intArray"},
		"Words":  {Path: "Words", Types: []string{"String"}, Returns: "List<String>"},
		"Counts": {Path: "Counts", Types: []string{"int"}, Returns: "Map<String, Int>"},
		"Trap":   {Path: "Trap", Types: []string{"int"}, Returns: "int"},
	}
	source := `fun Pair(n: Int): IntArray = intArrayOf(n, n + 1)
fun Words(value: String): List<String> = listOf(value, "x")
fun Counts(n: Int): Map<String, Int> = linkedMapOf("n" to n)
fun Trap(n: Int): Int = throw IllegalArgumentException("bad\tline\r" + '\u0001' + n)
`
	root := t.TempDir()
	recorder := filepath.Join(root, "Recorder.kt")
	if err := os.WriteFile(filepath.Join(root, "Unit.kt"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recorder, []byte(kotlinRecorder(plan, "", "", nil)), 0o644); err != nil {
		t.Fatal(err)
	}
	jar := filepath.Join(root, "recorder.jar")
	if out, err := exec.Command(kotlinc, filepath.Join(root, "Unit.kt"), recorder, "-include-runtime", "-d", jar).CombinedOutput(); err != nil {
		t.Fatalf("kotlinc generated recorder: %v\n%s", err, out)
	}
	out, err := exec.Command(java, "-cp", jar, "RecorderKt").CombinedOutput()
	if err != nil {
		t.Fatalf("run generated Kotlin recorder: %v\n%s", err, out)
	}
	text := string(out)
	for _, want := range []string{
		`{"fn":"Pair","args":[0],"ok":[0,1]}`,
		`{"fn":"Words","args":[""],"ok":["","x"]}`,
		`{"fn":"Counts","args":[0],"ok":{"n":0}}`,
		`{"fn":"Trap","args":[0],"error":"IllegalArgumentException: bad\tline\r\u00010"}`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("generated Kotlin recorder output lacks %s:\n%s", want, text)
		}
	}
	for i, line := range strings.Split(strings.TrimSpace(text), "\n") {
		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("generated Kotlin recorder line %d is not JSON: %v\n%s", i+1, err, line)
		}
	}
}

// TestRunAndroidKotlinFixtureOnHostJVM ports the Kotlin recording from upstream
// tests/android_device.rs. The fake adb runs the generated recorder on the host
// JVM, so no physical device is required. The fixture's two collection-returning
// functions and its Kotlin object's class scenarios are not part of Go's
// function-only recorder, so the unbounded run keeps upstream's more-than-20
// assertion while a second bounded run checks the per-function case limit.
func TestRunAndroidKotlinFixtureOnHostJVM(t *testing.T) {
	if _, err := exec.LookPath("kotlinc"); err != nil {
		t.Skip("kotlinc is not installed")
	}
	hostAndroidTools(t)

	root := t.TempDir()
	unitPath := filepath.Join(root, "src", "main", "kotlin", "com", "example", "text", "Strings.kt")
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	source := `package com.example.text

fun slugify(text: String, max: Int): String {
    val out = StringBuilder()
    var dash = false
    for (c in text.lowercase()) {
        if (c.isLetterOrDigit()) {
            out.append(c)
            dash = false
        } else if (!dash && out.isNotEmpty()) {
            out.append('-')
            dash = true
        }
    }
    var slug = out.toString()
    if (slug.endsWith("-")) {
        slug = slug.dropLast(1)
    }
    if (max > 0 && slug.length > max) {
        slug = slug.substring(0, max)
    }
    return slug
}

fun words(text: String): List<String> =
    text.trim().split(Regex("\\s+")).filter { it.isNotEmpty() }

fun frequencies(text: String): Map<String, Int> {
    val counts = LinkedHashMap<String, Int>()
    for (w in words(text)) {
        val key = w.lowercase()
        counts[key] = (counts[key] ?: 0) + 1
    }
    return counts
}

object Nums {
    @JvmStatic
    fun gcd(a: Long, b: Long): Long {
        var x = if (a < 0) -a else a
        var y = if (b < 0) -b else b
        while (y != 0L) {
            val t = x % y
            x = y
            y = t
        }
        return x
    }

    @JvmStatic
    fun pages(total: Int, perPage: Int): Int = (total + perPage - 1) / perPage
}
`
	if err := os.WriteFile(unitPath, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := analyze.Run(root)
	if err != nil {
		t.Fatal(err)
	}
	var unit analyze.Unit
	for _, candidate := range report.Units {
		if candidate.ID == "src/main/kotlin/com/example/text/Strings.kt" {
			unit = candidate
		}
	}
	if unit.ID == "" {
		t.Fatalf("Kotlin fixture unit not analyzed: %+v", report.Units)
	}
	crate := filepath.Join(root, "crate")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(count int) (Summary, []cases.Case) {
		t.Helper()
		sum, err := RunAndroid(AndroidOptions{
			Options: Options{CrateDir: crate, Unit: unit, Count: count},
			Device:  "serial-host",
		})
		if err != nil {
			t.Fatalf("RunAndroid(count=%d): %v", count, err)
		}
		list, err := cases.Read(filepath.Join(crate, "cases.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return sum, list
	}

	// Like upstream's record_android call with the full generated case set: no
	// inputs file, no --only filter, and the result installed as cases.jsonl.
	sum, list := run(0)
	if sum.Cases <= 20 {
		t.Fatalf("recorded %d cases, want more than 20: %+v", sum.Cases, sum)
	}
	dest := filepath.Join(crate, "cases.jsonl")
	if info, err := os.Stat(dest); err != nil || info.IsDir() {
		t.Fatalf("recording path %s = %v, %v", dest, info, err)
	}
	raw, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	lines := 0
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) != "" {
			lines++
		}
	}
	if lines != sum.Cases || len(list) != sum.Cases {
		t.Fatalf("cases = %d, nonempty lines = %d, parsed cases = %d", sum.Cases, lines, len(list))
	}
	perFunction := map[string]int{}
	for _, recorded := range list {
		perFunction[recorded.Fn]++
	}
	total := 0
	for _, n := range perFunction {
		total += n
	}
	if total != sum.Cases || sum.Functions != len(perFunction) {
		t.Fatalf("per-function counts = %v (total %d), summary = %+v", perFunction, total, sum)
	}

	// The fixture's generated inputs are bounded per function when Count is set.
	bounded, boundedCases := run(3)
	if bounded.Cases == 0 || len(boundedCases) != bounded.Cases {
		t.Fatalf("bounded summary = %+v, parsed cases = %d", bounded, len(boundedCases))
	}
	boundedPerFunction := map[string]int{}
	for _, recorded := range boundedCases {
		boundedPerFunction[recorded.Fn]++
	}
	for name, n := range boundedPerFunction {
		if n > 3 {
			t.Fatalf("%s recorded %d cases, want at most 3: %v", name, n, boundedPerFunction)
		}
	}

	logged, err := os.ReadFile(os.Getenv("ADB_LOG"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"shell mkdir ", "push ", "RecorderKt", "shell rm -rf "} {
		if !strings.Contains(string(logged), want) {
			t.Errorf("adb calls lack %q:\n%s", want, logged)
		}
	}
}
