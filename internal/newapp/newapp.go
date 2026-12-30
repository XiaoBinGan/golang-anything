// Package newapp creates a small Go app skeleton with a spec folder.
package newapp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/XiaoBinGan/golang-anything/internal/app"
)

// validName allows names that are safe as a module path element and a file
// name: ASCII letters, digits, '.', '_' and '-', starting with a letter or
// digit. Slashes, backslashes, whitespace, newlines and control characters
// are rejected.
var validNameOnce sync.Once
var validNameRE *regexp.Regexp

// validName compiles once on first use; zero-value vars keep this package init-task free.
func validName() *regexp.Regexp {
	validNameOnce.Do(func() { validNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`) })
	return validNameRE
}

// Outcome is the created app.
type Outcome struct {
	Name  string   `json:"name"`
	Dir   string   `json:"dir"`
	Files []string `json:"files"`
}

func validateName(name string) error {
	if name == "" {
		return fmt.Errorf("new: name must not be empty")
	}
	if !validName().MatchString(name) || strings.HasSuffix(name, ".") {
		return fmt.Errorf("new: invalid name %q: use ASCII letters, digits, '.', '_' or '-', starting with a letter or digit; no path separators, whitespace or control characters", name)
	}
	return nil
}

// modulePath derives a go.mod module path from a validated name.
func modulePath(name string) string { return "example.com/" + strings.ToLower(name) }

// New creates dir with go.mod, main.go and spec/SPEC.md, an example case and the app config. An
// existing non-empty folder is refused.
func New(dir, name string) (Outcome, error) {
	if strings.TrimSpace(dir) == "" {
		return Outcome{}, fmt.Errorf("new: target folder is required")
	}
	if name == "" {
		name = filepath.Base(dir)
	}
	if err := validateName(name); err != nil {
		return Outcome{}, err
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) > 0 {
		return Outcome{}, fmt.Errorf("new: %s is not empty", dir)
	}
	specDir := filepath.Join(dir, filepath.FromSlash(app.NewAppDir))
	if err := os.MkdirAll(specDir, 0o755); err != nil {
		return Outcome{}, err
	}
	files := []struct {
		rel  string
		body string
	}{
		{"go.mod", "module " + modulePath(name) + "\n\ngo 1.24\n"},
		{"main.go", "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"hello\") }\n"},
		{"spec/SPEC.md", "# " + name + "\n\nDescribe what this app does and the behavior its cases must pass.\n"},
		{"spec/cases/hello.json", "{\"name\":\"hello\",\"args\":[],\"stdout\":\"hello\\n\"}\n"},
	}
	out := Outcome{Name: name, Dir: dir}
	for _, f := range files {
		path := filepath.Join(dir, filepath.FromSlash(f.rel))
		if err := os.WriteFile(path, []byte(f.body), 0o644); err != nil {
			return Outcome{}, err
		}
		out.Files = append(out.Files, f.rel)
	}
	// Write the config only after the skeleton exists and the target was found
	// empty. Its presence makes app.CasesDir choose spec/cases for recordings.
	if err := app.NewConfig(name).Save(specDir); err != nil {
		return Outcome{}, err
	}
	out.Files = append(out.Files, filepath.ToSlash(filepath.Join(app.NewAppDir, app.ConfigFile)))
	return out, nil
}

// JSON renders an outcome.
func (o Outcome) JSON() ([]byte, error) { return json.MarshalIndent(o, "", "  ") }
