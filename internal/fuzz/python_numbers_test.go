package fuzz

import (
	"encoding/json"
	"math"
	"testing"
)

func TestPythonNumberArgsKeepFloatsAndIntifyEveryFourthCase(t *testing.T) {
	types := []string{"number", "number", "number", "string"}
	floatCase := []any{float64(3), float64(2.5), float64(0), "x"}
	pythonNumberArgs(types, floatCase, 0)
	raw, err := json.Marshal(floatCase)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw), `[3.0,2.5,0.0,"x"]`; got != want {
		t.Fatalf("float case = %s, want %s", got, want)
	}

	intCase := []any{float64(3), float64(2.5), float64(0), "x"}
	pythonNumberArgs(types, intCase, 3)
	raw, err = json.Marshal(intCase)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw), `[3,2.5,0,"x"]`; got != want {
		t.Fatalf("intified case = %s, want %s", got, want)
	}
}

func TestPythonNumberArgsKeepNegativeZeroAndUnsafeMagnitudesAsFloats(t *testing.T) {
	types := []string{"number", "number", "number", "number"}
	negativeZero := math.Copysign(0, -1)
	for _, caseIndex := range []int{0, 3} {
		args := []any{negativeZero, float64(1e15), float64(-1e15), float64(9007199254740992)}
		pythonNumberArgs(types, args, caseIndex)
		if got, ok := args[0].(json.Number); !ok || got != "-0.0" {
			t.Fatalf("case %d negative zero = %#v, want json.Number(-0.0)", caseIndex, args[0])
		}
		for i := 1; i < len(args); i++ {
			got, ok := args[i].(float64)
			if !ok || got != []float64{0, 1e15, -1e15, 9007199254740992}[i] {
				t.Fatalf("case %d args[%d] = %#v (%T), want the original float64", caseIndex, i, args[i], args[i])
			}
		}
	}
}

func TestPythonNumberArgsDoNotTouchNonNumberParameters(t *testing.T) {
	types := []string{"string", "boolean", "number[]"}
	args := []any{float64(3), true, []any{float64(3), float64(2.5)}}
	before := []any{float64(3), true, []any{float64(3), float64(2.5)}}
	pythonNumberArgs(types, args, 0)
	raw, _ := json.Marshal(args)
	want, _ := json.Marshal(before)
	if string(raw) != string(want) {
		t.Fatalf("non-number parameters changed: %s, want %s", raw, want)
	}
}
