package record

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

// swiftHarnessHead is prepended to the generated main.swift: the same wire lines the other recorders print,
// with NaN/±Infinity/-0 as $number markers and a JSON quoter for string answers.
const swiftHarnessHead = `import Foundation

// The per-case progress/resume protocol shared with the other compiled recorders: a retry replays
// the calls before "from" without printing, skips "omit" (inputs that ran past the per-case limit),
// reports each started call to the progress file, and prints only from "from" on.
var recordWanted = true
var recordIndex = 0
var recordFrom = 0
var recordOmit: Set<Int> = []
var recordProgress: FileHandle? = nil
var recordReady = false

func recordInit() {
    if let flags = ProcessInfo.processInfo.environment["GOLANG_ANYTHING_RECORD_FLAGS"], !flags.isEmpty,
       let data = FileManager.default.contents(atPath: flags),
       let object = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] {
        if let from = object["from"] as? Int { recordFrom = from }
        if let omit = object["omit"] as? [Int] { recordOmit = Set(omit) }
    }
    var path = ProcessInfo.processInfo.environment["GOLANG_ANYTHING_PROGRESS"] ?? ""
    if path.isEmpty { path = ProcessInfo.processInfo.environment["RUST_ANYTHING_PROGRESS"] ?? "" }
    if !path.isEmpty {
        if !FileManager.default.fileExists(atPath: path) {
            FileManager.default.createFile(atPath: path, contents: nil)
        }
        recordProgress = FileHandle(forWritingAtPath: path)
        recordProgress?.seekToEndOfFile()
    }
}

func recordStart(_ name: String) -> Bool {
    if !recordReady { recordReady = true; recordInit() }
    let index = recordIndex
    recordIndex += 1
    if recordOmit.contains(index) { return false }
    if let progress = recordProgress, let data = "\(index) \(name)\n".data(using: .utf8) {
        progress.write(data)
        progress.synchronizeFile()
    }
    recordWanted = index >= recordFrom
    return true
}

func jq(_ s: String) -> String {
    var out = "\""
    for u in s.unicodeScalars {
        switch u {
        case "\"": out += "\\\""
        case "\\": out += "\\\\"
        case "\n": out += "\\n"
        case "\r": out += "\\r"
        case "\t": out += "\\t"
        default:
            if u.value < 0x20 {
                out += String(format: "\\u%04x", u.value)
            } else {
                out.unicodeScalars.append(u)
            }
        }
    }
    return out + "\""
}

func jd(_ d: Double) -> String {
    if d.isNaN { return "{\"$number\":\"NaN\"}" }
    if d.isInfinite { return d > 0 ? "{\"$number\":\"Infinity\"}" : "{\"$number\":\"-Infinity\"}" }
    if d == 0 && d.sign == .minus { return "{\"$number\":\"-0\"}" }
    if d == d.rounded() && abs(d) < 1e15 { return String(Int64(d)) }
    return String(d)
}

func emit(_ fn: String, _ args: String, _ ok: String) {
    if !recordWanted { return }
    let line = "{\"fn\":\"" + fn + "\",\"args\":" + args + ",\"ok\":" + ok + "}\n"
    if let data = line.data(using: .utf8) {
        // Unbuffered: a call killed at the per-case limit must leave every line before it on disk.
        FileHandle.standardOutput.write(data)
    }
}

`

// swiftRecorder writes main.swift for a Swift unit. Calls use the external labels Swift requires ("text:" for
// `text s: String`); the compiler checks every literal, as with the Java, C# and C harnesses.
func swiftRecorder(plan map[string]planEntry, only map[string]bool, extras ...[]inputCall) string {
	var b strings.Builder
	b.WriteString(swiftHarnessHead)
	n := 0
	// writeCall prints one validated call. lits are already Swift expressions with their external labels.
	writeCall := func(name string, entry planEntry, lits []string, wire []any) {
		callee := entry.Path
		if callee == "" {
			callee = name
		}
		invocation := callee + "(" + strings.Join(lits, ", ") + ")"
		v := fmt.Sprintf("r%d", n)
		n++
		b.WriteString("if recordStart(" + swiftQuote(name) + ") {\n")
		b.WriteString("let " + v + " = " + invocation + "\n")
		b.WriteString("emit(" + swiftQuote(name) + ", " + swiftQuote(wireArgsJSON(wire, entry.Types)) + ", " + swiftOK(entry.Returns, v) + ")\n")
		b.WriteString("}\n")
	}
	add := func(name string, entry planEntry, args []any) {
		if !swiftSupported(entry.Returns) || len(args) != len(entry.Types) {
			return
		}
		lits := make([]string, len(args))
		for i, v := range args {
			lit, ok := swiftLiteral(v, entry.Types[i])
			if !ok {
				return
			}
			label := ""
			if i < len(entry.Labels) {
				label = entry.Labels[i]
			}
			if label != "" && label != "_" {
				lit = label + ": " + lit
			}
			lits[i] = lit
		}
		writeCall(name, entry, lits, args)
	}
	for name, entry := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		for _, args := range planCalls(entry.Types) {
			add(name, entry, args)
		}
	}
	// Calls from --inputs: these values come straight from JSON. Validate each one against the declared
	// Swift dialect instead of letting swiftLiteral truncate a fraction, wrap a width, or emit a string for
	// a numeric parameter. A bad line is skipped with a note rather than making swiftc reject the recording.
	for _, list := range extras {
		for _, c := range list {
			entry, ok := plan[c.Fn]
			if !ok {
				if len(only) == 0 || only[c.Fn] {
					fmt.Fprintf(os.Stderr, "golang-anything: note: %s is not an export of this unit\n", c.Fn)
				}
				continue
			}
			if len(only) > 0 && !only[c.Fn] {
				continue
			}
			if !swiftSupported(entry.Returns) {
				continue
			}
			if len(c.Args) != len(entry.Types) {
				fmt.Fprintf(os.Stderr, "golang-anything: note: %s takes %d argument(s), the input has %d\n",
					c.Fn, len(entry.Types), len(c.Args))
				continue
			}
			wire := make([]any, len(c.Args))
			lits := make([]string, len(c.Args))
			valid := true
			for i, v := range c.Args {
				w, lit, ok := swiftInputLiteral(v, entry.Types[i])
				if !ok {
					fmt.Fprintf(os.Stderr, "golang-anything: note: %s argument %d is not a %s literal\n",
						c.Fn, i, entry.Types[i])
					valid = false
					break
				}
				wire[i] = w
				if i < len(entry.Labels) && entry.Labels[i] != "" && entry.Labels[i] != "_" {
					lit = entry.Labels[i] + ": " + lit
				}
				lits[i] = lit
			}
			if valid {
				writeCall(c.Fn, entry, lits, wire)
			}
		}
	}
	return b.String()
}

func swiftSupported(returns string) bool {
	switch returns {
	case "int", "long", "short", "sbyte", "uint", "ulong", "ushort", "byte", "float", "float32",
		"boolean", "String", "char":
		return true
	}
	return false
}

func swiftOK(returns, v string) string {
	switch returns {
	case "int", "long", "short", "sbyte", "uint", "ulong", "ushort", "byte":
		return "String(" + v + ")"
	case "boolean":
		return v + ` ? "true" : "false"`
	case "float", "float32":
		return "jd(Double(" + v + "))"
	default:
		return "jq(String(" + v + "))"
	}
}

func swiftLiteral(v any, dialect string) (string, bool) {
	switch dialect {
	case "int", "long", "short", "sbyte", "uint", "ulong", "ushort", "byte":
		switch n := v.(type) {
		case int64:
			if n == math.MinInt64 {
				return "Int64.min", true
			}
			return fmt.Sprintf("%d", n), true
		case float64:
			nn := int64(n)
			if nn == math.MinInt64 {
				return "Int64.min", true
			}
			return fmt.Sprintf("%d", nn), true
		}
	case "float", "float32":
		var f float64
		switch n := v.(type) {
		case float64:
			f = n
		case int64:
			f = float64(n)
		default:
			return "", false
		}
		var lit string
		switch {
		case math.IsNaN(f):
			lit = "Double.nan"
		case math.IsInf(f, 1):
			lit = "Double.infinity"
		case math.IsInf(f, -1):
			lit = "-Double.infinity"
		default:
			lit = strconv.FormatFloat(f, 'g', -1, 64)
		}
		if dialect == "float32" {
			// A Swift Float parameter cannot take a Double literal (1e+06, Double.nan): wrap the value.
			return "Float(" + lit + ")", true
		}
		return lit, true
	case "boolean":
		if b, ok := v.(bool); ok {
			if b {
				return "true", true
			}
			return "false", true
		}
	case "String", "char":
		if s, ok := v.(string); ok {
			return swiftQuote(s), true
		}
	}
	return "", false
}

// swiftInputLiteral validates one JSON-decoded --inputs argument against the declared Swift dialect and
// returns the value that goes on the wire with the Swift expression that passes it. Generated table calls
// keep using swiftLiteral: their values already have the declared kind. A Float parameter receives a real
// float32, so the wire value is the rounded value rather than the wider JSON number. The "int" dialect is
// shared by Swift Int and Int32 (and "uint" by UInt and UInt32), so validation uses the narrower 32-bit
// range: a value that fits there compiles for either spelling, while a wider Swift Int input is skipped.
func swiftInputLiteral(v any, dialect string) (any, string, bool) {
	switch dialect {
	case "int", "long", "short", "sbyte":
		n, ok := swiftInputSigned(v)
		if !ok || !swiftSignedFits(dialect, n) {
			return nil, "", false
		}
		return n, strconv.FormatInt(n, 10), true
	case "uint", "ulong", "ushort", "byte":
		n, ok := swiftInputUnsigned(v)
		if !ok || !swiftUnsignedFits(dialect, n) {
			return nil, "", false
		}
		return n, strconv.FormatUint(n, 10), true
	case "boolean":
		b, ok := v.(bool)
		if !ok {
			return nil, "", false
		}
		return b, strconv.FormatBool(b), true
	case "String":
		s, ok := v.(string)
		if !ok {
			return nil, "", false
		}
		return s, swiftQuote(s), true
	case "char":
		s, ok := v.(string)
		if !ok {
			return nil, "", false
		}
		// A Swift Character is one extended grapheme cluster; without a Unicode segmenter this bounded
		// path accepts exactly one scalar and rejects empty or multi-scalar strings. The literal would not
		// compile for those, and the wire writer would otherwise cut the value to its first rune.
		if len([]rune(s)) != 1 {
			return nil, "", false
		}
		return s, swiftQuote(s), true
	case "float":
		f, ok := swiftInputFloat(v)
		if !ok {
			return nil, "", false
		}
		return f, swiftDoubleLiteral(f), true
	case "float32":
		f, ok := swiftInputFloat(v)
		if !ok {
			return nil, "", false
		}
		// The target parameter is Float, not Double: convert first so the wire and the call agree.
		f32 := float32(f)
		return float64(f32), swiftFloat32Literal(f32), true
	}
	return nil, "", false
}

// swiftSignedFits checks the widths the Swift dialects represent. "long" is Swift Int64 and is checked
// by swiftInputSigned itself.
func swiftSignedFits(dialect string, n int64) bool {
	switch dialect {
	case "sbyte":
		return n >= math.MinInt8 && n <= math.MaxInt8
	case "short":
		return n >= math.MinInt16 && n <= math.MaxInt16
	case "int":
		return n >= math.MinInt32 && n <= math.MaxInt32
	}
	return true
}

// swiftUnsignedFits checks the widths the Swift dialects represent. "ulong" is Swift UInt64 and is
// checked by swiftInputUnsigned itself.
func swiftUnsignedFits(dialect string, n uint64) bool {
	switch dialect {
	case "byte":
		return n <= math.MaxUint8
	case "ushort":
		return n <= math.MaxUint16
	case "uint":
		return n <= math.MaxUint32
	}
	return true
}

// swiftInputSigned accepts a JSON number (float64) or a numeric value supplied directly by a test.
// Fractions, non-finite values and values outside Int64 are rejected rather than truncated or wrapped.
func swiftInputSigned(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int8:
		return int64(x), true
	case int16:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case uint:
		if uint64(x) <= math.MaxInt64 {
			return int64(x), true
		}
	case uint8:
		return int64(x), true
	case uint16:
		return int64(x), true
	case uint32:
		return int64(x), true
	case uint64:
		if x <= math.MaxInt64 {
			return int64(x), true
		}
	case float32:
		return swiftFloatToSigned(float64(x))
	case float64:
		return swiftFloatToSigned(x)
	}
	return 0, false
}

func swiftFloatToSigned(f float64) (int64, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f ||
		f < -9223372036854775808.0 || f >= 9223372036854775808.0 {
		return 0, false
	}
	return int64(f), true
}

// swiftInputUnsigned accepts a non-negative whole number from JSON or a direct test value, bounded by
// UInt64. JSON decoding already rounded numbers wider than 2^53 to float64, so this validates the value
// the decoder produced rather than recovering decimal digits that are gone.
func swiftInputUnsigned(v any) (uint64, bool) {
	switch x := v.(type) {
	case int:
		if x >= 0 {
			return uint64(x), true
		}
	case int8:
		if x >= 0 {
			return uint64(x), true
		}
	case int16:
		if x >= 0 {
			return uint64(x), true
		}
	case int32:
		if x >= 0 {
			return uint64(x), true
		}
	case int64:
		if x >= 0 {
			return uint64(x), true
		}
	case uint:
		return uint64(x), true
	case uint8:
		return uint64(x), true
	case uint16:
		return uint64(x), true
	case uint32:
		return uint64(x), true
	case uint64:
		return x, true
	case float32:
		return swiftFloatToUnsigned(float64(x))
	case float64:
		return swiftFloatToUnsigned(x)
	}
	return 0, false
}

func swiftFloatToUnsigned(f float64) (uint64, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f ||
		f < 0 || f >= 18446744073709551616.0 {
		return 0, false
	}
	return uint64(f), true
}

// swiftInputFloat accepts JSON numbers and numeric values supplied directly by a test.
func swiftInputFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	}
	return 0, false
}

// swiftDoubleLiteral writes a Swift Double expression. A whole number keeps a decimal point so it stays a
// floating literal, and -0 must be spelled with a fraction: Swift's -0 literal loses the sign.
func swiftDoubleLiteral(f float64) string {
	switch {
	case math.IsNaN(f):
		return "Double.nan"
	case math.IsInf(f, 1):
		return "Double.infinity"
	case math.IsInf(f, -1):
		return "-Double.infinity"
	case f == 0 && math.Signbit(f):
		return "-0.0"
	}
	lit := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(lit, ".eE") {
		lit += ".0"
	}
	return lit
}

// swiftFloat32Literal writes a Swift Float expression from the already-rounded float32 value. Wrapping it
// in Float(...) keeps the expression's type explicit; infinity and NaN have named spellings.
func swiftFloat32Literal(f float32) string {
	f64 := float64(f)
	switch {
	case math.IsNaN(f64):
		return "Float.nan"
	case math.IsInf(f64, 1):
		return "Float.infinity"
	case math.IsInf(f64, -1):
		return "-Float.infinity"
	case f == 0:
		if math.Signbit(f64) {
			return "Float(-0.0)"
		}
		return "Float(0.0)"
	}
	return "Float(" + strconv.FormatFloat(f64, 'g', -1, 32) + ")"
}

func swiftQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			// Swift source cannot carry a raw NUL or other line-breaking control inside a string literal.
			if r < 0x20 || r == 0x7F || r == 0x85 || r == 0x2028 || r == 0x2029 {
				fmt.Fprintf(&b, `\u{%x}`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// SwiftLiteral and SwiftQuote are exported for the fuzz runner, which writes the same literals and string
// quoting as the recorder's generated main.swift.
func SwiftLiteral(v any, dialect string) (string, bool) { return swiftLiteral(v, dialect) }

func SwiftQuote(s string) string { return swiftQuote(s) }
