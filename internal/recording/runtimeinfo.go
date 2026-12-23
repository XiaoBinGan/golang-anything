package recording

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// RuntimeIdentity reports what the original ran under: the program its harness starts (or
// compiles it with) and the first line that program prints about its version. For TS/JS it also
// records the Node data versions and resolved Intl locale. The result is nil when the program
// does not run or prints no version.
func RuntimeIdentity(language Language) map[string]any {
	if language == "" || language == LangTS {
		if node := nodeIdentity(); node != nil {
			return node
		}
	}
	program, args, ok := runtimeProgram(language)
	if !ok {
		return nil
	}
	banner, ok := runtimeProbe(program, args)
	if !ok || banner == "" {
		return nil
	}
	name := program
	if language == LangPython {
		name = filepath.Base(program)
	}
	return map[string]any{"program": name, "version": banner}
}

const nodeIdentityScript = `const v = process.versions; let l = null; try { l = Intl.DateTimeFormat().resolvedOptions().locale } catch {} console.log(JSON.stringify({ version: process.version, v8: v.v8, icu: v.icu, unicode: v.unicode, tz: v.tz, cldr: v.cldr, intl_locale: l }))`

func nodeIdentity() map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "-e", nodeIdentityScript)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil
	}
	lines := rustLines(stdout.String())
	if len(lines) == 0 {
		return nil
	}
	decoded, err := decodeJSONValue([]byte(lines[len(lines)-1]))
	if err != nil {
		return nil
	}
	found, ok := decoded.(map[string]any)
	if !ok {
		return nil
	}
	version, ok := found["version"].(string)
	if !ok || !strings.HasPrefix(version, "v") {
		return nil
	}
	identity := map[string]any{"program": "node", "version": version}
	for _, key := range []string{"v8", "icu", "unicode", "tz", "cldr", "intl_locale"} {
		if value, ok := found[key].(string); ok {
			identity[key] = value
		}
	}
	return identity
}

// Locale reports the locale variables exactly as the environment holds them: each variable is
// a string when set (including the empty string) and nil when unset.
func Locale() map[string]any {
	return localeOf(os.LookupEnv)
}

func localeOf(lookup func(string) (string, bool)) map[string]any {
	out := make(map[string]any, 4)
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LC_MESSAGES", "LANG"} {
		if value, ok := lookup(name); ok {
			out[name] = value
		} else {
			out[name] = nil
		}
	}
	return out
}

// runtimeProgram is the program each harness runs the original with, and the arguments that
// print its version.
func runtimeProgram(language Language) (string, []string, bool) {
	switch language {
	case "", LangTS:
		return "node", []string{"--version"}, true
	case LangPython:
		return pythonProgram()
	case LangC:
		if _, err := exec.LookPath("cc"); err == nil {
			return "cc", []string{"--version"}, true
		}
		return "gcc", []string{"--version"}, true
	case LangGo:
		return "go", []string{"version"}, true
	case LangRuby:
		return "ruby", []string{"--version"}, true
	case LangJava, LangKotlin:
		return "java", []string{"-version"}, true
	case LangPhp:
		return "php", []string{"--version"}, true
	case LangCSharp:
		return "dotnet", []string{"--version"}, true
	case LangPowerShell:
		return "pwsh", []string{"--version"}, true
	case LangSwift:
		return "swiftc", []string{"--version"}, true
	default:
		return "", nil, false
	}
}

func pythonProgram() (string, []string, bool) {
	for _, name := range []string{"GOLANG_ANYTHING_PYTHON", "RUST_ANYTHING_PYTHON"} {
		if configured := os.Getenv(name); configured != "" {
			return configured, []string{"--version"}, true
		}
	}
	for _, name := range []string{"python3", "python"} {
		if _, err := exec.LookPath(name); err == nil {
			return name, []string{"--version"}, true
		}
	}
	return "", nil, false
}

// runtimeProbe returns the program's version banner: stdout when it has one, otherwise stderr.
func runtimeProbe(program string, args []string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", false
	}
	line := bannerLine(stdout.String())
	if line == "" {
		line = bannerLine(stderr.String())
	}
	return line, true
}

// bannerLine is the first nonempty line the program wrote itself. JVM option notices are
// skipped so their proxy numbers are never read as a version.
func bannerLine(text string) string {
	for _, line := range rustLines(text) {
		line = strings.TrimSpace(line)
		if line != "" && !isJVMOptionsNotice(line) {
			return line
		}
	}
	return ""
}

func isJVMOptionsNotice(line string) bool {
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(line, "NOTE: "), "NOTE:"))
	for _, prefix := range []string{
		"Picked up JAVA_TOOL_OPTIONS:", "Picked up _JAVA_OPTIONS:", "Picked up JDK_JAVA_OPTIONS:",
	} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

// runtimeNote is the note for a recording made under another runtime than now, or under the
// same runtime with different ICU/Unicode/tz/CLDR data. It is a note, never a failure.
func runtimeNote(saved map[string]any, now map[string]any, crateDir string) (string, bool) {
	raw, present := saved["runtime"]
	was, ok := raw.(map[string]any)
	if !present || !ok {
		return "", false
	}
	wasProgram, okProgram := was["program"].(string)
	wasVersion, okVersion := was["version"].(string)
	if !okProgram || !okVersion || now == nil {
		return "", false
	}
	program, okProgram := now["program"].(string)
	version, okVersion := now["version"].(string)
	if !okProgram || !okVersion {
		return "", false
	}
	if wasProgram == program && wasVersion == version {
		return dataNote(was, now, crateDir)
	}
	return "the recording was made under `" + wasProgram + "` (" + wasVersion +
		") and this run uses `" + program + "` (" + version +
		"): a mismatch may come from the runtime rather than the port. Record again under the " +
		"runtime the app runs on (`" + legacyRecordHint + " record " + crateDir +
		"`) to compare like with like", true
}

func dataNote(was, now map[string]any, crateDir string) (string, bool) {
	keys := [][2]string{
		{"icu", "ICU"},
		{"unicode", "Unicode"},
		{"tz", "tz data"},
		{"cldr", "CLDR"},
	}
	var differ []string
	for _, key := range keys {
		before, okBefore := was[key[0]].(string)
		after, okAfter := now[key[0]].(string)
		if !okBefore || !okAfter || before == after {
			continue
		}
		differ = append(differ, key[1]+" "+before+" -> "+after)
	}
	if len(differ) == 0 {
		return "", false
	}
	program, _ := was["program"].(string)
	version, _ := was["version"].(string)
	return "the recording was made under `" + program + "` " + version +
		" with other data than this run's (" + strings.Join(differ, ", ") +
		"): a mismatch in text, case folding, `Intl` or dates may come from that rather than " +
		"the port. Record again here (`" + legacyRecordHint + " record " + crateDir +
		"`) to compare like with like", true
}

// RuntimeMismatch compares the runtime saved in recorded-from.json with this machine. It returns
// the empty string when the recording has no runtime or the two agree.
func RuntimeMismatch(crateDir string, manifest VerifyManifest) string {
	saved, ok := readRecordedFrom(crateDir)
	if !ok {
		return ""
	}
	if _, present := saved["runtime"]; !present {
		return ""
	}
	note, _ := runtimeNote(saved, RuntimeIdentity(manifest.Language), crateDir)
	return note
}
