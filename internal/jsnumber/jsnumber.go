// Package jsnumber ports rust-anything's src/js_number.rs helpers.
package jsnumber

import (
	"math"
	"strconv"
	"strings"
)

// NumberToString formats a float like JavaScript Number.prototype.toString.
func NumberToString(x float64) string {
	if math.IsNaN(x) {
		return "NaN"
	}
	if math.IsInf(x, 0) {
		if x > 0 {
			return "Infinity"
		}
		return "-Infinity"
	}
	if x == 0 {
		return "0"
	}
	if math.Trunc(x) == x && math.Abs(x) < 9007199254740992 {
		return strconv.FormatInt(int64(x), 10)
	}
	raw := strconv.FormatFloat(x, 'e', -1, 64)
	sign := ""
	if strings.HasPrefix(raw, "-") {
		sign, raw = "-", raw[1:]
	}
	mantissa, expText, _ := strings.Cut(raw, "e")
	e, _ := strconv.Atoi(expText)
	digits := strings.ReplaceAll(mantissa, ".", "")
	digits = strings.TrimRight(digits, "0")
	if digits == "" {
		return "0"
	}
	k := len(digits)
	n := e + 1
	var out strings.Builder
	out.WriteString(sign)
	switch {
	case k <= n && n <= 21:
		out.WriteString(digits)
		out.WriteString(strings.Repeat("0", n-k))
	case 0 < n && n <= 21:
		out.WriteString(digits[:n])
		out.WriteByte('.')
		out.WriteString(digits[n:])
	case -6 < n && n <= 0:
		out.WriteString("0.")
		out.WriteString(strings.Repeat("0", -n))
		out.WriteString(digits)
	default:
		ex := n - 1
		out.WriteString(digits[:1])
		if k > 1 {
			out.WriteByte('.')
			out.WriteString(digits[1:])
		}
		out.WriteByte('e')
		if ex < 0 {
			out.WriteByte('-')
		} else {
			out.WriteByte('+')
		}
		out.WriteString(strconv.Itoa(abs(ex)))
	}
	return out.String()
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// MathRound rounds halves toward positive infinity and keeps negative zero.
func MathRound(x float64) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) || x == math.Trunc(x) {
		return x
	}
	floor := math.Floor(x)
	r := floor
	if x-floor >= 0.5 {
		r = floor + 1
	}
	if r == 0 && x < 0 {
		return math.Copysign(0, -1)
	}
	return r
}
