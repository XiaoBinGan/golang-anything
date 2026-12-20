// Package newapp creates a small Go app skeleton with a spec folder.
package newapp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Outcome is the created app.
type Outcome struct {
	Name  string   `json:"name"`
	Dir   string   `json:"dir"`
	Files []string `json:"files"`
}

// New creates dir with go.mod, main.go and spec/SPEC.md plus an example case. An existing non-empty
// folder is refused.
func New(dir, name string) (Outcome, error) {
	if name == "" {
		name = filepath.Base(dir)
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return Outcome{}, fmt.Errorf("new: %s is not empty", dir)
	}
	for _, sub := range []string{"spec/cases"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return Outcome{}, err
		}
	}
	files := map[string]string{
		"go.mod":                "module example.com/" + strings.ToLower(strings.ReplaceAll(name, " ", "-")) + "\n\ngo 1.26\n",
		"main.go":               "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"hello\") }\n",
		"spec/SPEC.md":          "# " + name + "\n\nDescribe what this app does and the behavior its cases must pass.\n",
		"spec/cases/hello.json": "{\"name\":\"hello\",\"args\":[],\"stdout\":\"hello\\n\"}\n",
	}
	out := Outcome{Name: name, Dir: dir}
	for rel, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			return Outcome{}, err
		}
		out.Files = append(out.Files, rel)
	}
	return out, nil
}

// JSON renders an outcome.
func (o Outcome) JSON() ([]byte, error) { return json.MarshalIndent(o, "", "  ") }
