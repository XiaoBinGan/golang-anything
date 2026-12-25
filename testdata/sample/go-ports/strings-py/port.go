package port

import (
	"fmt"
	"math"
	"strings"
)

// Fn is what the driver dispatches on.
type Fn = func(args []any) (any, error)

var Registry = map[string]Fn{
	"pad":      PyPad,
	"truncate": PyTruncate,
}

func arg(args []any, i int) any {
	if i < len(args) {
		return args[i]
	}
	return nil
}

// PyPad is strings.pad.
func PyPad(args []any) (any, error) {
	text, width := arg(args, 0), arg(args, 1)
	le, err := pyCmpLE(width)
	if err != nil {
		return nil, err
	}
	if le {
		return text, nil
	}
	n, err := pyLen(text)
	if err != nil {
		return nil, err
	}
	wf, ok := isNum(width)
	if !ok {
		return nil, fmt.Errorf("TypeError: unsupported operand type(s) for -: '%s' and 'int'", pyName(width))
	}
	fill := wf - float64(n)
	if fill <= 0 {
		return text, nil
	}
	textStr, ok := text.(string)
	if !ok {
		return nil, fmt.Errorf("TypeError: can only concatenate %s (not \"str\") to %s", pyName(text), pyName(text))
	}
	// `" " * fill` needs an integer count, as in Python.
	if fill != float64(int(fill)) {
		return nil, fmt.Errorf("TypeError: can't multiply sequence by non-int of type 'float'")
	}
	return textStr + strings.Repeat(" ", int(fill)), nil
}

// PyTruncate is strings.truncate.
func PyTruncate(args []any) (any, error) {
	text, limit := arg(args, 0), arg(args, 1)
	lt, err := pyCmpLT(limit)
	if err != nil {
		return nil, err
	}
	if lt {
		return nil, fmt.Errorf("ValueError: limit must not be negative")
	}
	lf, ok := isNum(limit)
	if !ok {
		return nil, fmt.Errorf("TypeError: '<' not supported between instances of '%s' and 'int'", pyName(limit))
	}
	if lf != math.Trunc(lf) {
		return nil, fmt.Errorf("TypeError: slice indices must be integers or None or have an __index__ method")
	}
	return pySlice(text, int(lf))
}
