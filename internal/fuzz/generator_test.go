package fuzz

import "testing"

func TestParseGenerator(t *testing.T) {
	calls, err := parseGenerator([]byte(`{"fn":"f","args":[1]}` + "\n" + `{"fn":"g","args":["x"]}` + "\n"))
	if err != nil || len(calls) != 2 || calls[0].Fn != "f" || calls[1].Args[0] != "x" {
		t.Fatalf("calls=%+v err=%v", calls, err)
	}
	if _, err := parseGenerator([]byte("not json\n")); err == nil {
		t.Fatal("bad JSON accepted")
	}
}
