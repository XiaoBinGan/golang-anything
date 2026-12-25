package scaffold

// DriverSource is the generated cmd/godriver/main.go for a crate module path. gate compares the
// checked-in driver with this template so a driver edited before record cannot hide a bypass behind
// recorded-from.json's driver hash.
func DriverSource(crate string) string {
	return `// Command godriver answers a cases.jsonl from the port, so diff can compare the two sides.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"

	"` + crate + `"
)

type testCase struct {
	Fn     string         ` + "`json:\"fn\"`" + `
	Args   []any          ` + "`json:\"args\"`" + `
	Kwargs map[string]any ` + "`json:\"kwargs,omitempty\"`" + `
}

type answer struct {
	Fn    string ` + "`json:\"fn\"`" + `
	Args  []any  ` + "`json:\"args,omitempty\"`" + `
	Ok    any    ` + "`json:\"ok,omitempty\"`" + `
	Error string ` + "`json:\"error,omitempty\"`" + `
	Panic string ` + "`json:\"panic,omitempty\"`" + `
}

func main() {
	// A watchdog reads the index of each case as it starts, so a port that loops on one call can
	// be stopped and named instead of hanging the whole diff. Without the variable no file is
	// opened and the driver behaves exactly as before.
	progress := os.Getenv("GOLANG_ANYTHING_PROGRESS")
	if progress == "" {
		progress = os.Getenv("RUST_ANYTHING_PROGRESS")
	}
	var progressFile *os.File
	if progress != "" {
		var err error
		progressFile, err = os.OpenFile(progress, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			fail(err)
		}
		defer progressFile.Close()
	}
	in, err := os.Open(os.Args[1])
	if err != nil {
		fail(err)
	}
	defer in.Close()
	out, err := os.Create(os.Args[2])
	if err != nil {
		fail(err)
	}
	defer out.Close()
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 1<<20), 1<<20)
	w := bufio.NewWriter(out)
	defer w.Flush()
	enc := json.NewEncoder(w)
	index := 0
	for scan.Scan() {
		// A blank line is not a case: a recording of nothing leaves one, and failing on it turned an
		// empty crate into "unexpected end of JSON input".
		if len(strings.TrimSpace(scan.Text())) == 0 {
			continue
		}
		var c testCase
		if err := json.Unmarshal(scan.Bytes(), &c); err != nil {
			fail(err)
		}
		if progressFile != nil {
			fmt.Fprintf(progressFile, "%d\n", index)
		}
		enc.Encode(answerOne(c))
		index++
	}
	if err := scan.Err(); err != nil {
		fail(err)
	}
	if progressFile != nil {
		fmt.Fprintln(progressFile, "end")
	}
}

// answerOne calls the port and turns a panic into an error, as the bridge must never crash the run.
func answerOne(c testCase) (a answer) {
	a.Fn = c.Fn
	// Echo the arguments: diff joins the two sides by the call, not by line number.
	a.Args = c.Args
	fn, ok := port.Registry[c.Fn]
	if !ok {
		a.Error = "not ported: " + c.Fn
		return a
	}
	defer func() {
		if r := recover(); r != nil {
			a.Ok = nil
			a.Error = ""
			a.Panic = fmt.Sprint(r)
		}
	}()
	v, err := fn(port.DecodeArgs(c.Args))
	if err != nil {
		a.Error = err.Error()
		return a
	}
	a.Ok = mark(v)
	return a
}

// mark writes NaN, ±Infinity, -0 and ints too large for JSON the way the original's codec does, so
// diff compares values rather than spellings.
func mark(v any) any {
	switch x := v.(type) {
	case port.Undefined:
		// The crate's Undefined: JavaScript's undefined, which nil would read as null.
		return map[string]any{"$undefined": true}
	case float64:
		switch {
		case math.IsNaN(x):
			return map[string]any{"$number": "NaN"}
		case math.IsInf(x, 1):
			return map[string]any{"$number": "Infinity"}
		case math.IsInf(x, -1):
			return map[string]any{"$number": "-Infinity"}
		case x == 0 && math.Signbit(x):
			return map[string]any{"$number": "-0"}
		}
		return x
	case float32:
		f := float64(x)
		switch {
		case math.IsNaN(f):
			return map[string]any{"$number": "NaN"}
		case math.IsInf(f, 1):
			return map[string]any{"$number": "Infinity"}
		case math.IsInf(f, -1):
			return map[string]any{"$number": "-Infinity"}
		case f == 0 && math.Signbit(f):
			return map[string]any{"$number": "-0"}
		}
		return x
	case []uint8:
		// encoding/json spells []byte as base64, a string, but a scalar slice crosses as a JSON
		// array (the recorder's wire does the same), so the port's byte slices keep that shape.
		out := make([]any, len(x))
		for i, b := range x {
			out[i] = b
		}
		return out
	case []uint16:
		// Code units: the only way a lone surrogate survives the JSON boundary.
		out := make([]any, len(x))
		for i, u := range x {
			out[i] = float64(u)
		}
		return map[string]any{"$utf16": out}
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = mark(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = mark(item)
		}
		return out
	}
	rv := reflect.ValueOf(v)
	if rv.IsValid() && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return v
		}
		out := make([]any, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out[i] = mark(rv.Index(i).Interface())
		}
		return out
	}
	return v
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "godriver:", err)
	os.Exit(1)
}
`
}
