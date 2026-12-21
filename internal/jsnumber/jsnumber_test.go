package jsnumber

import "testing"

func TestNumberToStringAndRound(t *testing.T) {
	cases := map[float64]string{0: "0", -7.5: "-7.5", 0.1: "0.1", 1e21: "1e+21", 1e-7: "1e-7", 0.000001: "0.000001", 5e-324: "5e-324", 123456789012345680000.0: "123456789012345680000"}
	for x, want := range cases {
		if got := NumberToString(x); got != want {
			t.Errorf("%v => %s, want %s", x, got, want)
		}
	}
	if got := MathRound(-2.5); got != -2 {
		t.Errorf("round=%v", got)
	}
	if got := MathRound(-0.4); got != 0 || !signbit(got) {
		t.Errorf("round negative zero lost")
	}
}
func signbit(x float64) bool { return 1/x < 0 }
