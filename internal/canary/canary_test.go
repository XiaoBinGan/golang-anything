package canary

import "testing"

func TestPlant(t *testing.T) {
	lines := []string{`{"fn":"grade","args":[95],"ok":"excellent"}`, `{"fn":"grade","args":[10],"ok":"failing"}`, `{"fn":"other","args":[10],"ok":"elsewhere"}`}
	got, changed, n, uncovered := Plant(join(lines), 0, nil)
	if len(changed) != 3 || n != 2 || uncovered != 0 {
		t.Fatalf("changed=%v n=%d unc=%d lines=%v", changed, n, uncovered, got)
	}
	if got[0] == lines[0] || got[1] == lines[1] {
		t.Fatal("answers not swapped")
	}
	unchanged := []string{`{"fn":"none","args":[1],"ok":null}`, `{"fn":"throws","args":[1],"error":"no"}`}
	_, ch, n, unc := Plant(join(unchanged), 0, nil)
	if len(ch) != 0 || n != 0 || unc != 2 {
		t.Fatalf("ch=%v n=%d unc=%d", ch, n, unc)
	}
}
func join(s []string) string {
	var b string
	for i, x := range s {
		if i > 0 {
			b += "\n"
		}
		b += x
	}
	return b
}
