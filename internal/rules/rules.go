// Package rules reads and appends the port rules learned from corrections.
package rules

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const header = "# Port rules\n\nBehavior the port must keep exactly, learned from corrections. Add one with `golang-anything rules --add`.\n\n"

// Outcome is the result of a rules read/add.
type Outcome struct {
	File    string   `json:"file"`
	Rules   []string `json:"rules"`
	Added   []string `json:"added,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
}

// File returns the rules file for root.
func File(root string) string { return filepath.Join(root, "RULES.md") }

func parse(text string) []string {
	var out []string
	for _, line := range strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") {
			r := strings.TrimSpace(strings.TrimSpace(t)[2:])
			if r != "" {
				out = append(out, r)
			}
		}
	}
	return out
}

// Read loads rules from <root>/RULES.md.
func Read(root string) ([]string, error) {
	raw, err := os.ReadFile(File(root))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parse(string(raw)), nil
}

// Add appends unique rules, writing RULES.md when needed.
func Add(root string, adds []string) (Outcome, error) {
	path := File(root)
	existing, err := Read(root)
	if err != nil {
		return Outcome{}, err
	}
	out := Outcome{File: path, Rules: existing}
	seen := map[string]bool{}
	for _, r := range existing {
		seen[r] = true
	}
	for _, raw := range adds {
		r := strings.Join(strings.Fields(raw), " ")
		if r == "" {
			return Outcome{}, fmt.Errorf("rules: --add needs a non-empty rule")
		}
		if seen[r] {
			out.Skipped = append(out.Skipped, r)
			continue
		}
		seen[r] = true
		out.Rules = append(out.Rules, r)
		out.Added = append(out.Added, r)
	}
	// Reading the list must not create RULES.md. Write only when an add actually
	// changed the rules.
	if len(out.Added) > 0 {
		var b strings.Builder
		b.WriteString(header)
		for _, r := range out.Rules {
			fmt.Fprintf(&b, "- %s\n", r)
		}
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			return Outcome{}, err
		}
	}
	return out, nil
}

// JSON renders an outcome.
func (o Outcome) JSON() ([]byte, error) { return json.MarshalIndent(o, "", "  ") }
