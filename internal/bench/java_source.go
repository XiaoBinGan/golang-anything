package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/record"
)

// benchCalls is the recorder's own call planner: the workload timed here is the workload recorded.
func benchCalls(types []string, values func(string) []any) [][]any {
	return record.PlanCalls(types)
}

// javaClass is the public class of a .java file: its own name by convention.
func javaClass(file string) string {
	base := filepath.Base(file)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// javaPlan reads the parameter types the recorder wrote, so bench times the same calls it recorded. When
// there is no plan beside the crate, benchmark nothing rather than guessing: the caller says so.
func javaPlan(work string) map[string][]string {
	raw, err := os.ReadFile(filepath.Join(work, "params.json"))
	if err != nil {
		return map[string][]string{}
	}
	var plan map[string]struct {
		Types []string `json:"types"`
	}
	if err := json.Unmarshal(raw, &plan); err != nil {
		return map[string][]string{}
	}
	out := map[string][]string{}
	for name, entry := range plan {
		out[name] = entry.Types
	}
	// params.json is written for the whole unit, not for the exports --only selected: MathUtils' plan still
	// named Min/Max, and the timing harness then generated bool arguments for int? parameters (CS1503).
	// The manifest lists the selected exports, so keep only those.
	if raw, err := os.ReadFile(filepath.Join(filepath.Dir(work), "golang-anything.json")); err == nil {
		var manifest struct {
			Exports []struct {
				Name string `json:"name"`
			} `json:"exports"`
		}
		if json.Unmarshal(raw, &manifest) == nil && len(manifest.Exports) > 0 {
			keep := map[string]bool{}
			for _, e := range manifest.Exports {
				keep[e.Name] = true
			}
			for name := range out {
				if !keep[name] {
					delete(out, name)
				}
			}
		}
	}
	return out
}

// javaReturns reads each function's return type from the recorder's params.json so the timing harness can
// keep the answer alive without assuming it is numeric.
func javaReturns(work string) map[string]string {
	raw, err := os.ReadFile(filepath.Join(work, "params.json"))
	if err != nil {
		return map[string]string{}
	}
	var plan map[string]struct {
		Returns string `json:"returns"`
	}
	if err := json.Unmarshal(raw, &plan); err != nil {
		return map[string]string{}
	}
	out := map[string]string{}
	for name, entry := range plan {
		out[name] = entry.Returns
	}
	return out
}

// literalValues and javaLit are the recorder's own, reused so a literal cannot be written two ways.
func literalValues(t string) []any { return record.LiteralValues(t) }
func javaLit(v any) string         { return record.JavaLiteral(v) }

// javaBenchSource writes Bench.java for one Java unit: the calls come from the same literal tables the
// recorder uses, so the workload is the recorded workload.
func javaBenchSource(className, classPackage string, plan map[string][]string, returns map[string]string, values func(string) []any, literal func(any) string) string {
	var b strings.Builder
	// The unit lives in its own package: without the import javac answers "找不到符号 CharUtils" for every call.
	if classPackage != "" {
		b.WriteString("import " + classPackage + "." + className + ";\n")
	}
	b.WriteString(javaDriverHeader)
	first := true
	for name, types := range plan {
		calls := benchCalls(types, values)
		var body strings.Builder
		for _, args := range calls {
			parts := make([]string, len(args))
			for i, v := range args {
				parts[i] = record.JavaLiteral(v, types[i])
			}
			// Calling it is the work, and touching the answer keeps the JIT from proving the call is dead.
			// The first version cast every answer to long: a boolean-returning unit (CharUtils.isAscii)
			// made javac answer "不兼容的类型: boolean无法转换为long".
			call := className + "." + name + "(" + strings.Join(parts, ", ") + ")"
			var effect string
			switch ret := returns[name]; ret {
			case "boolean":
				effect = "if (" + call + ") sink++;"
			case "String", "decimal":
				// BigDecimal is not a primitive: cast to long was a compile error in the bench harness.
				effect = "String __r = " + call + ".toString(); if (__r != null) sink += __r.length();"
			case "void":
				effect = call + ";"
			case "char", "Character":
				effect = "sink += (long) " + call + ";"
			default:
				effect = "sink += (long) " + call + ";"
			}
			body.WriteString("\t\t\ttry { " + effect + " } catch (Throwable ignored) {}\n")
		}
		if first {
			first = false
		} else {
			b.WriteString("\t\tout.append(\",\");\n")
		}
		b.WriteString("\t\t{\n")
		b.WriteString("\t\t\tlong start = System.nanoTime();\n")
		b.WriteString("\t\t\tint rounds = 0;\n")
		b.WriteString("\t\t\tlong elapsed = 0;\n")
		b.WriteString("\t\t\tdo {\n")
		b.WriteString("\t\t\t\tfor (int r = 0; r < repeat; r++) {\n")
		b.WriteString(body.String())
		b.WriteString("\t\t\t\t}\n")
		b.WriteString("\t\t\t\trounds++;\n")
		b.WriteString("\t\t\t\telapsed = System.nanoTime() - start;\n")
		b.WriteString("\t\t\t} while (elapsed / 1e6 < minMs && rounds < 10000);\n")
		// The name goes in as a Java string literal: %q is Go quoting, which produces \"...\" and does not
		// compile inside a Java source file.
		b.WriteString("\t\t\tout.append(\"{\\\"name\\\":\\\"" + name + "\\\",\\\"cases\\\":" + fmt.Sprint(len(calls)) +
			",\\\"ns\\\":\" + (elapsed / (double) (rounds * repeat * " + fmt.Sprint(len(calls)) + ")) + \"}\");\n")
		b.WriteString("\t\t}\n")
	}
	b.WriteString("\t\tout.append(\"]\");\n")
	b.WriteString("\t\tSystem.out.println(out);\n")
	b.WriteString("\t\tSystem.out.print(\"\");\n")
	b.WriteString("\t\tSystem.err.println(\"sink=\" + sink);\n")
	b.WriteString("\t}\n}\n")
	return b.String()
}
