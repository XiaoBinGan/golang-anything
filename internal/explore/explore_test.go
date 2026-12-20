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
