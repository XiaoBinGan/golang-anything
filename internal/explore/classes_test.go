package explore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func classFixture(t *testing.T, casesBody string) string {
	t.Helper()
	dir := t.TempDir()
	manifest := `{"unit":"src/counter.ts","classes":[{"name":"Counter"},{"name":"Empty"}]}`
	if err := os.WriteFile(filepath.Join(dir, "golang-anything.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(casesBody), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestGraphsBuildsRecordedStateMachineAndSequences(t *testing.T) {
	body := strings.Join([]string{
		`{"class":"Counter","ctor":[0],"calls":[{"method":"inc","args":[1]},{"method":"get","args":[]}],"results":[{"ok":null},{"ok":1},{"ok":1}],"state":{"x":1}}`,
		`{"class":"Counter","ctor":[0],"calls":[{"method":"inc","args":[1]},{"method":"get","args":[]}],"results":[{"ok":null},{"ok":1},{"ok":1}],"state":{"x":1}}`,
		`{"class":"Counter","ctor":[1],"calls":[{"method":"inc","args":[2]}],"results":[{"ok":null},{"error":"boom"}]}`,
	}, "\n") + "\n"
	graphs, err := Graphs(classFixture(t, body), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(graphs) != 2 || graphs[0].Class != "Counter" || graphs[1].Class != "Empty" {
		t.Fatalf("graphs=%+v", graphs)
	}
	g := graphs[0]
	if g.Scenarios != 3 || len(g.Ctors) != 2 || len(g.Calls) != 3 {
		t.Fatalf("graph header=%+v", g)
	}
	if len(g.States) != 5 || len(g.Transitions) != 3 || g.Deepest != 2 {
		t.Fatalf("graph states=%d transitions=%d deepest=%d", len(g.States), len(g.Transitions), g.Deepest)
	}
	if g.States[0].Count != 2 {
		t.Fatalf("shared constructor state count=%d, want 2", g.States[0].Count)
	}
	last := g.States[len(g.States)-1]
	if last.Failed == nil {
		t.Fatalf("failed state did not keep its failure: %+v", last)
	}
	foundFields := false
	for _, state := range g.States {
		if state.Fields != nil {
			foundFields = true
			break
		}
	}
	if !foundFields {
		t.Fatalf("successful final state lost its fields: %+v", g.States)
	}
	seqs := Shortest(g)
	if len(seqs) != len(g.States) {
		t.Fatalf("sequences=%d states=%d", len(seqs), len(g.States))
	}
	found := false
	for _, seq := range seqs {
		if len(seq.Steps) == 2 && seq.Steps[0].Method == "inc" && seq.Steps[1].Method == "get" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no shortest sequence for inc -> get: %+v", seqs)
	}
	dot := GraphDOT(g)
	for _, want := range []string{"digraph states", "Counter", "inc[1]", "get[]", "FAILED"} {
		if !strings.Contains(dot, want) {
			t.Errorf("DOT missing %q:\n%s", want, dot)
		}
	}
	if !strings.Contains(SummaryLine(g), "5 states") || !strings.Contains(GraphsDOT(graphs), "subgraph cluster_1") {
		t.Fatalf("summary or multi-graph DOT is incomplete")
	}
}

func TestGraphsHonorsStateLimitAndKeepsOrderStable(t *testing.T) {
	body := `{"class":"Counter","ctor":[0],"calls":[{"method":"inc","args":[1]}],"results":[{"ok":null},{"ok":1}]}` + "\n"
	dir := classFixture(t, body)
	first, err := Graphs(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(first[0].States) != 2 || len(first[0].Transitions) != 1 {
		t.Fatalf("limited graph=%+v", first[0])
	}
	for i := 0; i < 20; i++ {
		got, err := Graphs(dir, 2)
		if err != nil {
			t.Fatal(err)
		}
		if len(got[0].States) != 2 || got[0].States[0].ID != 0 || got[0].States[1].ID != 1 || got[0].Transitions[0].From != 0 {
			t.Fatalf("run %d changed graph: %+v", i, got[0])
		}
		if seqs := Shortest(got[0]); len(seqs) != 2 || len(seqs[1].Steps) != 1 || seqs[1].Steps[0].Method != "inc" {
			t.Fatalf("run %d changed sequences: %+v", i, seqs)
		}
	}
	if _, err := Graphs(dir, -1); err == nil {
		t.Fatal("negative state limit accepted")
	}
}
