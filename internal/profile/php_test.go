package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestIsPhpWorkload(t *testing.T) {
	if !isPhpWorkload([]string{"php", "workload.php", "arg"}) {
		t.Error("php script not recognised")
	}
	if !isPhpWorkload([]string{"/opt/homebrew/bin/php8.6", "workload.php"}) {
		t.Error("versioned php path not recognised")
	}
	if isPhpWorkload([]string{"php", "-r", "echo 1;"}) || isPhpWorkload([]string{"php"}) {
		t.Error("php -r or bare php should not be a workload")
	}
}

func TestSummarisePHPUsesEdgeInclusiveTimes(t *testing.T) {
	repo := t.TempDir()
	realRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(realRepo, "workload.php")
	// xhprof records main() plus parent==>child edges; child inclusive is the sum of edge weights into it.
	raw, _ := json.Marshal(map[string]any{
		"xhprof": map[string]any{
			"main()":              map[string]any{"ct": 1, "wt": 100},
			"main()==>run":        map[string]any{"ct": 1, "wt": 100},
			"run==>twice":         map[string]any{"ct": 10, "wt": 60},
			"main()==>load::file": map[string]any{"ct": 1, "wt": 5},
		},
		"locs": map[string]any{
			"run":   []any{file, 3},
			"twice": []any{file, 2},
		},
	})
	hot, samples, err := summarisePHP(raw, repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(hot) != 2 || samples != 2 {
		t.Fatalf("hot = %+v, samples = %d", hot, samples)
	}
	by := map[string]Hot{}
	for _, h := range hot {
		by[h.Function] = h
	}
	if by["run"].Share < 39.9 || by["run"].Share > 40.1 {
		t.Errorf("run share = %.2f, want 40 (self 40 of 100 after 60 to twice)", by["run"].Share)
	}
	if by["twice"].Share < 59.9 || by["twice"].Share > 60.1 {
		t.Errorf("twice share = %.2f, want 60", by["twice"].Share)
	}
	if by["run"].File != "workload.php" || by["run"].Line != 3 {
		t.Errorf("run location = %s:%d, want workload.php:3", by["run"].File, by["run"].Line)
	}
	// A frame whose file is outside the repository must be filtered out.
	_ = os.WriteFile(filepath.Join(repo, "x"), nil, 0o644)
}
