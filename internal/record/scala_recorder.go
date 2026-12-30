package record

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

// scalaRecorder writes a Scala 3 harness that calls every planned export with literal arguments and
// prints the same JSONL shape as the other generated recorders. scala-cli compiles the unit and harness
// together (no package split needed for the current analyzer).
func scalaRecorder(plan map[string]planEntry, only map[string]bool, extras ...[]inputCall) string {
	return scalaRecorderSource(plan, only, true, extras...)
}

// ScalaCall is one supplied call for the Scala fuzz/answer runner.
type ScalaCall struct {
	Fn    string
	Path  string
	Args  []any
	Types []string
}

// ScalaAnswersSource returns a Scala harness that calls exactly the supplied calls and writes JSONL to arg0.
func ScalaAnswersSource(calls []ScalaCall) string {
	plan := map[string]planEntry{}
	var extras []inputCall
	for _, c := range calls {
		path := c.Path
		if path == "" {
			path = c.Fn
		}
		plan[c.Fn] = planEntry{Path: path, Types: c.Types}
		extras = append(extras, inputCall{Fn: c.Fn, Args: c.Args})
	}
	return scalaRecorderSource(plan, nil, false, extras)
}

func scalaRecorderSource(plan map[string]planEntry, only map[string]bool, includePlan bool, extras ...[]inputCall) string {
	names := make([]string, 0, len(plan))
	for name := range plan {
		if len(only) > 0 && !only[name] {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(`import scala.util.control.NonFatal
object Recorder {
  def esc(s: String): String = s.flatMap {
    case '\\' => "\\\\"
    case '"' => "\\\""
    case '\n' => "\\n"
    case '\r' => "\\r"
    case '\t' => "\\t"
    case c if c < ' ' => "\\u%04x".format(c.toInt)
    case c => c.toString
  }
  def json(v: Any): String = v match {
    case null => "null"
    case b: Boolean => b.toString
    case i: Int => i.toString
    case l: Long => l.toString
    case f: Float =>
      if (f.isNaN) "{\"$number\":\"NaN\"}" else if (f.isPosInfinity) "{\"$number\":\"Infinity\"}" else if (f.isNegInfinity) "{\"$number\":\"-Infinity\"}" else f.toString
    case d: Double =>
      if (d.isNaN) "{\"$number\":\"NaN\"}" else if (d.isPosInfinity) "{\"$number\":\"Infinity\"}" else if (d.isNegInfinity) "{\"$number\":\"-Infinity\"}" else d.toString
    case s: String => "\"" + esc(s) + "\""
    case seq: Seq[_] => "[" + seq.map(json).mkString(",") + "]"
    case m: Map[_, _] => "{" + m.map { case (k, x) => "\"" + esc(k.toString) + "\":" + json(x) }.mkString(",") + "}"
    case other => "\"" + esc(other.toString) + "\""
  }
  def main(args: Array[String]): Unit = {
    val out = new java.io.PrintWriter(new java.io.File(args(0)), "UTF-8")
    val gaFlagsPath = System.getenv("GOLANG_ANYTHING_RECORD_FLAGS")
    val gaFlags = if (gaFlagsPath != null && gaFlagsPath.nonEmpty) scala.io.Source.fromFile(gaFlagsPath).mkString else ""
    val gaFrom = """(?s).*"from"\s*:\s*(\d+).*""".r.findFirstMatchIn(gaFlags).map(_.group(1).toInt).getOrElse(0)
    val gaOmit = """(?s).*"omit"\s*:\s*\[([^\]]*)\].*""".r.findFirstMatchIn(gaFlags).map(_.group(1)).getOrElse("").split(",").map(_.trim).filter(_.nonEmpty).map(_.toInt).toSet
    val gaProgressPath = Option(System.getenv("GOLANG_ANYTHING_PROGRESS")).filter(_.nonEmpty).orElse(Option(System.getenv("RUST_ANYTHING_PROGRESS")).filter(_.nonEmpty))
    val gaProgress = gaProgressPath.map(p => new java.io.PrintWriter(new java.io.FileWriter(new java.io.File(p), true), true))
    def gaEmit(index: Int, fn: String, argsJson: String, value: () => Any): Unit = {
      if (!gaOmit.contains(index)) {
        val record = index >= gaFrom
        if (record) gaProgress.foreach(p => { p.println(index); p.flush() })
        try {
          val r = value()
          if (record) { out.println("{\"fn\":\"" + esc(fn) + "\",\"args\":" + argsJson + ",\"ok\":" + json(r) + "}"); out.flush() }
        } catch {
          case NonFatal(e) => if (record) { out.println("{\"fn\":\"" + esc(fn) + "\",\"args\":" + argsJson + ",\"error\":\"" + esc(e.toString) + "\"}"); out.flush() }
        }
      }
    }
    try {
`)
	callIndex := 0
	writeCall := func(name, path string, lits []string, wire []any, types []string) {
		parts := make([]string, len(wire))
		for i, v := range wire {
			parts[i] = wireJSON(v, types[i])
		}
		argsJSON := "[" + strings.Join(parts, ",") + "]"
		line := `      gaEmit(` + strconv.Itoa(callIndex) + `, ` + scalaStringLiteral(name) + `, ` + scalaStringLiteral(argsJSON) + `, () => ` + path + `(` + strings.Join(lits, ", ") + `))` + "\n"
		callIndex++
		b.WriteString(line)
	}
	addCall := func(name string, args []any, types []string) {
		lits := make([]string, len(args))
		for i, v := range args {
			lits[i] = scalaLiteral(v, types[i])
		}
		path := plan[name].Path
		if path == "" {
			path = name
		}
		writeCall(name, path, lits, args, types)
	}
	if includePlan {
		for _, name := range names {
			entry := plan[name]
			if entry.Path == "" {
				entry.Path = name
			}
			for _, args := range planCalls(entry.Types) {
				addCall(name, args, entry.Types)
			}
		}
	}
	// Calls from --inputs and the fuzz answer runner: these values come straight from JSON. Validate each
	// one against the declared Scala type instead of letting scalaLiteral truncate a fraction, wrap a
	// width, or emit a string for a numeric parameter. A bad line is skipped with a note rather than
	// making scala-cli reject the whole recording. entry.Raw keeps the Scala spelling (Char, Short, Float)
	// that the shared type-to-table mapping flattens to "any".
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
			if len(c.Args) != len(entry.Types) {
				fmt.Fprintf(os.Stderr, "golang-anything: note: %s takes %d argument(s), the input has %d\n",
					c.Fn, len(entry.Types), len(c.Args))
				continue
			}
			wire := make([]any, len(c.Args))
			lits := make([]string, len(c.Args))
			valid := true
			for i, v := range c.Args {
				typ := entry.Types[i]
				if i < len(entry.Raw) && entry.Raw[i] != "" {
					typ = entry.Raw[i]
				}
				w, lit, ok := scalaInputLiteral(v, typ)
				if !ok {
					fmt.Fprintf(os.Stderr, "golang-anything: note: %s argument %d is not a %s literal\n",
						c.Fn, i, typ)
					valid = false
					break
				}
				wire[i], lits[i] = w, lit
			}
			if !valid {
				continue
			}
			path := entry.Path
			if path == "" {
				path = c.Fn
			}
			writeCall(c.Fn, path, lits, wire, entry.Types)
		}
	}
	b.WriteString("    } finally { gaProgress.foreach(_.close()); out.close() }\n  }\n}\n")
	return b.String()
}

func scalaLiteral(v any, dialect string) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(x)
	case int64:
		// A Long parameter needs the suffix once the value leaves Int range; the bare MaxInt64 and
		// 9223372036854775808 were "number too large" for scala-cli. Long.MinValue avoids the literal.
		if dialect == "long" {
			if x == math.MinInt64 {
				return "Long.MinValue"
			}
			return strconv.FormatInt(x, 10) + "L"
		}
		return strconv.FormatInt(x, 10)
	case float64:
		switch {
		case math.IsNaN(x):
			return "Double.NaN"
		case math.IsInf(x, 1):
			return "Double.PositiveInfinity"
		case math.IsInf(x, -1):
			return "Double.NegativeInfinity"
		default:
			return strconv.FormatFloat(x, 'g', -1, 64)
		}
	case string:
		return strconv.Quote(x)
	default:
		return "null"
	}
}

// scalaInputDialect accepts both the Scala source spelling the analyzer keeps in planEntry.Raw and the
// lowercase dialect the shared type-to-table mapping produces. Unknown types have no bounded conversion.
func scalaInputDialect(typ string) string {
	switch strings.TrimSpace(typ) {
	case "Int", "int":
		return "int"
	case "Long", "long":
		return "long"
	case "Short", "short":
		return "short"
	case "Byte", "byte":
		return "byte"
	case "Boolean", "boolean":
		return "boolean"
	case "Double", "float":
		return "float"
	case "Float", "float32":
		return "float32"
	case "Char", "char":
		return "char"
	case "String":
		return "String"
	case "Any", "any":
		return "any"
	}
	return ""
}

// scalaInputLiteral validates one JSON-decoded --inputs or fuzz argument against the declared Scala type
// and returns the value that goes on the wire with the Scala expression that passes it. Generated table
// calls keep using scalaLiteral: their values already have the declared kind. A Float parameter receives
// a real float32, so the wire value is the rounded value rather than the wider JSON number.
func scalaInputLiteral(v any, typ string) (any, string, bool) {
	dialect := scalaInputDialect(typ)
	switch dialect {
	case "int", "long", "short", "byte":
		n, ok := javaInputSigned(v)
		if !ok || !javaSignedFits(dialect, n) {
			return nil, "", false
		}
		return n, scalaIntLiteral(n, dialect), true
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
		return s, scalaStringLiteral(s), true
	case "char":
		s, ok := v.(string)
		if !ok {
			return nil, "", false
		}
		runes := []rune(s)
		// A Scala Char is one UTF-16 code unit: a supplementary code point such as an emoji is one Go
		// rune but not a Char literal, so it is rejected rather than cut to a surrogate.
		if len(runes) != 1 || runes[0] > 0xFFFF {
			return nil, "", false
		}
		lit, ok := scalaCharLiteral(runes[0])
		if !ok {
			return nil, "", false
		}
		return s, lit, true
	case "float":
		f, ok := javaInputFloat(v)
		if !ok {
			return nil, "", false
		}
		return f, scalaDoubleLiteral(f), true
	case "float32":
		f, ok := javaInputFloat(v)
		if !ok {
			return nil, "", false
		}
		// The target parameter is Scala Float, not Double: round first so the wire and the call agree.
		f32 := float32(f)
		return float64(f32), scalaFloatLiteral(f32), true
	case "any":
		switch x := v.(type) {
		case nil:
			return nil, "null", true
		case bool:
			return x, strconv.FormatBool(x), true
		case string:
			return x, scalaStringLiteral(x), true
		case int64:
			return x, scalaAnyIntLiteral(x), true
		case int:
			return int64(x), scalaAnyIntLiteral(int64(x)), true
		case float64:
			return x, scalaDoubleLiteral(x), true
		case float32:
			return float64(x), scalaDoubleLiteral(float64(x)), true
		}
	}
	return nil, "", false
}

// scalaAnyIntLiteral keeps the Int literal an Any parameter already received for values that fit,
// and only uses the Long spelling where a bare literal would not compile or would change the value.
func scalaAnyIntLiteral(n int64) string {
	if n >= math.MinInt32 && n <= math.MaxInt32 {
		return strconv.FormatInt(n, 10)
	}
	return scalaIntLiteral(n, "long")
}

func scalaIntLiteral(n int64, dialect string) string {
	switch dialect {
	case "long":
		if n == math.MinInt64 {
			return "Long.MinValue"
		}
		return strconv.FormatInt(n, 10) + "L"
	case "short":
		return "(" + strconv.FormatInt(n, 10) + ").toShort"
	case "byte":
		return "(" + strconv.FormatInt(n, 10) + ").toByte"
	}
	return strconv.FormatInt(n, 10)
}

func scalaDoubleLiteral(f float64) string {
	switch {
	case math.IsNaN(f):
		return "Double.NaN"
	case math.IsInf(f, 1):
		return "Double.PositiveInfinity"
	case math.IsInf(f, -1):
		return "Double.NegativeInfinity"
	}
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}

func scalaFloatLiteral(f float32) string {
	switch {
	case math.IsNaN(float64(f)):
		return "Float.NaN"
	case math.IsInf(float64(f), 1):
		return "Float.PositiveInfinity"
	case math.IsInf(float64(f), -1):
		return "Float.NegativeInfinity"
	}
	s := strconv.FormatFloat(float64(f), 'g', -1, 32)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s + "f"
}

// scalaEscape writes the contents of a Scala string literal. Scala has no \x escape, so other control
// characters and the line separators become \uXXXX rather than the \x00 strconv.Quote would write.
func scalaEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 || r == 0x7F || r == 0x2028 || r == 0x2029 {
				fmt.Fprintf(&b, `\u%04x`, r)
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

func scalaStringLiteral(s string) string { return `"` + scalaEscape(s) + `"` }

func scalaCharLiteral(r rune) (string, bool) {
	switch r {
	case '\\':
		return `'\\'`, true
	case '\'':
		return `'\''`, true
	case '\n':
		return `'\n'`, true
	case '\r':
		return `'\r'`, true
	case '\t':
		return `'\t'`, true
	case '\b':
		return `'\b'`, true
	case '\f':
		return `'\f'`, true
	}
	if r < 0x20 || r == 0x7F || r == 0x2028 || r == 0x2029 {
		return fmt.Sprintf(`'\u%04x'`, r), true
	}
	return "'" + string(r) + "'", true
}

// scalaEnv prefers Homebrew's current OpenJDK when JAVA_HOME is unset; Scala 3 compiler class files need
// Java 17+ even though the repository's Java recorder runs on Java 11.
func ScalaEnv() []string {
	if os.Getenv("JAVA_HOME") != "" {
		return nil
	}
	for _, root := range []string{"/opt/homebrew/opt/openjdk", "/opt/homebrew/opt/openjdk@27", "/opt/homebrew/opt/openjdk@21", "/opt/homebrew/opt/openjdk@17"} {
		if _, err := os.Stat(root + "/bin/java"); err == nil {
			return []string{"JAVA_HOME=" + root}
		}
	}
	return nil
}

// ScalaBenchSource builds a Scala 3 timing harness for the recorded calls. It warms each function, times
// repeated calls with System.nanoTime, and writes the bench JSON array to arg[0].
func ScalaBenchSource(list []cases.Case, minMS, repeat int, paths map[string]string) string {
	byFn := map[string][][]any{}
	for _, c := range list {
		if c.Fn == "" {
			continue
		}
		byFn[c.Fn] = append(byFn[c.Fn], c.Args)
	}
	names := make([]string, 0, len(byFn))
	for n := range byFn {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(`object Bench {
  def measure(name: String, cases: Array[() => Any], minMS: Int, repeat: Int, out: java.io.PrintWriter): Unit = {
    cases.foreach(f => try f() catch { case _: Throwable => () })
    val start = System.nanoTime()
    var rounds = 0
    while (rounds == 0 || System.nanoTime() - start < minMS.toLong * 1000000L) {
      var r = 0
      while (r < repeat) {
        cases.foreach(f => try f() catch { case _: Throwable => () })
        r += 1
      }
      rounds += 1
      if (rounds >= 10000) { /* cap */ }
    }
    val elapsed = System.nanoTime() - start
    val ns = elapsed.toDouble / (rounds.toDouble * repeat.toDouble * cases.length.toDouble)
    val q = "\""
    out.println("{" + q + "name" + q + ":" + q + name.replace(q, "\\" + q) + q + "," + q + "cases" + q + ":" + cases.length + "," + q + "ns" + q + ":" + ns + "}")
  }
  def main(args: Array[String]): Unit = {
    val out = new java.io.PrintWriter(new java.io.File(args(0)), "UTF-8")
    try {
`)
	for _, name := range names {
		path := paths[name]
		if path == "" {
			path = name
		}
		items := make([]string, 0, len(byFn[name]))
		for _, args := range byFn[name] {
			lits := make([]string, len(args))
			for i, v := range args {
				lits[i] = scalaLiteral(v, "any")
			}
			items = append(items, "() => "+path+"("+strings.Join(lits, ", ")+")")
		}
		b.WriteString("      Bench.measure(" + strconv.Quote(name) + ", Array(" + strings.Join(items, ", ") + "), " + strconv.Itoa(minMS) + ", " + strconv.Itoa(repeat) + ", out)\n")
	}
	b.WriteString("    } finally { out.close() }\n  }\n}\n")
	return b.String()
}
