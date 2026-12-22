package profile

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestIsPythonWorkload(t *testing.T) {
	cases := []struct {
		command []string
		script  string
		args    []string
		ok      bool
	}{
		{[]string{"python3", "workload.py", "--n", "3"}, "workload.py", []string{"--n", "3"}, true},
		{[]string{"python", "w.py"}, "w.py", nil, true},
		{[]string{"/usr/bin/python3", "x.py"}, "x.py", nil, true},
		{[]string{"workload.py", "a"}, "workload.py", []string{"a"}, true},
		{[]string{"node", "workload.js"}, "", nil, false},
		{[]string{"python3", "-m", "pytest"}, "-m", []string{"pytest"}, true},
		{[]string{"python3", "-m", "pkg.mod", "--n", "3"}, "-m", []string{"pkg.mod", "--n", "3"}, true},
		{[]string{"python3.14", "-m", "pkg"}, "-m", []string{"pkg"}, true},
		{[]string{"python3", "-m"}, "", nil, false},
		{[]string{"python3", "-m", "-x"}, "", nil, false},
		{[]string{"node", "-m", "pkg"}, "", nil, false},
	}
	for _, c := range cases {
		script, args, ok := isPythonWorkload(c.command)
		if ok != c.ok || script != c.script || !slices.Equal(args, c.args) {
			t.Errorf("isPythonWorkload(%v) = (%q, %v, %v), want (%q, %v, %v)", c.command, script, args, ok, c.script, c.args, c.ok)
		}
	}
}

func TestDecodePythonProfileAcceptsLegacyAndWrappedRows(t *testing.T) {
	legacy, err := decodePythonProfile([]byte(`[{"file":"a.py","line":1,"function":"f","calls":2,"self_s":1}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(legacy.Rows) != 1 || legacy.Rows[0].Function != "f" || legacy.Graph != nil {
		t.Fatalf("legacy rows = %+v", legacy)
	}
	wrapped, err := decodePythonProfile([]byte(`{"rows":[{"file":"a.py","line":1,"function":"f","calls":2,"self_s":1,"total_s":2}],"graph":{"nodes":[],"edges":[],"greenlet":false}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(wrapped.Rows) != 1 || wrapped.Rows[0].TotalS != 2 || wrapped.Graph == nil {
		t.Fatalf("wrapped rows = %+v", wrapped)
	}
	if _, err := decodePythonProfile([]byte(`{"graph":{"nodes":[],"edges":[]}}`)); err == nil {
		t.Fatal("an object without rows must be rejected")
	}
}

func TestSummarisePythonKeepsSelfTimeAndRepoOnly(t *testing.T) {
	repo := t.TempDir()
	rows := []pyRow{
		{File: repo + "/src/m.py", Line: 10, Function: "hot", Calls: 3, SelfS: 0.75, TotalS: 1.5, Callers: []pyCaller{
			{File: repo + "/src/m.py", Line: 1, Function: "main", Calls: 1, TotalS: 1.0},
			{File: "/usr/lib/python3.14/os.py", Line: 1, Function: "join", Calls: 1, TotalS: 0.1},
		}},
		{File: repo + "/src/m.py", Line: 10, Function: "hot", Calls: 2, SelfS: 0.25, TotalS: 0.5, Callers: []pyCaller{
			{File: repo + "/src/m.py", Line: 1, Function: "main", Calls: 2, TotalS: 0.5},
		}},
		{File: "/usr/lib/python3.14/os.py", Line: 1, Function: "join", Calls: 1, SelfS: 1.0},
	}
	hot, samples := summarisePython(rows, repo)
	if samples != 3 {
		t.Fatalf("samples = %d, want 3", samples)
	}
	if len(hot) != 1 || hot[0].Function != "hot" || hot[0].Share != 50 {
		t.Fatalf("hot = %+v, want one repo function at 50%%", hot)
	}
	if hot[0].Line != 10 || hot[0].SelfMS != 1000 || hot[0].TotalMS != 2000 || hot[0].Calls != 5 {
		t.Errorf("hot line/self/total/calls = %d/%v/%v/%d, want 10/1000/2000/5", hot[0].Line, hot[0].SelfMS, hot[0].TotalMS, hot[0].Calls)
	}
	if len(hot[0].Callers) != 1 {
		t.Fatalf("callers = %+v, want only the repository caller", hot[0].Callers)
	}
	caller := hot[0].Callers[0]
	if caller.Function != "main" || caller.File != "src/m.py" || caller.Line != 1 || caller.Calls != 3 || math.Abs(caller.TotalMS-1500) > 0.001 {
		t.Errorf("caller = %+v, want main at src/m.py:1 with 3 calls and 1500 ms", caller)
	}
}

func TestSummarisePythonKeepsLegacyRowsWithoutInclusiveTime(t *testing.T) {
	repo := t.TempDir()
	rows := []pyRow{{File: "src/work.py", Line: 4, Function: "run", Calls: 2, SelfS: 0.2}}
	hot, _ := summarisePython(rows, repo)
	if len(hot) != 1 || hot[0].File != "src/work.py" || hot[0].TotalMS != 0 || hot[0].Calls != 2 {
		t.Fatalf("legacy row should use its relative repository path and leave inclusive time unset: %+v", hot)
	}
}

func TestRunProfilesPythonScriptWithSiblingImport(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	repo := t.TempDir()
	helper := "def bump(n):\n    return n + 1\n"
	workload := `import helper


def run():
    total = 0
    for i in range(10000):
        total += helper.bump(i)
    return total


run()
`
	if err := os.WriteFile(filepath.Join(repo, "helper.py"), []byte(helper), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "workload.py"), []byte(workload), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(Options{Repo: repo, Command: []string{"python3", "workload.py"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rep.Hot {
		if h.Function != "bump" {
			continue
		}
		if h.File != "helper.py" || h.Calls < 10000 {
			t.Fatalf("bump = %+v, want helper.py with 10000 calls", h)
		}
		for _, c := range h.Callers {
			if c.Function == "run" && c.File == "workload.py" && c.Calls >= 10000 {
				return
			}
		}
		t.Fatalf("bump callers = %+v, want run from workload.py with 10000 calls", h.Callers)
	}
	t.Fatalf("script workload produced no bump row: %+v", rep.Hot)
}

func TestRunProfilesPythonModuleAndCarriesCallers(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not on PATH")
	}
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "__init__.py"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	source := `def helper(n):
    return n + 1


def main():
    total = 0
    for i in range(20000):
        total += helper(i)
    return total


if __name__ == "__main__":
    main()
`
	if err := os.WriteFile(filepath.Join(repo, "pkg", "__main__.py"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(Options{Repo: repo, Command: []string{"python3", "-m", "pkg"}})
	if err != nil {
		t.Fatal(err)
	}
	var helper *Hot
	for i := range rep.Hot {
		if rep.Hot[i].Function == "helper" {
			helper = &rep.Hot[i]
			break
		}
	}
	if helper == nil {
		t.Fatalf("python module workload produced no helper row: %+v", rep.Hot)
	}
	if helper.File != "pkg/__main__.py" || helper.Calls < 20000 || helper.TotalMS < helper.SelfMS {
		t.Errorf("helper = %+v, want pkg/__main__.py, 20000 calls, and inclusive >= self time", helper)
	}
	var main *Caller
	for i := range helper.Callers {
		if helper.Callers[i].Function == "main" {
			main = &helper.Callers[i]
			break
		}
	}
	if main == nil || main.File != "pkg/__main__.py" || main.Calls < 20000 {
		t.Errorf("helper callers = %+v, want main from pkg/__main__.py with 20000 calls", helper.Callers)
	}
	if rep.Nesting == nil {
		t.Fatal("a Python profile should report nesting provenance")
	}
	if rep.Nesting.Status == nestingComplete {
		found := false
		for _, above := range helper.Above {
			if above.Function == "main" && above.File == "pkg/__main__.py" {
				found = true
			}
		}
		if !found {
			t.Errorf("complete nesting should place helper under hot main: %+v", helper.Above)
		}
	} else if rep.Nesting.Reason == "" {
		t.Errorf("unknown nesting must say why: %+v", rep.Nesting)
	}
}
