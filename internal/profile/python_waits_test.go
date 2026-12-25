package profile

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

func TestPythonBlockingNamesCallsAndStaysInsideTheStandardLibrary(t *testing.T) {
	cases := []struct {
		file, name string
		stdlib     bool
		want       bool
	}{
		{"~", "<built-in method time.sleep>", false, true},
		{"~", "<built-in method select.select>", false, true},
		{"~", "<built-in method posix.waitpid>", false, true},
		{"~", "<method '__enter__' of '_thread.lock' objects>", false, true},
		{"/usr/lib/python3.12/threading.py", "wait", true, true},
		{"/usr/lib/python3.12/queue.py", "get", true, true},
		{"/usr/lib/python3.12/concurrent/futures/_base.py", "result", true, true},
		{"/usr/lib/python3.12/selectors.py", "select", true, true},
		{"/usr/lib/python3.12/socket.py", "recv_into", true, true},
		{"/usr/lib/python3.12/ssl.py", "do_handshake", true, true},
		{"/usr/lib/python3.12/multiprocessing/pool.py", "map", true, true},
		{"/repo/threading.py", "wait", false, false},
		{"/usr/lib/python3.12/threading.py", "wait", false, false},
		{"/usr/lib/python3.12/threading.py", "run", true, false},
		{"/usr/lib/python3.12/subprocess.py", "run", true, false},
	}
	for _, c := range cases {
		if got := pythonBlocking(c.file, c.name, c.stdlib); got != c.want {
			t.Errorf("pythonBlocking(%q, %q, %v) = %v, want %v", c.file, c.name, c.stdlib, got, c.want)
		}
	}
	handoff := []struct {
		file, name string
		want       bool
	}{
		{"/usr/lib/python3.12/threading.py", "start", true},
		{"/usr/lib/python3.12/concurrent/futures/thread.py", "submit", true},
		{"/usr/lib/python3.12/multiprocessing/pool.py", "apply_async", true},
		{"/usr/lib/python3.12/multiprocessing/pool.py", "get", false},
		{"/repo/threading.py", "start", false},
	}
	for _, c := range handoff {
		if got := pythonHandsOff(c.file, c.name, strings.Contains(c.file, "/usr/lib/")); got != c.want {
			t.Errorf("pythonHandsOff(%q, %q) = %v, want %v", c.file, c.name, got, c.want)
		}
	}
}

func TestPythonSleepIsMeasuredAsWaitingNotPortableWork(t *testing.T) {
	repo := t.TempDir()
	file := filepath.Join(repo, "io.py")
	rows := []pyRow{
		{File: file, Line: 3, Function: "load_all", Calls: 1, TotalS: 0.303},
		{File: "~", Line: 0, Function: "<built-in method time.sleep>", Calls: 6, SelfS: 0.303, TotalS: 0.303,
			Callers: []pyCaller{{File: file, Line: 3, Function: "load_all", Calls: 6, TotalS: 0.303}}},
		{File: file, Line: 7, Function: "crunch", Calls: 1, SelfS: 0.120, TotalS: 0.120},
	}
	summary := summarisePythonProfile(rows, repo, 450)
	byName := map[string]Hot{}
	for _, h := range summary.Hot {
		byName[h.Function] = h
	}
	load := byName["load_all"]
	if load.BlockedPct == nil || !near(*load.BlockedPct, 100) {
		t.Fatalf("sleeping function blocked_pct = %v, want 100", load.BlockedPct)
	}
	if load.ChildPct == nil || !near(*load.ChildPct, 100) || !load.MostlyBlocked() {
		t.Fatalf("sleeping function child_pct = %v, blocked=%v", load.ChildPct, load.MostlyBlocked())
	}
	if !near(load.TotalPct, 100*303.0/450.0) {
		t.Fatalf("sleeping function total_pct = %v, want share of the wall run", load.TotalPct)
	}
	if load.ChildPct != nil && summary.ChildPct != 0 {
		t.Fatalf("a sleep is not a child-process wait: report child_pct = %v", summary.ChildPct)
	}
	crunch := byName["crunch"]
	if crunch.MostlyBlocked() || crunch.ChildPct != nil {
		t.Fatalf("CPU function was marked as waiting: %+v", crunch)
	}
}

func TestPythonPoolMapCountsOnlyTheWaitForResults(t *testing.T) {
	const pool = "/usr/lib/python3.12/multiprocessing/pool.py"
	for _, waited := range []float64{0, 2, 96} {
		repo := t.TempDir()
		user := filepath.Join(repo, "app.py")
		rows := []pyRow{
			{File: user, Line: 1, Function: "dispatch", TotalS: 0.101},
			{File: pool, Line: 15, Function: "map", Stdlib: true, TotalS: 0.100,
				Callers: []pyCaller{{File: user, Line: 1, Function: "dispatch", TotalS: 0.100}}},
			{File: pool, Line: 30, Function: "get", Stdlib: true, TotalS: (waited + 50) / 1000,
				Callers: []pyCaller{
					{File: pool, Line: 15, Function: "map", TotalS: waited / 1000},
					{File: pool, Line: 22, Function: "starmap", TotalS: 0.050},
				}},
		}
		summary := summarisePythonProfile(rows, repo, 0)
		var dispatch *Hot
		for i := range summary.Hot {
			if summary.Hot[i].Function == "dispatch" {
				dispatch = &summary.Hot[i]
			}
		}
		if dispatch == nil || !near(dispatch.blockedMS, waited) {
			t.Fatalf("waited %.0f ms: dispatch blocked = %+v, want %.0f ms", waited, dispatch, waited)
		}
	}
}

func TestPythonSharedPoolMapMarksOnlyTheUncertainCallerForSeparateProfiling(t *testing.T) {
	repo := t.TempDir()
	user := filepath.Join(repo, "app.py")
	const pool = "/usr/lib/python3.12/multiprocessing/pool.py"
	rows := []pyRow{
		{File: user, Line: 1, Function: "small", TotalS: 0.040},
		{File: user, Line: 2, Function: "large", TotalS: 0.120},
		{File: pool, Line: 15, Function: "map", Stdlib: true, TotalS: 0.160,
			Callers: []pyCaller{
				{File: user, Line: 1, Function: "small", TotalS: 0.040},
				{File: user, Line: 2, Function: "large", TotalS: 0.120},
			}},
		{File: pool, Line: 30, Function: "get", Stdlib: true, TotalS: 0.120,
			Callers: []pyCaller{{File: pool, Line: 15, Function: "map", TotalS: 0.120}}},
	}
	summary := summarisePythonProfile(rows, repo, 0.160)
	byName := map[string]Hot{}
	for _, h := range summary.Hot {
		byName[h.Function] = h
	}
	small, large := byName["small"], byName["large"]
	if !near(small.blockedMS, 0) || !near(small.uncertainPoolMS, 40) {
		t.Fatalf("small caller blocked/uncertain = %v/%v, want 0/40", small.blockedMS, small.uncertainPoolMS)
	}
	if !near(large.blockedMS, 80) || !near(large.uncertainPoolMS, 40) {
		t.Fatalf("large caller blocked/uncertain = %v/%v, want 80/40", large.blockedMS, large.uncertainPoolMS)
	}
	unit := analyze.Unit{ID: "app.py", Files: []string{"app.py"}, Status: "ready", Bridgeable: 2,
		Exports: []analyze.Export{{Name: "small", Line: 1}, {Name: "large", Line: 2}}}
	byFile := map[string]analyze.Unit{"app.py": unit}
	largeAdvice := profileAdviceWithRun(byFile, unit, &large, false, 160, true)
	if !strings.Contains(largeAdvice, "spent waiting") || large.ProfileSeparately || !large.MostlyWaits() {
		t.Fatalf("large caller advice = %q, separate=%v", largeAdvice, large.ProfileSeparately)
	}
	smallAdvice := profileAdviceWithRun(byFile, unit, &small, false, 160, true)
	if !small.ProfileSeparately || !strings.Contains(smallAdvice, "Profile this caller separately") {
		t.Fatalf("small caller advice = %q, separate=%v", smallAdvice, small.ProfileSeparately)
	}
}

func TestPythonPoolUncertaintyDefersOnlyWhenItCanChangeTheMajority(t *testing.T) {
	unit := analyze.Unit{ID: "lib.py", Files: []string{"lib.py"}, Status: "ready", Bridgeable: 2,
		Exports: []analyze.Export{{Name: "dispatch", Line: 1}}}
	byFile := map[string]analyze.Unit{"lib.py": unit}
	for _, tc := range []struct {
		uncertain float64
		deferPort bool
	}{{9, false}, {10, true}, {60, true}} {
		h := Hot{Function: "dispatch", File: "lib.py", Line: 1, TotalMS: 100, TotalPct: 62.5,
			blockedMS: 40, uncertainPoolMS: tc.uncertain}
		pct := 40.0
		h.BlockedPct, h.ChildPct = &pct, &pct
		advice := profileAdviceWithRun(byFile, unit, &h, false, 160, true)
		if h.ProfileSeparately != tc.deferPort {
			t.Errorf("uncertain %.0f: separate=%v advice=%q", tc.uncertain, h.ProfileSeparately, advice)
		}
		if got := strings.Contains(advice, "Profile this caller separately"); got != tc.deferPort {
			t.Errorf("uncertain %.0f: advice=%q, separate mention=%v", tc.uncertain, advice, got)
		}
	}
}

func TestPythonChildWaitsComeOnlyFromTheInterpreterStandardLibrary(t *testing.T) {
	repo := t.TempDir()
	app := filepath.Join(repo, "app.py")
	fake := "/usr/lib/python3.12/site-packages/runner/subprocess.py"
	lib := "/usr/lib/python3.12/site-packages/sched/jobs.py"
	sp := "/usr/lib/python3.12/subprocess.py"
	rows := []pyRow{
		{File: app, Line: 1, Function: "crunch", TotalS: 0.050, SelfS: 0.050},
		{File: fake, Line: 1, Function: "run", TotalS: 0.045, SelfS: 0.045, Stdlib: false,
			Callers: []pyCaller{{File: app, Line: 1, Function: "crunch", TotalS: 0.045}}},
		{File: lib, Line: 1, Function: "job", TotalS: 0.020, SelfS: 0.020},
		{File: sp, Line: 1, Function: "run", TotalS: 0.020, SelfS: 0.020, Stdlib: true,
			Callers: []pyCaller{{File: lib, Line: 1, Function: "job", TotalS: 0.020}}},
	}
	summary := summarisePythonProfile(rows, repo, 0.350)
	var crunch *Hot
	for i := range summary.Hot {
		if summary.Hot[i].File == "app.py" && summary.Hot[i].Function == "crunch" {
			crunch = &summary.Hot[i]
		}
	}
	if crunch == nil || crunch.spawnMS != 0 || crunch.waitsMS != 0 {
		t.Fatalf("a dependency subprocess.py must not be treated as the stdlib: %+v", crunch)
	}
	if !near(summary.UnownedMS, 20) {
		t.Fatalf("unowned stdlib wait = %v, want 20 ms", summary.UnownedMS)
	}
}

func TestPythonSharedHelpersAndRecursionDoNotConfirmWaits(t *testing.T) {
	repo := t.TempDir()
	app := filepath.Join(repo, "app.py")
	sp := "/usr/lib/python3.12/subprocess.py"
	rows := []pyRow{
		{File: app, Line: 1, Function: "<module>", TotalS: 0.400},
		{File: app, Line: 1, Function: "parse", TotalS: 0.080,
			Callers: []pyCaller{{File: app, Line: 1, Function: "<module>", TotalS: 0.080}}},
		{File: app, Line: 1, Function: "fetch", TotalS: 0.080,
			Callers: []pyCaller{{File: app, Line: 1, Function: "<module>", TotalS: 0.080}}},
		{File: app, Line: 1, Function: "helper", TotalS: 0.160,
			Callers: []pyCaller{
				{File: app, Line: 1, Function: "parse", TotalS: 0.080},
				{File: app, Line: 1, Function: "fetch", TotalS: 0.080},
			}},
		{File: sp, Line: 506, Function: "run", TotalS: 0.080, Stdlib: true,
			Callers: []pyCaller{{File: app, Line: 1, Function: "helper", TotalS: 0.080}}},
	}
	summary := summarisePythonProfile(rows, repo, 0)
	waits := map[string]float64{}
	for _, h := range summary.Hot {
		waits[h.Function] = h.waitsMS
	}
	if !near(waits["helper"], 80) || !near(waits["parse"], 0) || !near(waits["fetch"], 0) {
		t.Fatalf("shared helper waits = %+v, want helper 80 and callers 0", waits)
	}

	rows = []pyRow{
		{File: app, Line: 1, Function: "<module>", TotalS: 0.200},
		{File: app, Line: 1, Function: "a", TotalS: 0.100,
			Callers: []pyCaller{
				{File: app, Line: 1, Function: "<module>", TotalS: 0.100},
				{File: app, Line: 1, Function: "b", TotalS: 0.030},
			}},
		{File: app, Line: 1, Function: "b", TotalS: 0.080,
			Callers: []pyCaller{{File: app, Line: 1, Function: "a", TotalS: 0.080}}},
		{File: sp, Line: 506, Function: "run", TotalS: 0.060, Stdlib: true,
			Callers: []pyCaller{{File: app, Line: 1, Function: "a", TotalS: 0.060}}},
	}
	summary = summarisePythonProfile(rows, repo, 0)
	waits = map[string]float64{}
	for _, h := range summary.Hot {
		waits[h.Function] = h.waitsMS
	}
	if !near(waits["a"], 60) || !near(waits["b"], 0) {
		t.Fatalf("recursive waits a/b = %v/%v, want 60/0", waits["a"], waits["b"])
	}
}

func TestPythonHandOffDefersProfiling(t *testing.T) {
	repo := t.TempDir()
	app := filepath.Join(repo, "app.py")
	th := "/usr/lib/python3.12/concurrent/futures/thread.py"
	rows := []pyRow{
		{File: app, Line: 1, Function: "dispatch", TotalS: 0.100},
		{File: th, Line: 1, Function: "submit", Stdlib: true, TotalS: 0.080,
			Callers: []pyCaller{{File: app, Line: 1, Function: "dispatch", TotalS: 0.100}}},
	}
	summary := summarisePythonProfile(rows, repo, 0.160)
	unit := analyze.Unit{ID: "app.py", Files: []string{"app.py"}, Status: "ready", Bridgeable: 2,
		Exports: []analyze.Export{{Name: "dispatch", Line: 1}}}
	h := summary.Hot[0]
	advice := profileAdviceWithRun(map[string]analyze.Unit{"app.py": unit}, unit, &h, false, 160, true)
	if !h.ProfileSeparately || !strings.Contains(advice, "handing work to threads or a pool") {
		t.Fatalf("hand-off advice = %q, separate=%v", advice, h.ProfileSeparately)
	}
}

func TestPythonSpawnCallsAndTheirPrograms(t *testing.T) {
	src := "import os\nimport subprocess as sp\nfrom subprocess import check_output as co\n\n" +
		"sp.run([\"make\"])\n\n" +
		"def run_all(\n    n: int,\n) -> None:\n    \"\"\"e.g. sp.run([\"echo\"])\"\"\"\n    " +
		"sp.run(\n        [\"git\", \"status\"],\n    )\n\n\n" +
		"@cache\ndef shell():\n    os.system(\"\"\"sleep 0.1\"\"\")\n    co(args=(\"ls\", \"-l\"))\n    " +
		"sp.check_call(f\"{tool} run\")\n    sp.Popen(f\"tar {flags}\")\n    " +
		"other.run(\"nope\")\n    run(\"not imported\")\n"
	type summaryCall struct {
		scopes  []int
		line    int
		program string
		hasProg bool
	}
	var got []summaryCall
	for _, c := range pythonSpawnCalls(src) {
		sc := summaryCall{scopes: c.scopes, line: c.line}
		if c.program != nil {
			sc.program, sc.hasProg = *c.program, true
		}
		got = append(got, sc)
	}
	want := []summaryCall{
		{[]int{}, 5, "make", true},
		{[]int{7}, 11, "git", true},
		{[]int{16}, 18, "sleep", true},
		{[]int{16}, 19, "ls", true},
		{[]int{16}, 20, "", false},
		{[]int{16}, 21, "tar", true},
	}
	if len(got) != len(want) {
		t.Fatalf("calls = %+v, want %+v", got, want)
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("call %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestPythonSpawnSiteMatchesTheMeasuredFunction(t *testing.T) {
	root := t.TempDir()
	tool := "import os, subprocess\n\nsubprocess.run([\"make\"])\n\n" +
		"def same():\n    subprocess.run([\"git\", \"fetch\"])\n    subprocess.check_output([\"git\", \"log\"])\n\n" +
		"def mixed(x):\n    os.system(\"make\")\n    subprocess.run(x)\n\n" +
		"def other(p):\n    return p.check_output()\n"
	if err := os.WriteFile(filepath.Join(root, "tool.py"), []byte(tool), 0o644); err != nil {
		t.Fatal(err)
	}
	calls := pythonSpawnSites(root, "tool.py")
	site := func(name string, line int) (int, string, bool) {
		l, p, ok := profileSpawnSite(calls, name, line)
		if p == nil {
			return l, "", ok
		}
		return l, *p, ok
	}
	if l, p, ok := site("<module>", 1); !ok || l != 3 || p != "make" {
		t.Errorf("top-level site = %d %q %v", l, p, ok)
	}
	if l, p, ok := site("same", 5); !ok || l != 6 || p != "git" {
		t.Errorf("same-program site = %d %q %v", l, p, ok)
	}
	if _, _, ok := site("mixed", 9); ok {
		t.Error("two calls with different programs must not name one site")
	}
	if _, _, ok := site("other", 13); ok {
		t.Error("p.check_output() is not subprocess.check_output")
	}
}

func TestRunProfilesPythonSleepAndChildProcesses(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	repo := t.TempDir()
	script := `import subprocess
import time


def fetch():
    subprocess.run(["sleep", "0.12"], check=True)


def nap():
    time.sleep(0.12)


def crunch():
    return sum(range(200000))


fetch()
nap()
crunch()
`
	if err := os.WriteFile(filepath.Join(repo, "workload.py"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(Options{Repo: repo, Command: []string{"python3", "workload.py"}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.TotalMS <= 0 || rep.Seconds <= 0 {
		t.Fatalf("live report has no wall run: total_ms=%v seconds=%v", rep.TotalMS, rep.Seconds)
	}
	byName := map[string]Hot{}
	for _, h := range rep.Hot {
		byName[h.Function] = h
	}
	fetch, nap := byName["fetch"], byName["nap"]
	if fetch.ChildPct == nil || *fetch.ChildPct < 50 {
		t.Fatalf("fetch wait share = %v\n%+v", fetch.ChildPct, fetch)
	}
	if nap.BlockedPct == nil || *nap.BlockedPct < 50 || nap.ChildPct == nil || *nap.ChildPct < 50 {
		t.Fatalf("nap blocked/child = %v/%v\n%+v", nap.BlockedPct, nap.ChildPct, nap)
	}
	if !strings.Contains(fetch.Advice, "waits on child processes") {
		t.Fatalf("fetch advice = %q", fetch.Advice)
	}
	if !strings.Contains(nap.Advice, "spent waiting") || strings.Contains(nap.Advice, "waits on child processes") {
		t.Fatalf("nap advice = %q", nap.Advice)
	}
	if len(rep.ChildProcesses) == 0 || rep.ChildProcesses[0].Command != "sleep" {
		t.Fatalf("child process sites = %+v", rep.ChildProcesses)
	}
	if md := rep.Markdown(); !strings.Contains(md, "| Command | Called from | Time |") ||
		!strings.Contains(md, "| `sleep` | `fetch` (") {
		t.Fatalf("Markdown does not name the measured child site:\n%s", md)
	}
	if rep.ChildPct < 1 {
		t.Fatalf("report child_pct = %v, want the subprocess wait", rep.ChildPct)
	}
	if byName["crunch"].Ceiling == nil {
		t.Fatal("working function lost its Amdahl ceiling")
	}
	if fetch.ChildPct != nil && *fetch.ChildPct >= 100 && fetch.Ceiling != nil {
		t.Fatalf("a fully waiting function kept a movable-work ceiling: %v", *fetch.Ceiling)
	}
}

func TestRunProfilesPythonLockAndBlockedRead(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	repo := t.TempDir()
	script := `import socket
import threading


def contend():
    lock = threading.Lock()
    lock.acquire()
    lock.acquire(timeout=0.10)
    lock.release()


def blocked_read():
    a, b = socket.socketpair()
    a.settimeout(0.10)
    try:
        a.recv(1)
    except TimeoutError:
        pass
    a.close()
    b.close()


contend()
blocked_read()
`
	if err := os.WriteFile(filepath.Join(repo, "waiting.py"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(Options{Repo: repo, Command: []string{"python3", "waiting.py"}})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Hot{}
	for _, h := range rep.Hot {
		byName[h.Function] = h
	}
	for _, name := range []string{"contend", "blocked_read"} {
		h, ok := byName[name]
		if !ok {
			t.Fatalf("missing %s in %+v", name, rep.Hot)
		}
		if h.BlockedPct == nil || *h.BlockedPct < 50 {
			t.Fatalf("%s measured blocked_pct = %v, want a measured lock/read wait", name, h.BlockedPct)
		}
		if !strings.Contains(h.Advice, "spent waiting") {
			t.Fatalf("%s advice = %q", name, h.Advice)
		}
	}
}
