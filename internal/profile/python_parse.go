package profile

import (
	"encoding/json"
	"os"
	"strings"
)

// pyRow is one row of cProfile's stats as the wrapper writes it.
type pyRow struct {
	File     string  `json:"file"`
	Line     int     `json:"line"`
	Function string  `json:"function"`
	Calls    int     `json:"calls"`
	SelfS    float64 `json:"self_s"`
}

func readPythonProfile(path string) ([]pyRow, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rows []pyRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// summarisePython turns cProfile rows into self time per function, keeping only the repository's own code.
func summarisePython(rows []pyRow, repo string) ([]Hot, int) {
	var total float64
	for _, r := range rows {
		total += r.SelfS
	}
	if total <= 0 {
		return nil, 0
	}
	merged := map[string]*Hot{}
	for _, r := range rows {
		file := relTo(repo, r.File)
		if file == "<outside>" {
			continue
		}
		key := r.Function + "|" + file
		h, ok := merged[key]
		if !ok {
			h = &Hot{Function: r.Function, File: file, Line: r.Line}
			merged[key] = h
		}
		h.SelfMS += r.SelfS * 1000
		h.Share += r.SelfS / total * 100
	}
	out := make([]Hot, 0, len(merged))
	for _, h := range merged {
		out = append(out, *h)
	}
	sortHot(out)
	return out, len(rows)
}

// isPythonWorkload recognises `python3 script.py args...`, `python script.py`, or a bare `script.py`.
func isPythonWorkload(command []string) (script string, args []string, ok bool) {
	if len(command) == 0 {
		return "", nil, false
	}
	first := command[0]
	if strings.HasSuffix(first, ".py") && !strings.HasPrefix(first, "-") {
		return first, command[1:], true
	}
	base := first
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	isPython := base == "python" || base == "python3" || strings.HasPrefix(base, "python3.")
	if isPython && len(command) > 1 && !strings.HasPrefix(command[1], "-") && strings.HasSuffix(command[1], ".py") {
		return command[1], command[2:], true
	}
	return "", nil, false
}
