package analyze

import "testing"

func TestAdviceAndNext(t *testing.T) {
	if Advice(CheckClockOrRandom) == "" || Advice(CheckMutation) == "" {
		t.Fatal("missing advice")
	}
	n := Next{About: "unit x", Why: "higher readiness", LookAt: []string{"x.ts:1"}}
	if FormatNext(n) != "unit x: higher readiness" {
		t.Fatalf("got=%q", FormatNext(n))
	}
}
