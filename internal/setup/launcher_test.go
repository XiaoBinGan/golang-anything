package setup

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestCommandPathPrefersTheLinkOnPathThatRunsThisBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink layout differs on Windows")
	}
	dir := t.TempDir()
	versioned := filepath.Join(dir, "Cellar", "golang-anything", "5.3.2", "bin")
	bin := filepath.Join(dir, "bin")
	other := filepath.Join(dir, "other")
	for _, d := range []string{versioned, bin, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(versioned, Name)
	writeTestFile(t, exe, "")
	if err := os.Symlink(exe, filepath.Join(bin, Name)); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(other, Name), "")
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(bin, Name)
	if got := commandPathIn(exe, bin); got != link {
		t.Errorf("commandPathIn(versioned, bin) = %q, want the link %q", got, link)
	}
	// macOS reports the path as run, which may already be the link.
	if got := commandPathIn(link, bin); got != link {
		t.Errorf("commandPathIn(link, bin) = %q, want %q", got, link)
	}
	// A different golang-anything earlier on PATH is not this executable.
	paths := other + string(os.PathListSeparator) + bin
	if got := commandPathIn(exe, paths); got != real {
		t.Errorf("commandPathIn(exe, other:bin) = %q, want resolved %q", got, real)
	}
	if got := commandPathIn(exe, ""); got != real {
		t.Errorf("commandPathIn(exe, empty) = %q, want resolved %q", got, real)
	}
	if !runsThis(link, real) {
		t.Error("runsThis(link, exe) = false, want true")
	}
	if runsThis(filepath.Join(other, Name), real) {
		t.Error("runsThis(other, exe) = true, want false")
	}
}

func TestRunsThisRecognizesNpmLauncherAndScoopShim(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("layout uses Unix symlinks")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "node_modules", Name, "binaries", "darwin-arm64", Name)
	writeTestFile(t, exe, "")
	npmLauncher := filepath.Join(dir, "bin", Name+".js")
	writeTestFile(t, npmLauncher, "#!/usr/bin/env node\n")
	if !runsThis(npmLauncher, exe) {
		t.Error("npm launcher was not recognized as running this executable")
	}
	otherJS := filepath.Join(dir, "elsewhere", "not-"+Name+".js")
	writeTestFile(t, otherJS, "")
	if runsThis(otherJS, exe) {
		t.Error("a JavaScript file with another name was recognized as this executable")
	}

	shimDir := filepath.Join(dir, "scoop", "shims")
	shim := filepath.Join(shimDir, Name+".exe")
	writeTestFile(t, shim, "")
	writeTestFile(t, filepath.Join(shimDir, Name+".shim"), "path = \""+exe+"\"\n")
	if !runsThis(shim, exe) {
		t.Error("Scoop shim was not recognized as running this executable")
	}
	writeTestFile(t, filepath.Join(shimDir, Name+".shim"), "path = \""+otherJS+"\"\n")
	if runsThis(shim, exe) {
		t.Error("Scoop shim naming another file was recognized as this executable")
	}
}

func TestLauncherUsesNpxForCachePathAndCmdOnWindows(t *testing.T) {
	packageSpec := Name + "@" + versionPackageForTest()
	cached := filepath.FromSlash("/home/u/.npm/_npx/0a1b2c/node_modules/golang-anything/binaries/linux-x64/golang-anything")
	unix := launcherOn(cached, "linux")
	if unix.command != "npx" || !reflect.DeepEqual(unix.args, []string{"-y", packageSpec, "mcp"}) {
		t.Errorf("unix npx launcher = %+v, want npx -y %s mcp", unix, packageSpec)
	}
	windows := launcherOn(cached, "windows")
	if windows.command != "cmd" || !reflect.DeepEqual(windows.args, []string{"/c", "npx", "-y", packageSpec, "mcp"}) {
		t.Errorf("windows npx launcher = %+v, want cmd /c npx -y %s mcp", windows, packageSpec)
	}
	if windows := launcherOn(`C:\Users\u\.npm\_npx\abc\node_modules\golang-anything\bin.exe`, "windows"); windows.command != "cmd" {
		t.Errorf("windows backslash npx path launcher = %+v, want cmd", windows)
	}

	normal := launcherOn("/opt/bin/golang-anything", "linux")
	if normal.command != "/opt/bin/golang-anything" || !reflect.DeepEqual(normal.args, []string{"mcp"}) {
		t.Errorf("normal launcher = %+v", normal)
	}
}

func TestSetupWithNpxCacheWritesNpxInvocationToEveryConfig(t *testing.T) {
	home := t.TempDir()
	cached := filepath.FromSlash("/home/u/.npm/_npx/0a1b2c/node_modules/golang-anything/binaries/linux-x64/golang-anything")
	packageSpec := Name + "@" + versionPackageForTest()
	report, err := Run(Options{Home: home, Agents: []Agent{Claude, Codex, OpenCode}, Command: cached, Backup: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Failed) != 0 {
		t.Fatalf("npx setup failed: %+v", report.Failed)
	}
	if report.Command != "npx" || !reflect.DeepEqual(report.Args, []string{"-y", packageSpec, "mcp"}) {
		t.Errorf("report launcher = %q %v, want npx -y %s mcp", report.Command, report.Args, packageSpec)
	}
	claudeValue, _, err := parseJSONC(readTestFile(t, Claude.ConfigPath(home)))
	if err != nil {
		t.Fatal(err)
	}
	claudeEntry := claudeValue.(*jsonObject).vals["mcpServers"].(*jsonObject).vals[Name].(*jsonObject)
	if got := claudeEntry.vals["command"]; got != "npx" {
		t.Errorf("claude command = %v, want npx", got)
	}
	if got := claudeEntry.vals["args"]; !reflect.DeepEqual(got, []any{"-y", packageSpec, "mcp"}) {
		t.Errorf("claude args = %#v", got)
	}
	codexText := readTestFile(t, Codex.ConfigPath(home))
	if !strings.Contains(codexText, "command = \"npx\"") || !strings.Contains(codexText, "args = [\"-y\", \""+packageSpec+"\", \"mcp\"]") {
		t.Errorf("codex npx config:\n%s", codexText)
	}
	openValue, _, err := parseJSONC(readTestFile(t, OpenCode.ConfigPath(home)))
	if err != nil {
		t.Fatal(err)
	}
	openEntry := openValue.(*jsonObject).vals["mcp"].(*jsonObject).vals["servers"].(*jsonObject).vals[Name].(*jsonObject)
	if got := openEntry.vals["command"]; !reflect.DeepEqual(got, []any{"npx", "-y", packageSpec, "mcp"}) {
		t.Errorf("opencode command = %#v", got)
	}
	if printed := Text(report); !strings.Contains(printed, "`npx -y "+packageSpec+" mcp`") {
		t.Errorf("setup text does not show the npx command:\n%s", printed)
	}
	again, err := Run(Options{Home: home, Agents: []Agent{Claude, Codex, OpenCode}, Command: cached})
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range again.Changes {
		if change.Action != "unchanged" {
			t.Errorf("second npx run %s %s action = %q, want unchanged", change.Agent, change.File, change.Action)
		}
	}
}

func TestFindOnPathOnlyMatchesExeOnWindows(t *testing.T) {
	dir := t.TempDir()
	const command = "golang-anything-probe"
	writeTestFile(t, filepath.Join(dir, command+".exe"), "x")
	if _, ok := findOnPathOn(command, dir, "linux"); ok {
		t.Error("on Unix, a .exe file must not satisfy a bare command lookup")
	}
	found, ok := findOnPathOn(command, dir, "windows")
	if !ok || found != filepath.Join(dir, command+".exe") {
		t.Errorf("windows lookup = %q, %v; want the .exe path", found, ok)
	}
	writeTestFile(t, filepath.Join(dir, command), "x")
	if found, ok := findOnPathOn(command, dir, "linux"); !ok || found != filepath.Join(dir, command) {
		t.Errorf("unix lookup = %q, %v; want the bare command", found, ok)
	}
}

func TestHomeAndRunUseHomeThenUserProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got, err := Home(); err != nil || got != home {
		t.Errorf("Home() = %q, %v; want HOME %q", got, err, home)
	}
	report, err := Run(Options{Agents: []Agent{Claude}, Command: "/opt/bin/golang-anything", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := findAgentChange(t, report, Claude, filepath.Join(home, ".claude.json")).Action; got != "added" {
		t.Errorf("default home Claude action = %q, want added", got)
	}

	profile := t.TempDir()
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", profile)
	if got, err := Home(); err != nil || got != profile {
		t.Errorf("Home() = %q, %v; want USERPROFILE fallback %q", got, err, profile)
	}
	report, err = Run(Options{Agents: []Agent{Claude}, Command: "/opt/bin/golang-anything", DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := findAgentChange(t, report, Claude, filepath.Join(profile, ".claude.json")).Action; got != "added" {
		t.Errorf("USERPROFILE home Claude action = %q, want added", got)
	}
}

func versionPackageForTest() string {
	return strings.TrimPrefix(npxPackage(), Name+"@")
}
