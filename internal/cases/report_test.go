package cases

import "testing"

func TestSummarizeAndMinimize(t *testing.T) {
	list := []Case{
		{Fn: "f", Args: []any{float64(1)}, Ok: float64(2)},
		{Fn: "f", Args: []any{float64(1)}, Ok: float64(2)},
		{Fn: "g", Args: []any{"x"}, Err: "ValueError: bad"},
	}
	s := Summarize(list, true)
	if len(s) != 2 || s[0].Fn != "f" || s[0].Cases != 2 || s[1].Errors != 1 || s[1].TopErrors[0].Message != "ValueError" {
		t.Fatalf("summaries = %+v", s)
	}
	kept, dropped := Minimize(list)
	if len(kept) != 2 || len(dropped) != 1 {
		t.Fatalf("minimize kept=%d dropped=%d", len(kept), len(dropped))
	}
}
