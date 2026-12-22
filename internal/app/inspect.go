package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// InspectOptions filters recorded app cases.
type InspectOptions struct {
	Name string
	Exit *int
}

// Inspect reads <repo>/golang-anything-cases/cases.json and returns matching cases.
func Inspect(repo string, opts InspectOptions) ([]Case, error) {
	raw, err := os.ReadFile(filepath.Join(CasesDir(repo), "cases.json"))
	if err != nil {
		return nil, err
	}
	var cases []Case
	if err := json.Unmarshal(raw, &cases); err != nil {
		return nil, fmt.Errorf("cases.json: %w", err)
	}
	var out []Case
	for _, c := range cases {
		if opts.Name != "" && !strings.Contains(c.Name, opts.Name) {
			continue
		}
		if opts.Exit != nil && c.Exit != *opts.Exit {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}
