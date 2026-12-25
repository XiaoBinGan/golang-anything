package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseDoctorVersionBanners(t *testing.T) {
	for _, tc := range []struct {
		text string
		want doctorVersion
		ok   bool
	}{
		{"go version go1.26.2 darwin/arm64", doctorVersion{1, 26, 2}, true},
		{"v22.18.1", doctorVersion{22, 18, 1}, true},
		{"openjdk version \"21.0.2\" 2024-01-16", doctorVersion{21, 0, 2}, true},
		{"Swift version 5.10 (swift-5.10-RELEASE)", doctorVersion{5, 10, 0}, true},
		{"ruby 3.3.0p1 (2023-12-25 revision 1)", doctorVersion{3, 3, 0}, true},
		{"Python 3.12.4", doctorVersion{3, 12, 4}, true},
		{"built from source", doctorVersion{}, false},
		{"", doctorVersion{}, false},
	} {
		got, ok := parseDoctorVersion(tc.text)
		if ok != tc.ok || got != tc.want {
			t.Errorf("parseDoctorVersion(%q) = %+v, %v; want %+v, %v", tc.text, got, ok, tc.want, tc.ok)
		}
	}
	got, ok := parseJavaDoctorVersion("java version \"1.8.0_402\"")
	if !ok || got != (doctorVersion{8, 0, 0}) {
		t.Errorf("parseJavaDoctorVersion(1.8.0) = %+v, %v; want Java 8", got, ok)
	}
}

func TestDoctorGradeTreatsMissingOutdatedAndUnknownAsFailures(t *testing.T) {
	minimum := doctorMinVersion(17, 0, 0)
	if ok, note := doctorGrade(false, "", minimum, false); ok || !strings.Contains(note, "not found") {
		t.Errorf("missing runtime = %v, %q; want a failure", ok, note)
	}
	if ok, _ := doctorGrade(true, "v21.0.2", minimum, false); !ok {
		t.Error("new enough runtime was graded as a failure")
	}
	if ok, note := doctorGrade(true, "v11.0.2", minimum, false); ok || !strings.Contains(note, "older than 17.0.0") {
		t.Errorf("outdated runtime = %v, %q; want a failure naming the minimum", ok, note)
	}
	if ok, note := doctorGrade(true, "built from source", minimum, false); ok || !strings.Contains(note, "could not read a version") {
		t.Errorf("unreadable runtime = %v, %q; want Unknown as a failure", ok, note)
	}
	if ok, _ := doctorGrade(true, "built from source", nil, false); !ok {
		t.Error("a runtime without a minimum does not need a readable version")
	}
	if ok, _ := doctorGrade(true, "java version \"1.8.0_402\"", doctorMinVersion(8, 0, 0), true); !ok {
		t.Error("Java 1.8 should satisfy minimum 8")
	}
	if ok, _ := doctorGrade(true, "java version \"1.8.0_402\"", minimum, true); ok {
		t.Error("Java 8 must be older than Java 17")
	}
}

func writeFakeTool(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestProbeDoctorRuntimeUsesRealArgumentsAndStderrBanners(t *testing.T) {
	dir := t.TempDir()
	writeFakeTool(t, dir, "go", `if [ "$1" != "version" ]; then echo "flag provided but not defined: -version" >&2; exit 2; fi
echo "go version go1.26.2 darwin/arm64"`)
	writeFakeTool(t, dir, "java", `echo "Picked up JAVA_TOOL_OPTIONS: -Dhttps.proxyHost=127.0.0.1" >&2
echo 'openjdk version "11.0.28" 2025-01-21' >&2`)
	writeFakeTool(t, dir, "pwsh", `if [ "$1" = "-NoProfile" ] && [ "$2" = "-NonInteractive" ] && [ "$3" = "-Version" ]; then echo "PowerShell 7.4.6"; exit 0; fi
exit 2`)
	writeFakeTool(t, dir, "old", `echo "old 1.2.0"`)
	writeFakeTool(t, dir, "unreadable", `echo "built from source"`)
	writeFakeTool(t, dir, "broken", `echo "broken 9.9.9"; exit 2`)
	t.Setenv("PATH", dir)

	check, banner := probeDoctorRuntime(doctorRuntime{Name: "go", Program: "go", Args: []string{"version"}, Minimum: doctorMinVersion(1, 24, 0), Required: true})
	if !check.OK || check.Version != "go version go1.26.2 darwin/arm64" || banner != check.Version {
		t.Errorf("go probe = %+v, %q; want OK with its version banner", check, banner)
	}
	check, _ = probeDoctorRuntime(doctorRuntime{Name: "pwsh", Program: "pwsh", Args: []string{"-NoProfile", "-NonInteractive", "-Version"}, Minimum: doctorMinVersion(7, 4, 0)})
	if !check.OK || check.Version != "PowerShell 7.4.6" || !check.Optional {
		t.Errorf("pwsh probe = %+v; want OK, optional, and its version", check)
	}
	check, _ = probeDoctorRuntime(doctorRuntime{Name: "java", Program: "java", Args: []string{"-version"}, Minimum: doctorMinVersion(17, 0, 0), Java: true})
	if check.OK || !strings.Contains(check.Note, "older than 17.0.0") || strings.Contains(check.Version, "Picked up") {
		t.Errorf("java probe = %+v; want an outdated failure without the JVM options notice", check)
	}
	// Negative controls: a lower version and an unreadable banner must not pass merely because the
	// command ran. This is the bug the old `LookPath + --version` probe had.
	check, _ = probeDoctorRuntime(doctorRuntime{Name: "old", Program: "old", Minimum: doctorMinVersion(2, 0, 0)})
	if check.OK {
		t.Errorf("outdated tool passed: %+v", check)
	}
	check, _ = probeDoctorRuntime(doctorRuntime{Name: "unreadable", Program: "unreadable", Minimum: doctorMinVersion(1, 0, 0)})
	if check.OK || !strings.Contains(check.Note, "could not read") {
		t.Errorf("unreadable banner passed: %+v", check)
	}
	check, _ = probeDoctorRuntime(doctorRuntime{Name: "broken", Program: "broken", Minimum: doctorMinVersion(1, 0, 0), Required: true})
	if check.OK || !strings.Contains(check.Note, "version check failed") {
		t.Errorf("a failed version command passed because it printed a number: %+v", check)
	}
	check, _ = probeDoctorRuntime(doctorRuntime{Name: "absent-optional", Program: "definitely-not-installed-xyz"})
	if check.OK || !check.Optional || !strings.Contains(check.Note, "(optional)") {
		t.Errorf("missing optional runtime = %+v", check)
	}
	check, _ = probeDoctorRuntime(doctorRuntime{Name: "absent-required", Program: "definitely-not-installed-xyz", Required: true})
	if check.OK || check.Optional {
		t.Errorf("missing required runtime = %+v", check)
	}
}

func TestDoctorFailedCountsOnlyRequiredChecks(t *testing.T) {
	checks := []doctorCheck{
		{Name: "go", OK: true},
		{Name: "python3", OK: false, Optional: true},
		{Name: "cc", OK: false},
		{Name: "ruby", OK: false, Optional: true},
	}
	if got := doctorFailed(checks); got != 1 {
		t.Fatalf("doctorFailed = %d, want only the required cc failure", got)
	}
}

func TestDoctorRuntimesRequireGoNodeAndCC(t *testing.T) {
	required := map[string]bool{}
	for _, spec := range doctorRuntimes() {
		if spec.Required {
			required[spec.Name] = true
		}
		if spec.Name == "go" && (len(spec.Args) != 1 || spec.Args[0] != "version") {
			t.Errorf("go runtime args = %v, want [version]", spec.Args)
		}
	}
	for _, name := range []string{"go", "node", "cc"} {
		if !required[name] {
			t.Errorf("%s should be required", name)
		}
	}
	if required["python3"] {
		t.Error("python3 is optional: it matters only for Python units")
	}
}

func TestDoctorTestEnvironmentDetectsRootJavaOptionsAndLocale(t *testing.T) {
	clean := map[string]string{"LANG": "C.UTF-8"}
	lookup := func(m map[string]string) func(string) string {
		return func(name string) string { return m[name] }
	}
	if check := doctorTestEnvironment(lookup(clean), false, "linux"); !check.OK || !check.Optional {
		t.Errorf("clean environment = %+v, want optional OK", check)
	}
	for _, tc := range []struct {
		name  string
		env   map[string]string
		root  bool
		goos  string
		match string
	}{
		{"root", clean, true, "linux", "running as root"},
		{"java options", map[string]string{"LANG": "C.UTF-8", "JAVA_TOOL_OPTIONS": "-Dproxy=1"}, false, "linux", "JAVA_TOOL_OPTIONS"},
		{"linux locale", map[string]string{"LANG": "C"}, false, "linux", "locale is C"},
	} {
		check := doctorTestEnvironment(lookup(tc.env), tc.root, tc.goos)
		if check.OK || !strings.Contains(check.Note, tc.match) || check.Fix == "" {
			t.Errorf("%s: check = %+v, want a warning mentioning %q and a fix", tc.name, check, tc.match)
		}
	}
	// A C locale only breaks the JVM's argument decoding on Linux, not on macOS.
	if check := doctorTestEnvironment(lookup(map[string]string{"LANG": "C"}), false, "darwin"); !check.OK {
		t.Errorf("darwin C locale = %+v, want OK", check)
	}
}

func TestDoctorPathCheckComparesAgainstThisBinary(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "golang-anything")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if check := doctorPathCheck(exe, dir, "golang-anything"); !check.OK || !check.Optional {
		t.Errorf("PATH holding this binary = %+v, want optional OK", check)
	}
	if check := doctorPathCheck(exe, "", "golang-anything"); check.OK || !strings.Contains(check.Note, "not on PATH") {
		t.Errorf("missing PATH entry = %+v, want not-on-PATH failure", check)
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "golang-anything"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if check := doctorPathCheck(exe, other, "golang-anything"); check.OK || !strings.Contains(check.Note, "not this binary") {
		t.Errorf("other binary on PATH = %+v, want a warning", check)
	}
}

func TestDoctorMCPCheckHandshakeAndFailures(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good-mcp")
	body := `#!/bin/sh
IFS= read -r line
printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","capabilities":{},"serverInfo":{"name":"fixture","version":"1"}}}'
`
	if err := os.WriteFile(good, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if check := doctorMCPCheck(good); !check.OK || check.Note != "initialize answered" {
		t.Errorf("good MCP handshake = %+v", check)
	}
	bad := filepath.Join(dir, "bad-mcp")
	body = "#!/bin/sh\nIFS= read -r line\nprintf '%s\\n' 'not json'\n"
	if err := os.WriteFile(bad, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if check := doctorMCPCheck(bad); check.OK || !strings.Contains(check.Note, "invalid JSON") {
		t.Errorf("invalid MCP answer = %+v", check)
	}
	closed := filepath.Join(dir, "closed-mcp")
	body = "#!/bin/sh\nexit 0\n"
	if err := os.WriteFile(closed, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if check := doctorMCPCheck(closed); check.OK || !strings.Contains(check.Note, "closed") {
		t.Errorf("closed MCP server = %+v", check)
	}
	if check := doctorMCPCheck(filepath.Join(dir, "golang-anything.test")); !check.OK || !strings.Contains(check.Note, "skipped") {
		t.Errorf("test binary MCP check = %+v, want skipped optional", check)
	}
}

func TestDoctorVersionCompareOrdering(t *testing.T) {
	if compareDoctorVersion(doctorVersion{1, 2, 3}, doctorVersion{1, 2, 4}) >= 0 {
		t.Error("patch versions did not order")
	}
	if compareDoctorVersion(doctorVersion{2, 0, 0}, doctorVersion{1, 99, 99}) <= 0 {
		t.Error("major versions did not order before minor")
	}
	if runtime.GOOS == "" { // keep runtime imported for the table's platform-specific fixes
		t.Fatal("unreachable")
	}
}
