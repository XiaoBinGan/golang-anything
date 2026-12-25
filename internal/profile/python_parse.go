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
	// Stdlib marks a frame from the interpreter's own standard library. Wait measurement
	// accepts subprocess/threading/socket frames only from there, so a repository file that
	// happens to be called subprocess.py is not mistaken for the runtime.
	Stdlib bool `json:"stdlib,omitempty"`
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

// pyUserKey identifies a repository Python function by location. It matches cProfile's identity
// and upstream's report key so a call-site line can be attached to the measured function.
type pyUserKey struct {
	file string
	name string
	line int
}

// pyAcc holds one user function's measured numbers and the wait components that advice needs.
type pyAcc struct {
	hot             Hot
	callers         map[pyUserKey]*Caller
	spawnMS         float64 // waits on child processes started directly by this function
	waitsMS         float64 // waits anywhere under this function, including its callees
	blockedMS       float64 // time this function itself spent in sleeps, locks, reads or joins
	uncertainPoolMS float64 // Pool.map time that may be input preparation instead of a wait
	handsOff        bool    // it starts threads or hands work to a pool
}

// pythonSummary is the measured result for one live Python run.
type pythonSummary struct {
	Hot            []Hot
	Samples        int
	UnownedMS      float64
	ChildPct       float64
	ChildProcesses []ChildProcess
}

// summarisePython turns cProfile rows into self time per function, keeping only the repository's
// own code. The detailed path also measures waits and adds inclusive shares against the wall run;
// the two-value wrapper stays for older callers and offline row tests.
func summarisePython(rows []pyRow, repo string) ([]Hot, int) {
	s := summarisePythonProfile(rows, repo, 0)
	return s.Hot, s.Samples
}

// summarisePythonProfile is summarisePython plus the live measurements: blocked calls, child
// process waits, Pool.map uncertainty and thread hand-offs. wallMS is the workload's wall-clock
// run used for percentages, ceilings and the share thresholds; zero leaves those unset.
func summarisePythonProfile(rows []pyRow, repo string, wallMS float64) pythonSummary {
	totalSelfS := 0.0
	for _, r := range rows {
		totalSelfS += r.SelfS
	}
	merged := map[pyUserKey]*pyAcc{}
	for _, r := range rows {
		file := profileFile(repo, r.File)
		if file == "<outside>" {
			continue
		}
		key := pyUserKey{file: file, name: r.Function, line: r.Line}
		a := merged[key]
		if a == nil {
			a = &pyAcc{hot: Hot{Function: r.Function, File: file, Line: r.Line}, callers: map[pyUserKey]*Caller{}}
			merged[key] = a
		}
		a.hot.SelfMS += r.SelfS * 1000
		a.hot.TotalMS += r.TotalS * 1000
		a.hot.Calls += r.Calls
		if totalSelfS > 0 {
			a.hot.Share += r.SelfS / totalSelfS * 100
		}
		for _, c := range r.Callers {
			cfile := profileFile(repo, c.File)
			if cfile == "<outside>" {
				continue
			}
			ck := pyUserKey{file: cfile, name: c.Function, line: c.Line}
			caller := a.callers[ck]
			if caller == nil {
				caller = &Caller{Function: c.Function, File: cfile, Line: c.Line}
				a.callers[ck] = caller
			}
			caller.TotalMS += c.TotalS * 1000
			caller.Calls += c.Calls
		}
	}

	unowned := 0.0
	if len(merged) > 0 {
		pythonBlockedWaits(rows, repo, merged)
		unowned = pythonChildWaits(rows, repo, merged)
	}

	spawnTotal := 0.0
	hot := make([]Hot, 0, len(merged))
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
		if len(h.Callers) > 5 {
			h.Callers = h.Callers[:5]
		}
		if wallMS > 0 {
			h.TotalPct = 100 * h.TotalMS / wallMS
		}
		if h.TotalMS > 0 && a.blockedMS > 0 {
			pct := 100 * a.blockedMS / h.TotalMS
			if pct > 100 {
				pct = 100
			}
			h.BlockedPct = &pct
		}
		// Upstream's child_pct is the combined wait share: child processes plus blocked calls.
		// A function that mostly waits is passed over by `go` for either reason.
		combined := a.waitsMS + a.blockedMS
		if h.TotalMS > 0 && combined/h.TotalMS >= 0.01 {
			pct := 100 * combined / h.TotalMS
			if pct > 100 {
				pct = 100
			}
			h.ChildPct = &pct
		}
		h.spawnMS = a.spawnMS
		h.waitsMS = a.waitsMS
		h.blockedMS = a.blockedMS
		h.uncertainPoolMS = a.uncertainPoolMS
		h.handsOff = a.handsOff
		spawnTotal += a.spawnMS
		hot = append(hot, h)
	}
	sort.Slice(hot, func(i, j int) bool {
		if hot[i].TotalMS != hot[j].TotalMS {
			return hot[i].TotalMS > hot[j].TotalMS
		}
		if hot[i].SelfMS != hot[j].SelfMS {
			return hot[i].SelfMS > hot[j].SelfMS
		}
		if hot[i].File != hot[j].File {
			return hot[i].File < hot[j].File
		}
		if hot[i].Line != hot[j].Line {
			return hot[i].Line < hot[j].Line
		}
		return hot[i].Function < hot[j].Function
	})

	childProcesses := []ChildProcess{}
	reportChildPct := 0.0
	if wallMS > 0 {
		cache := map[string][]profileSpawnCall{}
		for _, h := range hot {
			if h.spawnMS <= 0 || h.spawnMS/wallMS < 0.01 {
				continue
			}
			calls, ok := cache[h.File]
			if !ok {
				calls = pythonSpawnSites(repo, h.File)
				cache[h.File] = calls
			}
			line := h.Line
			command := ""
			if siteLine, program, ok := profileSpawnSite(calls, h.Function, h.Line); ok && siteLine > 0 {
				line = siteLine
				if program != nil {
					command = *program
				}
			}
			childProcesses = append(childProcesses, ChildProcess{
				Command: command, File: h.File, Line: line, Function: h.Function,
				MS: h.spawnMS, Share: 100 * h.spawnMS / wallMS,
			})
		}
		sort.Slice(childProcesses, func(i, j int) bool {
			if childProcesses[i].MS != childProcesses[j].MS {
				return childProcesses[i].MS > childProcesses[j].MS
			}
			if childProcesses[i].File != childProcesses[j].File {
				return childProcesses[i].File < childProcesses[j].File
			}
			if childProcesses[i].Line != childProcesses[j].Line {
				return childProcesses[i].Line < childProcesses[j].Line
			}
			return childProcesses[i].Function < childProcesses[j].Function
		})
		if pct := 100 * (unowned + spawnTotal) / wallMS; pct >= 1 {
			if pct > 100 {
				pct = 100
			}
			reportChildPct = pct
		}
	}
	return pythonSummary{
		Hot: hot, Samples: len(rows), UnownedMS: unowned,
		ChildPct: reportChildPct, ChildProcesses: childProcesses,
	}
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
