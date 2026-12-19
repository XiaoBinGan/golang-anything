package record

import (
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
    try {
`)
	addCall := func(name string, args []any, types []string) {
		lits := make([]string, len(args))
		for i, v := range args {
			lits[i] = scalaLiteral(v, types[i])
		}
		parts := make([]string, len(args))
		for i, v := range args {
			parts[i] = wireJSON(v, types[i])
		}
		argsJSON := "[" + strings.Join(parts, ",") + "]"
		path := plan[name].Path
		if path == "" {
			path = name
		}
		line := `      try { val r = ` + path + `(` + strings.Join(lits, ", ") + `); out.println("{\"fn\":\"` + name + `\",\"args\":` + argsJSON + `,\"ok\":" + json(r) + "}") } catch { case NonFatal(e) => out.println("{\"fn\":\"` + name + `\",\"args\":` + argsJSON + `,\"error\":\"" + esc(e.toString) + "\"}") }` + "\n"
		b.WriteString(line)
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
	for _, list := range extras {
		for _, c := range list {
			entry, ok := plan[c.Fn]
			if !ok || (len(only) > 0 && !only[c.Fn]) || len(c.Args) != len(entry.Types) {
				continue
			}
			addCall(c.Fn, c.Args, entry.Types)
		}
	}
	b.WriteString("    } finally { out.close() }\n  }\n}\n")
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
