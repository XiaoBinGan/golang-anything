package port

import "fmt"

// CPython's refusals, in the order `strings.py` triggers them. The recording keeps every one of these as a case, so the port has to answer with the same sentence.

func pyName(v any) string {
	switch v.(type) {
	case float64:
		return "float"
	case int:
		return "int"
	case string:
		return "str"
	case []any:
		return "list"
	case bool:
		return "bool"
	case nil:
		return "NoneType"
	}
	return fmt.Sprintf("%T", v)
}

func isNum(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// pyCmpLE is `a <= b` where b is an int literal.
func pyCmpLE(a any) (bool, error) {
	if x, ok := isNum(a); ok {
		return x <= 0, nil
	}
	return false, fmt.Errorf("TypeError: '<=' not supported between instances of '%s' and 'int'", pyName(a))
}

func pyCmpLT(a any) (bool, error) {
	if x, ok := isNum(a); ok {
		return x < 0, nil
	}
	return false, fmt.Errorf("TypeError: '<' not supported between instances of '%s' and 'int'", pyName(a))
}

// pyLen is `len(x)`: only the types that have a length.
func pyLen(v any) (int, error) {
	switch x := v.(type) {
	case string:
		return len([]rune(x)), nil
	case []any:
		return len(x), nil
	}
	return 0, fmt.Errorf("TypeError: object of type '%s' has no len()", pyName(v))
}

// pySlice is `text[:limit]`.
func pySlice(text any, limit int) (any, error) {
	switch x := text.(type) {
	case string:
		r := []rune(x)
		if limit > len(r) {
			limit = len(r)
		}
		if limit < 0 {
			limit = 0
		}
		return string(r[:limit]), nil
	case []any:
		if limit > len(x) {
			limit = len(x)
		}
		if limit < 0 {
			limit = 0
		}
		return x[:limit], nil
	}
	return nil, fmt.Errorf("TypeError: '%s' object is not subscriptable", pyName(text))
}
