package fuzz

import (
	"encoding/json"
	"math"
	"strconv"

	"github.com/XiaoBinGan/golang-anything/internal/harness"
)

// pythonNumberArgs keeps the integer/float distinction upstream generates for Python. Go's JSON
// encoder writes every integral float without a decimal point, so without this step Python sees
// ints for every number argument and the recording never covers floats where it should. Every
// fourth call uses harness.Intify, as upstream does; the other calls keep integral floats spelled
// with a decimal point. Fractions, negative zero and values at or beyond 1e15 keep their exact
// floating-point spelling.
func pythonNumberArgs(types []string, args []any, caseIndex int) {
	if caseIndex%4 == 3 {
		harness.Intify(types, args)
	}
	for i, kind := range types {
		if i >= len(args) || kind != "number" {
			continue
		}
		value, ok := args[i].(float64)
		if !ok {
			continue
		}
		if value == 0 && math.Signbit(value) {
			args[i] = json.Number("-0.0")
			continue
		}
		if caseIndex%4 == 3 {
			continue
		}
		if math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) >= 1e15 {
			continue
		}
		if math.Trunc(value) != value {
			continue
		}
		args[i] = json.Number(strconv.FormatFloat(value, 'f', 1, 64))
	}
}
