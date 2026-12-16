package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/record"
)

// swiftExportPlan is one entry of work/params.json: the call path, the dialect types and the Swift external
// labels (the manifest does not carry labels, params.json does).
type swiftExportPlan struct {
	Path   string   `json:"path"`
	Types  []string `json:"types"`
	Labels []string `json:"labels"`
}

// swiftBenchPlan reads work/params.json and keeps only the exports the manifest selects.
func swiftBenchPlan(work string) map[string]swiftExportPlan {
	out := map[string]swiftExportPlan{}
	raw, err := os.ReadFile(filepath.Join(work, "params.json"))
	if err != nil {
		return out
	}
	var plan map[string]swiftExportPlan
	if json.Unmarshal(raw, &plan) != nil {
		return out
	}
	keep := map[string]bool{}
	if raw, err := os.ReadFile(filepath.Join(filepath.Dir(work), "golang-anything.json")); err == nil {
		var manifest struct {
			Exports []struct {
				Name string `json:"name"`
			} `json:"exports"`
		}
		if json.Unmarshal(raw, &manifest) == nil {
			for _, e := range manifest.Exports {
				keep[e.Name] = true
			}
		}
	}
	for name, entry := range plan {
		if len(keep) > 0 && !keep[name] {
			continue
		}
		out[name] = entry
	}
	return out
}

// swiftBenchSource writes main.swift: one timing loop per export, printing the same {"name","cases","ns"} rows
// the Kotlin harness prints. Calls use the external labels and record.SwiftLiteral, as the recorder does.
func swiftBenchSource(plan map[string]swiftExportPlan) string {
	var b strings.Builder
	b.WriteString(`import Foundation

var sink: Int = 0

func row(_ name: String, _ cases: Int, _ ns: Double) -> String {
    let escaped = name.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"")
    return "{\"name\":\"" + escaped + "\",\"cases\":" + String(cases) + ",\"ns\":" + String(format: "%.3f", ns) + "}"
}

let minMs = Double(CommandLine.arguments[1]) ?? 100.0
let repeatCount = Int(CommandLine.arguments[2]) ?? 1
var out: [String] = []
`)
	names := make([]string, 0, len(plan))
	for name := range plan {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		entry := plan[name]
		calls := record.PlanCalls(entry.Types)
		if len(calls) == 0 {
			continue
		}
		callee := entry.Path
		if callee == "" {
			callee = name
		}
		b.WriteString("do {\n")
		b.WriteString("    let start = DispatchTime.now().uptimeNanoseconds\n")
		b.WriteString("    var rounds = 0\n")
		b.WriteString("    var elapsedNs: UInt64 = 0\n")
		b.WriteString("    repeat {\n")
		b.WriteString("        for _ in 0..<repeatCount {\n")
		for _, args := range calls {
			lits := make([]string, len(args))
			good := true
			for i, v := range args {
				if i >= len(entry.Types) {
					good = false
					break
				}
				lit, ok := record.SwiftLiteral(v, entry.Types[i])
				if !ok {
					good = false
					break
				}
				if i < len(entry.Labels) && entry.Labels[i] != "" && entry.Labels[i] != "_" {
					lit = entry.Labels[i] + ": " + lit
				}
				lits[i] = lit
			}
			if !good {
				continue
			}
			b.WriteString("            sink &+= String(describing: " + callee + "(" + strings.Join(lits, ", ") + ")).count\n")
		}
		b.WriteString("        }\n")
		b.WriteString("        rounds += 1\n")
		b.WriteString("        elapsedNs = DispatchTime.now().uptimeNanoseconds - start\n")
		b.WriteString("    } while Double(elapsedNs) / 1e6 < minMs && rounds < 10000\n")
		b.WriteString("    let ns = Double(elapsedNs) / Double(max(rounds, 1) * repeatCount * " + fmt.Sprint(len(calls)) + ")\n")
		b.WriteString("    out.append(row(" + record.SwiftQuote(name) + ", " + fmt.Sprint(len(calls)) + ", ns))\n")
		b.WriteString("}\n")
	}
	b.WriteString("print(\"[\" + out.joined(separator: \",\") + \"]\")\n")
	return b.String()
}
