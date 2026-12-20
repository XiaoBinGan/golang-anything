package main

import "testing"

func TestSplitWorkload(t *testing.T) {
	pre, w := splitWorkload([]string{"--top", "5", "repo", "--", "python3", "app.py"})
	if len(pre) != 3 || len(w) != 2 || w[0] != "python3" || w[1] != "app.py" {
		t.Fatalf("pre=%v workload=%v", pre, w)
	}
	if _, w := splitWorkload([]string{"repo"}); w != nil {
		t.Fatalf("unexpected workload: %v", w)
	}
}
