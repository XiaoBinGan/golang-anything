// Package tolerance ports the float-tolerance rules from rust-anything's src/tolerance.rs.
package tolerance

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Large is the largest tolerance that needs no explicit permission.
const Large = 1e-6

// Check accepts a finite tolerance in [0, 1).
func Check(tolerance float64) (float64, error) {
	if math.IsNaN(tolerance) || math.IsInf(tolerance, 0) || tolerance < 0 || tolerance >= 1 {
		return 0, fmt.Errorf("--float-tolerance must be at least 0 and below 1 (e.g. 1e-9), not %v", tolerance)
	}
	return tolerance, nil
}

// CheckBounded accepts above Large only with allowLarge.
func CheckBounded(tolerance float64, allowLarge bool) (float64, error) {
	t, err := Check(tolerance)
	if err != nil {
		return 0, err
	}
	if !allowLarge && t > Large {
		return 0, fmt.Errorf("--float-tolerance %v is above %v, which forgives differences that are not rounding; use a smaller one such as 1e-9, or pass --allow-large-tolerance if you mean it", t, Large)
	}
	return t, nil
}

// Near reports whether two finite numbers agree within tolerance times the larger magnitude (at least 1).
func Near(expected, actual, tolerance float64) bool {
	if math.IsNaN(expected) || math.IsNaN(actual) || math.IsInf(expected, 0) || math.IsInf(actual, 0) {
		return false
	}
	scale := math.Max(math.Abs(expected), math.Abs(actual))
	if scale < 1 {
		scale = 1
	}
	return math.Abs(expected-actual) <= tolerance*scale
}

// SplitNumbers splits a line into number tokens and the text between them.
func SplitNumbers(line string) ([]string, []string) {
	bytes := []byte(line)
	var numbers, text []string
	last := 0
	isDigit := func(b byte) bool { return b >= '0' && b <= '9' }
	alnum := func(b byte) bool { return isDigit(b) || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' }
	for i := 0; i < len(bytes); {
		startsLeadingDot := bytes[i] == '.' && i+1 < len(bytes) && isDigit(bytes[i+1]) &&
			(i == 0 || (!alnum(bytes[i-1]) && bytes[i-1] != '.'))
		startsSigned := bytes[i] == '-' && (i == 0 || !alnum(bytes[i-1])) &&
			(i+1 < len(bytes) && (isDigit(bytes[i+1]) || bytes[i+1] == '.' && i+2 < len(bytes) && isDigit(bytes[i+2])))
		starts := isDigit(bytes[i]) || startsLeadingDot || startsSigned
		prevJoin := i > 0 && (alnum(bytes[i-1]) || (bytes[i-1] == '.' && i >= 2 && isDigit(bytes[i-2])))
		if !starts || prevJoin {
			i++
			continue
		}
		start := i
		if bytes[i] == '-' {
			i++
		}
		for i < len(bytes) && isDigit(bytes[i]) {
			i++
		}
		if i+1 < len(bytes) && bytes[i] == '.' && isDigit(bytes[i+1]) {
			i++
			for i < len(bytes) && isDigit(bytes[i]) {
				i++
			}
		}
		if i < len(bytes) && (bytes[i] == 'e' || bytes[i] == 'E') {
			j := i + 1
			if j < len(bytes) && (bytes[j] == '+' || bytes[j] == '-') {
				j++
			}
			if j < len(bytes) && isDigit(bytes[j]) {
				for j < len(bytes) && isDigit(bytes[j]) {
					j++
				}
				i = j
			}
		}
		text = append(text, line[last:start])
		numbers = append(numbers, line[start:i])
		last = i
	}
	text = append(text, line[last:])
	return numbers, text
}

func isFloat(token string) bool { return strings.ContainsAny(token, ".eE") }

// LineClose compares output lines with the same text around number tokens; floats may be within tolerance.
func LineClose(expected, actual string, tolerance float64) bool {
	en, et := SplitNumbers(expected)
	an, at := SplitNumbers(actual)
	if strings.Join(et, "\x00") != strings.Join(at, "\x00") || len(en) != len(an) {
		return false
	}
	for i := range en {
		if en[i] == an[i] {
			continue
		}
		if !isFloat(en[i]) && !isFloat(an[i]) {
			return false
		}
		x, e1 := strconv.ParseFloat(en[i], 64)
		y, e2 := strconv.ParseFloat(an[i], 64)
		if e1 != nil || e2 != nil || x == y || !Near(x, y, tolerance) {
			return false
		}
	}
	return true
}
