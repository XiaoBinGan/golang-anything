// Package explore summarizes the distinct call states visible in a crate's recorded cases.
package explore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cases"
)

// State is one distinct recorded call/outcome pair.
type State struct {
	Fn      string `json:"fn"`
	Args    string `json:"args"`
	Outcome string `json:"outcome"`
	Count   int    `json:"count"`
}

// Run groups recorded cases by function and argument/outcome shape, returning at most max states.
func Run(crateDir string, max int) ([]State, error) {
	if max < 0 {
		return nil, fmt.Errorf("explore: states must not be negative, got %d", max)
	}
	list, err := cases.Read(filepath.Join(crateDir, "cases.jsonl"))
	if err != nil {
		return nil, err
	}
	by := map[string]*State{}
	for _, c := range list {
		args, _ := json.Marshal(c.Args)
		out := "ok"
		if c.Err != "" {
			out = "error:" + c.Err
		} else if c.Panic != "" {
			out = "panic:" + c.Panic
		} else if b, err := json.Marshal(c.Ok); err == nil {
			out = "ok:" + string(b)
		}
		key := c.Fn + "\x00" + string(args) + "\x00" + out
		s := by[key]
		if s == nil {
			s = &State{Fn: c.Fn, Args: string(args), Outcome: out}
			by[key] = s
		}
		s.Count++
	}
	out := make([]State, 0, len(by))
	for _, s := range by {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Fn != out[j].Fn {
			return out[i].Fn < out[j].Fn
		}
		if out[i].Args != out[j].Args {
			return out[i].Args < out[j].Args
		}
		return out[i].Outcome < out[j].Outcome
	})
	if max > 0 && len(out) > max {
		out = out[:max]
	}
	return out, nil
}

// JSON renders states.
func JSON(states []State) ([]byte, error) { return json.MarshalIndent(states, "", "  ") }

// DOT renders a simple state graph grouped by function.
func DOT(states []State) string {
	var b strings.Builder
	b.WriteString("digraph states {\n")
	for i, s := range states {
		fmt.Fprintf(&b, "  s%d [label=%q];\n", i, s.Fn+"\\n"+s.Args+" -> "+s.Outcome)
	}
	b.WriteString("}\n")
	return b.String()
}

// WriteDOT writes the graph to path.
func WriteDOT(path string, states []State) error {
	return os.WriteFile(path, []byte(DOT(states)), 0o644)
}
