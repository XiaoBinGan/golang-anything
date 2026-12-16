package record

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// recordedCoverage is what `record` measured about the original while recording: how many of the unit's
// non-blank source lines its V8 coverage spans mark as executed. gate prints it, so a green gate says how
// much of the original the cases actually reached.
type recordedCoverage struct {
	Covered  int     `json:"covered"`
	Total    int     `json:"total"`
	Percent  float64 `json:"percent"`
	Measured bool    `json:"measured"`
	Note     string  `json:"note,omitempty"`
}

type v8Range struct {
	StartOffset int64 `json:"startOffset"`
	EndOffset   int64 `json:"endOffset"`
	Count       int64 `json:"count"`
}

// writeNodeCoverage reads the V8 coverage files a node recorder run left in covDir, keeps the ranges of the
// unit file, marks each non-blank source line whose smallest covering range has count > 0, and writes
// coverage.json beside cases.jsonl.
func writeNodeCoverage(covDir, unitPath, crateDir string) {
	src, err := os.ReadFile(unitPath)
	if err != nil {
		return
	}
	unitAbs, _ := filepath.Abs(unitPath)
	unitReal, _ := filepath.EvalSymlinks(unitAbs)
	var spans []v8Range
	files, _ := filepath.Glob(filepath.Join(covDir, "*.json"))
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var doc struct {
			Result []struct {
				URL       string `json:"url"`
				Functions []struct {
					Ranges []v8Range `json:"ranges"`
				} `json:"functions"`
			} `json:"result"`
		}
		if json.Unmarshal(raw, &doc) != nil {
			continue
		}
		for _, r := range doc.Result {
			if !strings.HasPrefix(r.URL, "file://") {
				continue
			}
			parsed, err := url.Parse(r.URL)
			if err != nil {
				continue
			}
			p := parsed.Path
			real := p
			if rp, err := filepath.EvalSymlinks(p); err == nil {
				real = rp
			}
			if p != unitAbs && real != unitReal {
				continue
			}
			for _, fn := range r.Functions {
				spans = append(spans, fn.Ranges...)
			}
		}
	}
	total, covered := 0, 0
	if len(spans) > 0 {
		off := int64(0)
		for _, line := range strings.SplitAfter(string(src), "\n") {
			lineLen := int64(len(line))
			if strings.TrimSpace(line) != "" {
				first := int64(0)
				for _, r := range line {
					if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
						first += int64(len(string(r)))
						continue
					}
					break
				}
				total++
				if lineCoveredAt(spans, off+first) {
					covered++
				}
			}
			off += lineLen
		}
	}
	cov := recordedCoverage{Covered: covered, Total: total, Measured: len(spans) > 0}
	if total > 0 {
		cov.Percent = math.Round(float64(covered)/float64(total)*1000) / 10
	}
	if len(spans) == 0 {
		cov.Note = "no V8 coverage entry for the unit"
	}
	raw, err := json.MarshalIndent(cov, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(crateDir, "coverage.json"), raw, 0o644)
}

// lineCoveredAt answers whether offset off is executed: the smallest range containing it decides, because
// V8 nests block ranges inside the function range and the innermost count is the block's execution count.
func lineCoveredAt(spans []v8Range, off int64) bool {
	bestWidth := int64(1 << 62)
	count := int64(0)
	found := false
	for _, sp := range spans {
		if sp.StartOffset <= off && off < sp.EndOffset {
			w := sp.EndOffset - sp.StartOffset
			if w < bestWidth {
				bestWidth = w
				count = sp.Count
				found = true
			}
		}
	}
	return found && count > 0
}

// pythonTracer runs the Python recorder under a line tracer that only records lines of the unit file, then
// writes {"lines": [...]} to the first argument. It wraps the recorder script so coverage needs no change to
// the recorder itself.
const pythonTracer = `import json, os, runpy, sys

out_path = sys.argv[1]
unit_path = os.path.realpath(sys.argv[2])
driver = sys.argv[3]
driver_args = sys.argv[3:]

covered = set()

def tracer(frame, event, arg):
    if event == 'line':
        covered.add(frame.f_lineno)
    return tracer

def local_tracer(frame, event, arg):
    if os.path.realpath(frame.f_code.co_filename) != unit_path:
        return None
    return tracer

sys.argv = driver_args
sys.settrace(local_tracer)
try:
    runpy.run_path(driver, run_name='__main__')
finally:
    sys.settrace(None)
with open(out_path, 'w') as f:
    json.dump({'lines': sorted(covered)}, f)
`

// pyLines is what pythonTracer writes: the line numbers of the unit the recorder executed.
type pyLines struct {
	Lines []int `json:"lines"`
}

// writePythonCoverage turns the Python tracer's executed line numbers into coverage.json.
func writePythonCoverage(path, unitPath, crateDir string) {
	writeTracerCoverage(path, unitPath, crateDir)
}

// writeRubyCoverage does the same for the Ruby TracePoint wrapper: both tracers write {"lines": [...]}.
func writeRubyCoverage(path, unitPath, crateDir string) {
	writeTracerCoverage(path, unitPath, crateDir)
}

// writeTracerCoverage turns the tracer's executed line numbers into coverage.json over the unit's non-blank
// lines. A line that never ran is a branch the recording did not prove.
func writeTracerCoverage(path, unitPath, crateDir string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var doc pyLines
	if json.Unmarshal(raw, &doc) != nil {
		return
	}
	src, err := os.ReadFile(unitPath)
	if err != nil {
		return
	}
	set := map[int]bool{}
	for _, l := range doc.Lines {
		set[l] = true
	}
	total, covered := 0, 0
	for i, line := range strings.Split(string(src), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		total++
		if set[i+1] {
			covered++
		}
	}
	writeCoverageJSON(covered, total, true, "", crateDir)
}

// writeCoverageJSON writes coverage.json beside cases.jsonl; node and python share the format gate reads.
func writeCoverageJSON(covered, total int, measured bool, note, crateDir string) {
	cov := recordedCoverage{Covered: covered, Total: total, Measured: measured, Note: note}
	if total > 0 {
		cov.Percent = math.Round(float64(covered)/float64(total)*1000) / 10
	}
	raw, err := json.MarshalIndent(cov, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(crateDir, "coverage.json"), raw, 0o644)
}

// rubyTracer wraps the Ruby recorder with a TracePoint :line listener that records only the unit file and
// writes {"lines": [...]}; it runs the recorder script with the arguments that follow it.
const rubyTracer = `require 'json'

out_path = ARGV[0]
unit = File.realpath(ARGV[1])
driver = ARGV[2]
driver_args = ARGV[3..]
lines = {}
tp = TracePoint.new(:line) do |t|
  begin
    next unless File.realpath(t.path) == unit
  rescue StandardError
    next
  end
  lines[t.lineno] = true
end
ARGV.replace(driver_args)
tp.enable
begin
  load driver
ensure
  tp.disable
end
File.write(out_path, JSON.generate({'lines' => lines.keys.sort}))
`

// writePHPCoverage reads phpdbg's opcode log: {file: {line: count}}, keeps the unit's file, and writes
// coverage.json over its non-blank lines.
func writePHPCoverage(path, unitPath, crateDir string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var doc map[string]map[string]int
	if json.Unmarshal(raw, &doc) != nil {
		return
	}
	unitAbs, _ := filepath.Abs(unitPath)
	unitReal, _ := filepath.EvalSymlinks(unitAbs)
	executed := map[int]bool{}
	for f, counts := range doc {
		p := f
		if rp, err := filepath.EvalSymlinks(f); err == nil {
			p = rp
		}
		if p != unitReal && f != unitAbs {
			continue
		}
		for ln, cnt := range counts {
			if cnt <= 0 {
				continue
			}
			var n int
			if _, err := fmt.Sscanf(ln, "%d", &n); err == nil {
				executed[n] = true
			}
		}
	}
	src, err := os.ReadFile(unitPath)
	if err != nil {
		return
	}
	total, covered := 0, 0
	for i, line := range strings.Split(string(src), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		total++
		if executed[i+1] {
			covered++
		}
	}
	writeCoverageJSON(covered, total, true, "", crateDir)
}
