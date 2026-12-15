package profile

import "testing"

func TestIsPythonWorkload(t *testing.T) {
	cases := []struct {
		command []string
		script  string
		ok      bool
	}{
		{[]string{"python3", "workload.py", "--n", "3"}, "workload.py", true},
		{[]string{"python", "w.py"}, "w.py", true},
		{[]string{"/usr/bin/python3", "x.py"}, "x.py", true},
		{[]string{"workload.py", "a"}, "workload.py", true},
		{[]string{"node", "workload.js"}, "", false},
		{[]string{"python3", "-m", "pytest"}, "", false},
	}
	for _, c := range cases {
		script, _, ok := isPythonWorkload(c.command)
		if ok != c.ok || script != c.script {
			t.Errorf("isPythonWorkload(%v) = (%q, %v), want (%q, %v)", c.command, script, ok, c.script, c.ok)
		}
	}
}

func TestSummarisePythonKeepsSelfTimeAndRepoOnly(t *testing.T) {
	repo := t.TempDir()
	rows := []pyRow{
		{File: repo + "/src/m.py", Line: 10, Function: "hot", SelfS: 0.75},
		{File: repo + "/src/m.py", Line: 10, Function: "hot", SelfS: 0.25},
		{File: "/usr/lib/python3.14/os.py", Line: 1, Function: "join", SelfS: 1.0},
	}
	hot, samples := summarisePython(rows, repo)
	if samples != 3 {
		t.Fatalf("samples = %d, want 3", samples)
	}
	if len(hot) != 1 || hot[0].Function != "hot" || hot[0].Share != 50 {
		t.Fatalf("hot = %+v, want one repo function at 50%%", hot)
	}
	if hot[0].Line != 10 || hot[0].SelfMS != 1000 {
		t.Errorf("hot line/self = %d/%v, want 10/1000", hot[0].Line, hot[0].SelfMS)
	}
}
