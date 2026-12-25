package harness

import (
	"math"
	"reflect"
	"testing"
)

func TestIntifyTurnsIntegralNumbersIntoIntegers(t *testing.T) {
	args := []any{float64(3), float64(-4), float64(0), float64(12345)}
	Intify([]string{"number", "number", "number", "number"}, args)
	want := []any{int64(3), int64(-4), int64(0), int64(12345)}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("Intify = %#v, want %#v", args, want)
	}
}

func TestIntifyKeepsFractionsNegativeZeroAndHugeValues(t *testing.T) {
	negativeZero := math.Copysign(0, -1)
	args := []any{float64(2.5), negativeZero, float64(1e15), float64(-1e15), float64(999999999999999)}
	Intify([]string{"number", "number", "number", "number", "number"}, args)
	for i, want := range []float64{2.5, negativeZero, 1e15, -1e15} {
		got, ok := args[i].(float64)
		if !ok || got != want {
			t.Errorf("args[%d] = %#v (%T), want float64 %v", i, args[i], args[i], want)
		}
	}
	if got, ok := args[1].(float64); !ok || !math.Signbit(got) {
		t.Errorf("negative zero lost its sign: %#v", args[1])
	}
	if got, ok := args[4].(int64); !ok || got != 999999999999999 {
		t.Errorf("args[4] = %#v, want int64 999999999999999", args[4])
	}
}

func TestIntifyLeavesOtherTypesAndExtraArgumentsAlone(t *testing.T) {
	types := []string{"string", "number", "unknown"}
	args := []any{float64(3), float64(4), float64(5), float64(6)}
	Intify(types, args)
	want := []any{float64(3), int64(4), float64(5), float64(6)}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("Intify = %#v, want %#v", args, want)
	}
	stringArgs := []any{"3.0"}
	Intify([]string{"number"}, stringArgs)
	if stringArgs[0] != "3.0" {
		t.Fatalf("a string number was coerced: %#v", stringArgs)
	}
}
