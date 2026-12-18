package profile

import (
	"encoding/json"
	"os"
	"sort"
	"strconv"
	"strings"
)

// isBashWorkload recognises `bash script.sh args...` and a bare .sh/.bash file. The profiler uses
// BASH_ENV to install xtrace into a separate fd without changing the workload's stdout/stderr.
func isBashWorkload(command []string) (script string, args []string, ok bool) {
	if len(command) == 0 {
		return "", nil, false
	}
	first := command[0]
	if (strings.HasSuffix(first, ".sh") || strings.HasSuffix(first, ".bash")) && !strings.HasPrefix(first, "-") {
		return first, command[1:], true
	}
	base := first
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	if base == "bash" && len(command) > 1 && !strings.HasPrefix(command[1], "-") &&
		(strings.HasSuffix(command[1], ".sh") || strings.HasSuffix(command[1], ".bash")) {
		return command[1], command[2:], true
	}
	return "", nil, false
}

// bashProfileInit is the BASH_ENV file: open the trace path on fd 3, point BASH_XTRACEFD at it, set a
// PS4 carrying time/source/function/line, and enable xtrace. The command line stays on the workload's
// normal stdout/stderr.
func bashProfileInit(tracePath string) string {
	return "exec 3>" + strconv.Quote(tracePath) + "\n" +
		"BASH_XTRACEFD=3\n" +
		"PS4='@${EPOCHREALTIME}@${BASH_SOURCE[0]}@${FUNCNAME[0]:-main}@${LINENO}@ '\n" +
		"set -x\n"
}

// summariseBash parses PS4 trace lines. Each timestamp marks the start of a command; the delta until the
// next trace line is attributed to the previous command's function/file/line. The result is close enough
// to a self-time profile to find the hot functions in a shell script.
func summariseBash(tracePath, repo string) ([]Hot, int) {
	raw, err := os.ReadFile(tracePath)
	if err != nil {
		return nil, 0
	}
	type row struct {
		File     string  `json:"file"`
		Line     int     `json:"line"`
		Function string  `json:"function"`
		Calls    int     `json:"calls"`
		SelfS    float64 `json:"self_s"`
	}
	type sample struct {
		t    float64
		file string
		fn   string
		line int
	}
	var samples []sample
	for _, line := range strings.Split(string(raw), "\n") {
		s := strings.TrimLeft(line, "@")
		parts := strings.SplitN(s, "@", 5)
		if len(parts) < 5 {
			continue
		}
		t, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
		if err != nil {
			continue
		}
		lineNo, err := strconv.Atoi(strings.TrimSpace(parts[3]))
		if err != nil {
			continue
		}
		samples = append(samples, sample{t: t, file: parts[1], fn: parts[2], line: lineNo})
	}
	rows := map[string]*row{}
	for i := 0; i+1 < len(samples); i++ {
		s := samples[i]
		d := samples[i+1].t - s.t
		if d <= 0 {
			continue
		}
		file := s.file
		key := s.fn + "|" + file + "|" + strconv.Itoa(s.line)
		r, ok := rows[key]
		if !ok {
			r = &row{File: file, Line: s.line, Function: s.fn}
			rows[key] = r
		}
		r.Calls++
		r.SelfS += d
	}
	var list []row
	for _, r := range rows {
		list = append(list, *r)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].SelfS > list[j].SelfS })
	rawRows, _ := json.Marshal(list)
	py, err := decodeProfileRows(rawRows)
	if err != nil {
		return nil, 0
	}
	return summarisePython(py, repo)
}

func decodeProfileRows(raw []byte) ([]pyRow, error) {
	var rows []pyRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}
