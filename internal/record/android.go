package record

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/androiddevice"
	"github.com/XiaoBinGan/golang-anything/internal/cases"
	"github.com/XiaoBinGan/golang-anything/internal/harness"
	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

// AndroidOptions is one bounded on-device recording. It reuses the generated
// Java/Kotlin Recorder source and its literal tables, packages it with d8, runs
// it under ART, and installs the returned JSONL through the host accounting
// path. The generated recorder is self-contained, so no JVM driver is needed.
type AndroidOptions struct {
	Options
	Device  string
	Allowed int
}

// RunAndroid records a Java or Kotlin unit on a connected Android device.
func RunAndroid(opts AndroidOptions) (Summary, error) {
	base := opts.Options
	crate, err := filepath.Abs(base.CrateDir)
	if err != nil {
		return Summary{}, err
	}
	base.CrateDir = crate
	if err := os.MkdirAll(crate, 0o755); err != nil {
		return Summary{}, err
	}
	root := planRoot(crate, base.Unit.Files[0])
	unitPath, err := filepath.Abs(filepath.Join(root, base.Unit.Files[0]))
	if err != nil {
		return Summary{}, err
	}
	if _, err := os.Stat(unitPath); err != nil {
		return Summary{}, fmt.Errorf("the unit is not where the plan says: %w", err)
	}
	runtime, err := runtimeFor(base.Unit.Files[0])
	if err != nil {
		return Summary{}, err
	}
	if runtime != "java" && runtime != "kotlin" {
		return Summary{}, androiddevice.CheckLanguage(recording.Language(runtime))
	}
	if err := manifestMatchesUnit(crate, base.Unit); err != nil {
		return Summary{}, err
	}
	if _, _, err := androiddevice.CheckAndroidManifest(crate); err != nil {
		return Summary{}, err
	}
	plan, throws := typePlan(base.Unit)
	if len(base.Only) > 0 {
		missing := make([]string, 0, len(base.Only))
		for _, name := range base.Only {
			if _, ok := plan[name]; !ok {
				missing = append(missing, name)
			}
		}
		if len(missing) == len(base.Only) {
			have := make([]string, 0, len(plan))
			for name := range plan {
				have = append(have, name)
			}
			sort.Strings(have)
			return Summary{}, fmt.Errorf("--only names none of this unit's exports (%s); it has %s", strings.Join(missing, ", "), strings.Join(have, ", "))
		}
	}
	var extras []inputCall
	if base.Inputs != "" {
		extras, err = readInputCalls(base.Inputs)
		if err != nil {
			return Summary{}, err
		}
	}
	work, err := androiddevice.WorkDir(crate, "record")
	if err != nil {
		return Summary{}, err
	}
	limit := base.Timeout
	if limit <= 0 {
		limit = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()

	only := onlySet(base.Only)
	classes := filepath.Join(work, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		return Summary{}, err
	}
	var inputJars []string
	class := "Recorder"
	switch runtime {
	case "java":
		recorder := filepath.Join(work, "Recorder.java")
		src := javaRecorder(plan, javaClassName(base.Unit.Files[0]), javaPackage(unitPath), only, extras)
		if err := os.WriteFile(recorder, []byte(src), 0o644); err != nil {
			return Summary{}, err
		}
		// Match the diff driver's Java 8 class files: d8 in current and older
		// Android build-tools rejects class files from a newer host JDK. UTF-8
		// is explicit because the generated recorder carries string literals
		// from the source and a Windows host's default encoding is not UTF-8.
		args := []string{"-encoding", "UTF-8", "-source", "8", "-target", "8", "-d", classes}
		if sourceRoot := javaSourceRoot(unitPath); sourceRoot != "" {
			args = append(args, "-sourcepath", sourceRoot)
		}
		args = append(args, unitPath, recorder)
		build := exec.CommandContext(ctx, "javac", args...)
		build.Stderr = os.Stderr
		if err := build.Run(); err != nil {
			return Summary{}, fmt.Errorf("compiling the unit and the Android recorder: %w", err)
		}
	case "kotlin":
		recorder := filepath.Join(work, "Recorder.kt")
		src := kotlinRecorder(plan, "", kotlinPackage(unitPath), only, extras)
		if err := os.WriteFile(recorder, []byte(src), 0o644); err != nil {
			return Summary{}, err
		}
		sources := []string{unitPath, recorder}
		if siblings, globErr := filepath.Glob(filepath.Join(filepath.Dir(unitPath), "*.kt")); globErr == nil {
			for _, source := range siblings {
				if source != unitPath {
					sources = append(sources, source)
				}
			}
		}
		jar := filepath.Join(work, "recorder.jar")
		buildKt := func(sources []string) error {
			_ = os.Remove(jar)
			args := append([]string{}, sources...)
			// javac reads CLASSPATH from the environment, kotlinc does not. Use
			// the same project dependencies the original unit compiles against.
			if classpath := os.Getenv("CLASSPATH"); classpath != "" {
				args = append(args, "-cp", classpath)
			}
			args = append(args, "-include-runtime", "-d", jar)
			build := exec.CommandContext(ctx, "kotlinc", args...)
			build.Stderr = os.Stderr
			return build.Run()
		}
		if err := buildKt(sources); err != nil {
			if len(sources) > 2 && buildKt([]string{unitPath, recorder}) != nil {
				return Summary{}, fmt.Errorf("compiling the unit and the Android recorder: %w", err)
			} else if len(sources) <= 2 {
				return Summary{}, fmt.Errorf("compiling the unit and the Android recorder: %w", err)
			}
		}
		inputJars = []string{jar}
		class = "RecorderKt"
	}
	driverJar, err := androiddevice.Package(ctx, classes, inputJars, work)
	if err != nil {
		return Summary{}, err
	}
	expected := androidExpectedCases(plan, only, extras, runtime)
	device, err := androiddevice.Connect(ctx, opts.Device)
	if err != nil {
		return Summary{}, err
	}
	defer device.Close()
	remoteJar, err := device.Push(ctx, driverJar, "driver.jar")
	if err != nil {
		return Summary{}, err
	}
	output, err := device.Main(ctx, remoteJar, class, nil)
	if err != nil {
		return Summary{}, err
	}
	localOut := filepath.Join(work, "out.jsonl")
	if err := os.WriteFile(localOut, []byte(androidJSONLines(output)), 0o644); err != nil {
		return Summary{}, err
	}
	dest := filepath.Join(crate, "cases.jsonl")
	if _, err := harness.InstallAndroidRecording(crate, localOut, nil, dest, expected, opts.Allowed); err != nil {
		return Summary{}, err
	}
	list, err := cases.Read(dest)
	if err != nil {
		return Summary{}, err
	}
	return summarise(list, unitPath, base, work, throws)
}

// androidExpectedCases mirrors the generated Recorder's call list. It is used
// by harness.InstallAndroidRecording to prove that every generated input has an
// outcome line; the values only need the same fn/args shapes for dropped-input
// alignment, not the recorder's Java/Kotlin spelling.
func androidExpectedCases(plan map[string]planEntry, only map[string]bool, extras []inputCall, runtime string) []map[string]any {
	out := make([]map[string]any, 0)
	for name, entry := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		for _, args := range planCalls(entry.Types) {
			out = append(out, map[string]any{"fn": name, "args": args})
		}
	}
	for _, extra := range extras {
		entry, ok := plan[extra.Fn]
		if !ok || (len(only) > 0 && !only[extra.Fn]) || len(extra.Args) != len(entry.Types) {
			continue
		}
		valid := true
		wire := make([]any, len(extra.Args))
		for i, value := range extra.Args {
			var w any
			if runtime == "kotlin" {
				w, _, valid = kotlinInputLiteral(value, entry.Types[i])
			} else {
				w, _, valid = javaInputLiteral(value, entry.Types[i])
			}
			if !valid {
				break
			}
			if units, ok := w.([]uint16); ok {
				// The generated recorder writes this argument as the wire marker. Keep the
				// expected input in the same shape so dropped-input alignment compares equal.
				items := make([]any, len(units))
				for j, unit := range units {
					items[j] = unit
				}
				w = map[string]any{"$utf16": items}
			}
			wire[i] = w
		}
		if valid {
			out = append(out, map[string]any{"fn": extra.Fn, "args": wire})
		}
	}
	return out
}

// androidJSONLines drops runtime warnings that app_process may write to stderr
// before the recorder's first outcome. The generated Recorder prints exactly
// one compact JSON object per line, so any surrounding diagnostics without that
// shape are not case outcomes.
func androidJSONLines(output string) string {
	var kept []string
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
			kept = append(kept, trimmed)
		}
	}
	if len(kept) == 0 {
		return output
	}
	return strings.Join(kept, "\n") + "\n"
}
