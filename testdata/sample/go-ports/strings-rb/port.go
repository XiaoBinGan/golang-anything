package port

import (
	"fmt"
	"strings"
)

// Fn is what the driver dispatches on.
type Fn = func(args []any) (any, error)

var Registry = map[string]Fn{
	"pad":      Pad,
	"truncate": Truncate,
}

func arg(args []any, i int) any {
	if i < len(args) {
		return args[i]
	}
	return nil
}

func rubyName(v any) string {
	switch x := v.(type) {
	case string:
		return "String"
	case float64:
		if x == float64(int64(x)) {
			return "Integer"
		}
		return "Float"
	case bool:
		return "TrueClass"
	case []any:
		return "Array"
	}
	return "NilClass"
}

// cmpInt is Ruby's `value < 0` (or `<= 0`). Three outcomes, and Ruby words each differently: a number compares; a String has the operator but cannot compare with Integer
// ("comparison of String with 0 failed"); anything else has no operator at all, and Ruby adds a `Did you mean?` hint for the ones it knows a neighbour for.
func cmpInt(v any, op string) (bool, error) {
	if x, ok := v.(float64); ok {
		if op == "<=" {
			return x <= 0, nil
		}
		return x < 0, nil
	}
	if _, isString := v.(string); isString {
		return false, fmt.Errorf("ArgumentError: comparison of String with 0 failed")
	}
	hint := ""
	if _, isList := v.([]any); isList {
		if op == "<=" {
			hint = "\nDid you mean?  <=>"
		} else {
			hint = "\nDid you mean?  <<"
		}
	}
	return false, fmt.Errorf("NoMethodError: undefined method `%s' for %s%s", op, rubyInspect(v), hint)
}

// rubyInspect is how Ruby prints the receiver in that message: `["a"]:Array`, `nil:NilClass`.
func rubyInspect(v any) string {
	switch x := v.(type) {
	case []any:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				parts = append(parts, fmt.Sprintf("%q", s))
			} else {
				parts = append(parts, fmt.Sprint(item))
			}
		}
		return "[" + strings.Join(parts, ", ") + "]:Array"
	case nil:
		return "nil:NilClass"
	case string:
		return fmt.Sprintf("%q:String", x)
	}
	return "nil:NilClass"
}

// Pad is strings.pad.
func Pad(args []any) (any, error) {
	text, width := arg(args, 0), arg(args, 1)
	empty, err := cmpInt(width, "<=")
	if err != nil {
		return nil, err
	}
	if empty {
		return text, nil
	}
	str, ok := text.(string)
	if !ok {
		return nil, fmt.Errorf("NoMethodError: undefined method `length' for %s", rubyShow(text))
	}
	if str == "" {
		return nil, fmt.Errorf("NoMethodError: undefined method `length' for %s", rubyShow(text))
	}
	fill := int(width.(float64)) - len([]rune(str))
	if fill <= 0 {
		return text, nil
	}
	return str + strings.Repeat(" ", fill), nil
}

// Truncate is strings.truncate.
func Truncate(args []any) (any, error) {
	text, limit := arg(args, 0), arg(args, 1)
	negative, err := cmpInt(limit, "<")
	if err != nil {
		return nil, err
	}
	if negative {
		return nil, fmt.Errorf("ArgumentError: limit must not be negative")
	}
	str, ok := text.(string)
	if !ok {
		if n, isNum := text.(float64); isNum && n == float64(int64(n)) {
			// `1[0, 1]` is a real method on Integer, and it takes one argument, not two.
			return nil, fmt.Errorf("ArgumentError: wrong number of arguments (given 2, expected 1)")
		}
		return nil, fmt.Errorf("NoMethodError: undefined method `[]' for %s", rubyShow(text))
	}
	n := int(limit.(float64))
	r := []rune(str)
	if n > len(r) {
		n = len(r)
	}
	return string(r[:n]), nil
}

func rubyShow(v any) string {
	switch x := v.(type) {
	case string:
		return fmt.Sprintf("%q", x)
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d:Integer", int64(x))
		}
		return fmt.Sprintf("%v:Float", x)
	}
	return "nil:NilClass"
}
