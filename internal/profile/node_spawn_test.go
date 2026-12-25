package profile

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestNodeChildProcessProgramExtraction(t *testing.T) {
	first := []struct {
		command      string
		interpolated bool
		want         string
		ok           bool
	}{
		{"sleep 0.2", false, "sleep", true},
		{"TOKEN=abc LANG=C deploy --now", false, "deploy", true},
		{"TOKEN=abc", false, "", false},
		{"TOKEN='abc def' deploy", false, "", false},
		{"ls ", true, "ls", true},
		{"git", true, "", false},
		{"a|b c", false, "", false},
		{"$HOME/bin/x run", false, "", false},
	}
	for _, tc := range first {
		got, ok := nodeFirstWord(tc.command, tc.interpolated)
		if got != tc.want || ok != tc.ok {
			t.Errorf("nodeFirstWord(%q, %v) = %q/%v, want %q/%v", tc.command, tc.interpolated, got, ok, tc.want, tc.ok)
		}
	}
	if got, ok := nodeWholeProgram("/opt/My Tools/worker"); !ok || got != "/opt/My Tools/worker" {
		t.Errorf("whole program = %q/%v, want path with spaces", got, ok)
	}
	for _, bad := range []string{"", "  ", "/opt/a|b", "/opt/`worker`", "ffmpeg\n"} {
		if got, ok := nodeWholeProgram(bad); ok {
			t.Errorf("nodeWholeProgram(%q) = %q, want no program", bad, got)
		}
	}
}

func TestNodeSpawnCallsInExtractsSitesAndPrograms(t *testing.T) {
	root := t.TempDir()
	writeProfileFixture(t, filepath.Join(root, "lib.ts"), `import { execSync, execFileSync } from "node:child_process";
import * as cp from "node:child_process";
execSync("make");
export function runAll(xs) {
  // old: execSync("echo hi")
  const sep = '}';
  return xs.map((x) =>
    execSync(`+"`sleep ${x}`"+`).length);
}
export function both() { return execSync("git status") + cp.execSync("npm test"); }
export function many(
  opts: { cwd: string },
): void {
  execFileSync(
    "ffmpeg",
    ["-i", opts.cwd],
  );
  cp.spawnSync(`+"`${opts.cwd}/bin`"+`, []);
}
`)
	got := nodeSpawnCallsIn(root, "lib.ts")
	want := []nodeSpawnCall{
		{line: 3, program: "make", hasProgram: true},
		{scopes: []int{4, 7}, owner: 4, line: 8, program: "sleep", hasProgram: true},
		{scopes: []int{10}, owner: 10, line: 10, program: "git", hasProgram: true},
		{scopes: []int{10}, owner: 10, line: 10, program: "npm", hasProgram: true},
		{scopes: []int{11}, owner: 11, line: 14, program: "ffmpeg", hasProgram: true},
		{scopes: []int{11}, owner: 11, line: 18},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("spawn calls = %#v\nwant = %#v", got, want)
	}
	if line, program, ok := nodeSpawnCallSite(got, "(top level)", 1); !ok || line != 3 || program != "make" {
		t.Fatalf("top-level spawn site = %d/%q/%v, want 3/make/true", line, program, ok)
	}
}

func TestNodeSpawnCallSiteMatchesCallbacksAndRejectsMixedPrograms(t *testing.T) {
	root := t.TempDir()
	writeProfileFixture(t, filepath.Join(root, "a.js"), `import { execSync } from "node:child_process";
export function sync(xs, cold) {
  if (cold) execSync("git status");
  xs.forEach((x) => execSync(`+"`sleep ${x}`"+`));
}
export function outer() {
  function inner() { return execSync("git log"); }
  execSync("make");
  return inner();
}
export function other(x) {
  execSync(x);
}
`)
	calls := nodeSpawnCallsIn(root, "a.js")
	cases := []struct {
		name string
		line int
		ok   bool
		site int
		prog string
	}{
		{"sync", 2, false, 0, ""},
		{"outer", 6, true, 8, "make"},
		{"inner", 7, true, 7, "git"},
		{"other", 11, true, 12, ""},
	}
	for _, tc := range cases {
		line, program, ok := nodeSpawnCallSite(calls, tc.name, tc.line)
		if ok != tc.ok || line != tc.site || program != tc.prog {
			t.Errorf("spawn site for %s = %d/%q/%v, want %d/%q/%v", tc.name, line, program, ok, tc.site, tc.prog, tc.ok)
		}
	}
}

func TestNodeSpawnCallsInReadsMethodsAndAnonymousCallbacks(t *testing.T) {
	root := t.TempDir()
	writeProfileFixture(t, filepath.Join(root, "runner.js"), `class Runner {
  runAll(xs) {
    xs.forEach(function (x) {
      execSync("sleep " + x);
    });
  }
}
function wrapper(xs) {
  xs.map<string>((x) => execSync(`+"`sleep ${x}`"+`));
}
`)
	got := nodeSpawnCallsIn(root, "runner.js")
	want := []nodeSpawnCall{
		{scopes: []int{2, 3}, owner: 2, line: 4},
		{scopes: []int{8, 9}, owner: 8, line: 9, program: "sleep", hasProgram: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("spawn calls = %#v\nwant = %#v", got, want)
	}
	for _, outside := range []string{"../runner.js", "/tmp/runner.js"} {
		if calls := nodeSpawnCallsIn(root, outside); len(calls) != 0 {
			t.Errorf("outside path %q produced calls: %#v", outside, calls)
		}
	}
}
