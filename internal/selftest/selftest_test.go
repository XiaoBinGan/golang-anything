package selftest

import "testing"

func TestRunAllTrue(t *testing.T) {
	for _, r := range Run() {
		if !r.OK {
			t.Fatalf("selftest failed: %+v", r)
		}
	}
}
