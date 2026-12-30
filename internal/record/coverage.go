package record

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
	SHA256   string  `json:"sha256,omitempty"`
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
	stampCoverage(&cov, unitPath)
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

// writeBashCoverage parses a Bash xtrace file (PS4 emits @unitPath:line@) into executed unit lines and
// writes coverage.json. Bash 4.1+ BASH_XTRACEFD points the trace at this file.
func writeBashCoverage(path, unitPath, crateDir string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	src, err := os.ReadFile(unitPath)
	if err != nil {
		return
	}
	set := map[int]bool{}
	needle := "@" + unitPath + ":"
	for _, line := range strings.Split(string(raw), "\n") {
		i := strings.Index(line, needle)
		if i < 0 {
			continue
		}
		rest := line[i+len(needle):]
		j := strings.IndexByte(rest, '@')
		if j <= 0 {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(rest[:j]))
		if err == nil && n > 0 {
			set[n] = true
		}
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
	writeCoverageJSON(covered, total, true, "", crateDir, unitPath)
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
	writeCoverageJSON(covered, total, true, "", crateDir, unitPath)
}

// writeCoverageJSON writes coverage.json beside cases.jsonl; node and python share the format gate reads.
// SHA256 lets gate detect coverage measured against an older version of the source; the unit path itself is
// kept out because record may be invoked with an absolute temp path and the committed snapshot must be
// reproducible.
func writeCoverageJSON(covered, total int, measured bool, note, crateDir, unitPath string) {
	cov := recordedCoverage{Covered: covered, Total: total, Measured: measured, Note: note}
	stampCoverage(&cov, unitPath)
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
	writeCoverageJSON(covered, total, true, "", crateDir, unitPath)
}

// llvmTool finds an LLVM tool on PATH or through xcrun (Apple clang installs llvm-cov and llvm-profdata under
// CommandLineTools without putting them on PATH).
func llvmTool(name string) string {
	if out, err := exec.Command("xcrun", "-f", name).Output(); err == nil {
		if p := strings.TrimSpace(string(out)); p != "" {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

// writeCXXCoverage turns the instrumented recorder's profraw into an LCOV trace through llvm-profdata and
// llvm-cov export -format=lcov, then counts the unit's executed non-blank lines into coverage.json.
func writeCXXCoverage(binary, profPath, unitPath, crateDir string) {
	profdata := llvmTool("llvm-profdata")
	cov := llvmTool("llvm-cov")
	if profdata == "" || cov == "" {
		return
	}
	merged := filepath.Join(filepath.Dir(profPath), "c.profdata")
	if exec.Command(profdata, "merge", "-sparse", profPath, "-o", merged).Run() != nil {
		return
	}
	raw, err := exec.Command(cov, "export", binary, "-instr-profile="+merged, "-format=lcov").Output()
	if err != nil {
		return
	}
	writeLCOVCoverage(raw, unitPath, crateDir)
}

// writeLCOVCoverage parses LCOV SF/DA records and writes coverage.json for the unit file.
func writeLCOVCoverage(raw []byte, unitPath, crateDir string) {
	unitAbs, _ := filepath.Abs(unitPath)
	unitReal := unitAbs
	if rp, err := filepath.EvalSymlinks(unitAbs); err == nil {
		unitReal = rp
	}
	executed := map[int]bool{}
	current := ""
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "SF:"):
			current = strings.TrimPrefix(line, "SF:")
			abs := current
			if !filepath.IsAbs(abs) {
				abs, _ = filepath.Abs(abs)
			}
			if rp, err := filepath.EvalSymlinks(abs); err == nil {
				abs = rp
			}
			if abs == unitReal || abs == unitAbs {
				current = "match"
			} else {
				current = ""
			}
		case strings.HasPrefix(line, "DA:") && current == "match":
			fields := strings.Split(strings.TrimPrefix(line, "DA:"), ",")
			if len(fields) < 2 {
				continue
			}
			var n, count int
			if _, err := fmt.Sscanf(fields[0], "%d", &n); err != nil {
				continue
			}
			if _, err := fmt.Sscanf(fields[1], "%d", &count); err != nil {
				continue
			}
			if count > 0 {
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
	writeCoverageJSON(covered, total, true, "", crateDir, unitPath)
}

// execCommand is a small alias so java_coverage.go can call exec.Command without importing os/exec there.
func execCommand(name string, arg ...string) *exec.Cmd { return exec.Command(name, arg...) }

// writePowerShellCoverage reads the line numbers the driver's breakpoints recorded and writes coverage.json
// over the unit's non-blank lines.
func writePowerShellCoverage(path, unitPath, crateDir string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	executed := map[int]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line == "" {
			continue
		}
		n := 0
		bad := false
		for _, r := range line {
			if r < '0' || r > '9' {
				bad = true
				break
			}
			n = n*10 + int(r-'0')
		}
		if !bad && n > 0 {
			executed[n] = true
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
	writeCoverageJSON(covered, total, true, "", crateDir, unitPath)
}

// rustLLVMTool finds llvm-profdata/llvm-cov matching the installed rustc: rustup's llvm-tools component
// installs them beside the target's lib directory and their profile format must match rustc's LLVM version
// (rustc 1.100 uses LLVM 23 while Apple clang's llvm-profdata is older). Falls back to llvmTool.
func rustLLVMTool(name string) string {
	if out, err := exec.Command("rustc", "--print", "target-libdir").Output(); err == nil {
		dir := strings.TrimSpace(string(out))
		bin := filepath.Join(filepath.Dir(dir), "bin", name)
		if _, err := os.Stat(bin); err == nil {
			return bin
		}
	}
	return llvmTool(name)
}

// writeRustCoverage turns the instrumented Rust recorder's profraw into LCOV through the rustc-matching
// LLVM tools and writes coverage.json for the unit.
func writeRustCoverage(binary, profPath, unitPath, crateDir string) {
	profdata := rustLLVMTool("llvm-profdata")
	cov := rustLLVMTool("llvm-cov")
	if profdata == "" || cov == "" {
		return
	}
	merged := filepath.Join(filepath.Dir(profPath), "rust.profdata")
	if exec.Command(profdata, "merge", "-sparse", profPath, "-o", merged).Run() != nil {
		return
	}
	raw, err := exec.Command(cov, "export", binary, "-instr-profile="+merged, "-format=lcov").Output()
	if err != nil {
		return
	}
	writeLCOVCoverage(raw, unitPath, crateDir)
}

// writeSwiftCoverage turns the Swift recorder's profraw (swiftc -profile-generate -profile-coverage-mapping)
// into an LCOV trace through the llvm-profdata/llvm-cov that match the Swift toolchain (xcrun finds the
// CommandLineTools copies), then counts the unit's executed non-blank lines into coverage.json.
func writeSwiftCoverage(binary, profPath, unitPath, crateDir string) {
	profdata := llvmTool("llvm-profdata")
	cov := llvmTool("llvm-cov")
	if profdata == "" || cov == "" {
		return
	}
	merged := filepath.Join(filepath.Dir(profPath), "swift.profdata")
	if exec.Command(profdata, "merge", "-sparse", profPath, "-o", merged).Run() != nil {
		return
	}
	raw, err := exec.Command(cov, "export", binary, "-instr-profile="+merged, "-format=lcov").Output()
	if err != nil {
		return
	}
	writeLCOVCoverage(raw, unitPath, crateDir)
}

// coverletTool finds coverlet.console: the env var, PATH, or the global dotnet tool folder. It is optional,
// like dotnet-trace and llvm-tools: missing means no coverage.json, not a failed recording.
func coverletTool() string {
	if p := os.Getenv("GOLANG_ANYTHING_COVERLET"); p != "" {
		return p
	}
	if p, err := exec.LookPath("coverlet"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		p := filepath.Join(home, ".dotnet", "tools", "coverlet")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// writeCSharpCoverage runs the already-built recorder assembly a second time under coverlet.console and
// turns its LCOV into coverage.json for the unit. The recorder compiles a copy named Unit.cs inside work/,
// so LCOV's SF path points there; rewrite it to the real unit path before writeLCOVCoverage compares paths.
func writeCSharpCoverage(outDir, dllPath, workDir, unitPath, crateDir string) {
	coverlet := coverletTool()
	if coverlet == "" {
		return
	}
	lcovPath := filepath.Join(workDir, "cs.lcov")
	cmd := exec.Command(coverlet, outDir,
		"--target", "dotnet",
		"--targetargs", dllPath,
		"--output", lcovPath,
		"--format", "lcov",
		"--include-test-assembly")
	env := os.Environ()
	if root := dotnetRoot(); root != "" {
		env = append(env, "DOTNET_ROOT="+root)
	}
	// coverlet.console may target an older runtime than the installed SDK; let it roll forward.
	env = append(env, "DOTNET_ROLL_FORWARD=Major")
	cmd.Env = env
	if err := cmd.Run(); err != nil {
		return
	}
	raw, err := os.ReadFile(lcovPath)
	if err != nil {
		return
	}
	unitAbs, err := filepath.Abs(unitPath)
	if err != nil {
		unitAbs = unitPath
	}
	var out strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "SF:") && filepath.Base(strings.TrimSpace(strings.TrimPrefix(line, "SF:"))) == "Unit.cs" {
			out.WriteString("SF:" + unitAbs + "\n")
			continue
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	writeLCOVCoverage([]byte(out.String()), unitPath, crateDir)
}

func unitSHA256(unitPath string) string {
	raw, err := os.ReadFile(unitPath)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func stampCoverage(cov *recordedCoverage, unitPath string) {
	cov.SHA256 = unitSHA256(unitPath)
}

// writeElixirCoverage reads :cover's "line\tcalls" rows and writes coverage.json.
func writeElixirCoverage(path, unitPath, crateDir string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := map[int]int{}
	for _, row := range strings.Split(string(raw), "\n") {
		parts := strings.SplitN(row, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		line, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		calls, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 != nil || err2 != nil || line <= 0 {
			continue
		}
		lines[line] = calls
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
		if lines[i+1] > 0 {
			covered++
		}
	}
	writeCoverageJSON(covered, total, len(lines) > 0, "Elixir :cover line counts", crateDir, unitPath)
}
