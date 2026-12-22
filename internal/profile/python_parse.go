package profile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// pyCaller is one caller edge in cProfile's stats.
type pyCaller struct {
	File     string  `json:"file"`
	Line     int     `json:"line"`
	Function string  `json:"function"`
	Calls    int64   `json:"calls"`
	TotalS   float64 `json:"total_s"`
}

// pyRow is one row of cProfile's stats as the wrapper writes it. The self_s/calls/file/line/function
// fields remain compatible with the rows written by the Lua and Bash profilers; total_s and callers
// are present for Python runs and absent from those older row shapes.
type pyRow struct {
	File     string     `json:"file"`
	Line     int        `json:"line"`
	Function string     `json:"function"`
	Calls    int64      `json:"calls"`
	SelfS    float64    `json:"self_s"`
	TotalS   float64    `json:"total_s,omitempty"`
	Callers  []pyCaller `json:"callers,omitempty"`
}

// pythonProfileFile is the object the Python wrapper writes. Older readers wrote a bare array, so
// decoding still accepts that shape.
type pythonProfileFile struct {
	Rows  []pyRow  `json:"rows"`
	Graph *pyGraph `json:"graph,omitempty"`
}

func decodePythonProfile(raw []byte) (pythonProfileFile, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var rows []pyRow
		if err := json.Unmarshal(trimmed, &rows); err != nil {
			return pythonProfileFile{}, err
		}
		return pythonProfileFile{Rows: rows}, nil
	}
	var doc pythonProfileFile
	if err := json.Unmarshal(trimmed, &doc); err != nil {
		return pythonProfileFile{}, err
	}
	if doc.Rows == nil {
		return pythonProfileFile{}, fmt.Errorf("profile has no rows array")
	}
	return doc, nil
}

func readPythonProfileFile(path string) (pythonProfileFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return pythonProfileFile{}, err
	}
	return decodePythonProfile(raw)
}

func readPythonProfile(path string) ([]pyRow, error) {
	doc, err := readPythonProfileFile(path)
	if err != nil {
		return nil, err
	}
	return doc.Rows, nil
}

// profileFile turns a profiler file name into a repository-relative path. Relative names belong to
// the workload repository, not to the process running the profiler; pseudo-files and paths outside
// the repository are not user code.
func profileFile(repo, file string) string {
	if file == "" || file == "~" || strings.HasPrefix(file, "<") || strings.HasPrefix(file, "~") {
		return "<outside>"
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(repo, file)
	}
	return relTo(repo, file)
}

// summarisePython turns cProfile rows into self time per function, keeping only the repository's own
// code. It also carries inclusive time, calls, and the repository's callers when the rows have them.
func summarisePython(rows []pyRow, repo string) ([]Hot, int) {
	var total float64
	for _, r := range rows {
		total += r.SelfS
	}
	if total <= 0 {
		return nil, 0
	}
	type callerKey struct {
		file     string
		function string
		line     int
	}
	type acc struct {
		hot     Hot
		callers map[callerKey]*Caller
	}
	merged := map[string]*acc{}
	for _, r := range rows {
		file := profileFile(repo, r.File)
		if file == "<outside>" {
			continue
		}
		key := r.Function + "|" + file
		a, ok := merged[key]
		if !ok {
			a = &acc{hot: Hot{Function: r.Function, File: file, Line: r.Line}, callers: map[callerKey]*Caller{}}
			merged[key] = a
		}
		a.hot.SelfMS += r.SelfS * 1000
		a.hot.TotalMS += r.TotalS * 1000
		a.hot.Calls += r.Calls
		a.hot.Share += r.SelfS / total * 100
		for _, c := range r.Callers {
			cfile := profileFile(repo, c.File)
			if cfile == "<outside>" {
				continue
			}
			ck := callerKey{file: cfile, function: c.Function, line: c.Line}
			caller, ok := a.callers[ck]
			if !ok {
				caller = &Caller{Function: c.Function, File: cfile, Line: c.Line}
				a.callers[ck] = caller
			}
			caller.TotalMS += c.TotalS * 1000
			caller.Calls += c.Calls
		}
	}
	out := make([]Hot, 0, len(merged))
	for _, a := range merged {
		h := a.hot
		for _, c := range a.callers {
			h.Callers = append(h.Callers, *c)
		}
		sort.Slice(h.Callers, func(i, j int) bool {
			if h.Callers[i].TotalMS != h.Callers[j].TotalMS {
				return h.Callers[i].TotalMS > h.Callers[j].TotalMS
			}
			if h.Callers[i].Function != h.Callers[j].Function {
				return h.Callers[i].Function < h.Callers[j].Function
			}
			if h.Callers[i].File != h.Callers[j].File {
				return h.Callers[i].File < h.Callers[j].File
			}
			return h.Callers[i].Line < h.Callers[j].Line
		})
		out = append(out, h)
	}
	sortHot(out)
	return out, len(rows)
}

func isPythonProgram(first string) bool {
	base := first
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	return base == "python" || base == "python3" || strings.HasPrefix(base, "python3.")
}

// isPythonWorkload recognises `python3 script.py args...`, `python script.py`, a bare `script.py`,
// and `python3 -m package.module args...`. For a module launch the script is the "-m" sentinel and
// args are the module and its arguments.
func isPythonWorkload(command []string) (script string, args []string, ok bool) {
	if len(command) == 0 {
		return "", nil, false
	}
	first := command[0]
	if strings.HasSuffix(first, ".py") && !strings.HasPrefix(first, "-") {
		return first, command[1:], true
	}
	if !isPythonProgram(first) || len(command) < 2 {
		return "", nil, false
	}
	if command[1] == "-m" && len(command) > 2 && !strings.HasPrefix(command[2], "-") {
		return "-m", command[2:], true
	}
	if !strings.HasPrefix(command[1], "-") && strings.HasSuffix(command[1], ".py") {
		return command[1], command[2:], true
	}
	return "", nil, false
}
