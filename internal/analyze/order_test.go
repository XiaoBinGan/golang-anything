package analyze

import "testing"

func TestOrderConstants(t *testing.T) {
	if ActionRecord != "record" || ActionReview != "review" || ActionDefer != "defer" {
		t.Fatal("actions")
	}
	if CheckClockOrRandom != "clock-or-random" || CheckNameCollision != "name-collision" {
		t.Fatal("checks")
	}
	p := Plan{Action: ActionRecord, RuntimeWave: 2, RuntimeDependencies: []string{"a"}, Checks: []Evidence{{Kind: CheckState, Unit: "a"}}}
	if p.Action != ActionRecord || len(p.Checks) != 1 {
		t.Fatalf("plan=%+v", p)
	}
}
