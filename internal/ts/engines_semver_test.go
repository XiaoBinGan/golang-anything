package ts

import "testing"

func TestSemverSatisfies(t *testing.T) {
	v, ok := ParseVersion("22.23.1")
	if !ok {
		t.Fatal("parse")
	}
	for _, r := range []string{"22", ">=22 <23", "^22.0.0", "22.23.1"} {
		if got, ok := Satisfies(v, r); !ok || !got {
			t.Errorf("%q => %v %v", r, got, ok)
		}
	}
	if got, ok := Satisfies(v, ">=23"); !ok || got {
		t.Errorf(">=23 => %v %v", got, ok)
	}
	if _, ok := Satisfies(v, "function"); ok {
		t.Fatal("bad range accepted")
	}
}
