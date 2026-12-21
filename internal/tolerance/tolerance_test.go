package tolerance

import "testing"

func TestCheckNearLineClose(t *testing.T) {
	if _, err := Check(1e-9); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckBounded(1e-5, false); err == nil {
		t.Fatal("large accepted")
	}
	if _, err := CheckBounded(1e-5, true); err != nil {
		t.Fatal(err)
	}
	if !Near(1.0, 1.0+1e-10, 1e-9) {
		t.Fatal("not near")
	}
	if Near(1.0, 1.1, 1e-9) {
		t.Fatal("far accepted")
	}
	if !LineClose("x=1.0000000001", "x=1.0", 1e-9) {
		t.Fatal("line not close")
	}
	if LineClose("x=1.0", "x=2.0", 1e-9) {
		t.Fatal("line close")
	}
}
