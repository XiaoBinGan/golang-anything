package explore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunGroupsStates(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(`{"fn":"f","args":[1],"ok":2}`+"\n"+`{"fn":"f","args":[1],"ok":2}`+"\n"+`{"fn":"g","args":["x"],"error":"bad"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	states, err := Run(dir, 0)
	if err != nil || len(states) != 2 || states[0].Count != 2 {
		t.Fatalf("states=%+v err=%v", states, err)
	}
	if !strings.Contains(DOT(states), "digraph states") {
		t.Fatal("bad DOT")
	}
}

func TestRunRejectsNegativeStates(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(`{"fn":"f","args":[1],"ok":2}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(dir, -1); err == nil {
		t.Fatal("Run accepted a negative state limit")
	}
}

func TestRunSortsOutcomeForTiedCalls(t *testing.T) {
	dir := t.TempDir()
	body := `{"fn":"f","args":[1],"ok":2}` + "\n" + `{"fn":"f","args":[1],"error":"bad"}` + "\n" + `{"fn":"f","args":[1],"ok":3}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "cases.jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var first []State
	for i := 0; i < 50; i++ {
		states, err := Run(dir, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(states) != 3 {
			t.Fatalf("states = %+v", states)
		}
		if states[0].Outcome != "error:bad" || states[1].Outcome != "ok:2" || states[2].Outcome != "ok:3" {
			t.Fatalf("order is not stable by outcome: %+v", states)
		}
		if first == nil {
			first = states
			continue
		}
		for j := range states {
			if states[j] != first[j] {
				t.Fatalf("run %d differs: %+v vs %+v", i, states, first)
			}
		}
	}
}
