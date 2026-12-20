// Package projects finds source projects under a folder and summarizes their analyze plans.
package projects

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
)

// Options controls a project scan.
type Options struct {
	Folders []string
	Depth   int
	// Results are saved worth-it JSON files whose repo/verdict annotate matching projects.
	Results []string
}

// Units is the readiness breakdown of one project.
type Units struct {
	Ready   int `json:"ready"`
	Caution int `json:"caution"`
	Blocked int `json:"blocked"`
	Keep    int `json:"keep"`
}

// Project is one discovered project.
type Project struct {
	Root     string `json:"root"`
	Name     string `json:"name"`
	Language string `json:"language"`
	Units    Units  `json:"units"`
	Files    int    `json:"files"`
	Lines    int    `json:"lines"`
	Exports  int    `json:"exports"`
	WorthIt  string `json:"worth_it,omitempty"`
}

// Skipped is a folder that could not be analyzed.
type Skipped struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// List is the JSON report of a scan.
type List struct {
	Projects []Project `json:"projects"`
	Skipped  []Skipped `json:"skipped,omitempty"`
}

var markers = []string{".git", "go.mod", "package.json", "pyproject.toml", "Cargo.toml", "pom.xml", "build.gradle", "build.gradle.kts", "Package.swift", "mix.exs", "Gemfile", "composer.json"}

func isProject(dir string) bool {
	for _, name := range markers {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "*.csproj"))
	return len(matches) > 0
}

// Discover finds project roots under each folder, skips build/vendor trees, and returns them sorted.
func Discover(folders []string, depth int) []string {
	if depth < 0 {
		depth = 0
	}
	seen := map[string]bool{}
	var out []string
	var walk func(string, int)
	walk = func(dir string, left int) {
		if seen[dir] {
			return
		}
		if isProject(dir) {
			seen[dir] = true
			out = append(out, dir)
			return
		}
		if left <= 0 {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "target" || name == "dist" || name == "build" || name == "__pycache__" {
				continue
			}
			walk(filepath.Join(dir, e.Name()), left-1)
		}
	}
	for _, folder := range folders {
		abs, err := filepath.Abs(folder)
		if err != nil {
			abs = folder
		}
		walk(abs, depth)
	}
	sort.Strings(out)
	return out
}

// List scans folders and runs analyze for each discovered project.
func ListScan(opts Options) (List, error) {
	var out List
	results := map[string]string{}
	for _, path := range opts.Results {
		raw, err := os.ReadFile(path)
		if err != nil {
			return out, err
		}
		var r struct {
			Repo    string `json:"repo"`
			Verdict string `json:"verdict"`
		}
		if err := json.Unmarshal(raw, &r); err != nil {
			return out, fmt.Errorf("%s: %w", path, err)
		}
		if r.Repo != "" {
			if abs, err := filepath.Abs(r.Repo); err == nil {
				results[abs] = r.Verdict
			}
		}
	}
	if len(opts.Folders) == 0 {
		return out, fmt.Errorf("projects needs at least one folder")
	}
	if opts.Depth < 0 {
		return out, fmt.Errorf("projects: depth must not be negative")
	}
	for _, folder := range opts.Folders {
		info, err := os.Stat(folder)
		if err != nil {
			return out, fmt.Errorf("projects: %s: %w", folder, err)
		}
		if !info.IsDir() {
			return out, fmt.Errorf("projects: %s is not a folder", folder)
		}
	}
	roots := Discover(opts.Folders, opts.Depth)
	if len(roots) == 0 {
		return out, fmt.Errorf("projects: no projects found under %s", strings.Join(opts.Folders, ", "))
	}
	for _, root := range roots {
		rep, err := analyze.Run(root)
		if err != nil {
			out.Skipped = append(out.Skipped, Skipped{Path: root, Why: err.Error()})
			continue
		}
		p := Project{Root: root, Name: filepath.Base(root), Language: rep.Language, Files: rep.Files, Lines: rep.Lines, WorthIt: results[root]}
		for _, u := range rep.Units {
			switch u.Status {
			case "ready":
				p.Units.Ready++
			case "caution":
				p.Units.Caution++
			case "blocked":
				p.Units.Blocked++
			case "keep":
				p.Units.Keep++
			}
			for _, e := range u.Exports {
				if e.Blocked == "" {
					p.Exports++
				}
			}
		}
		out.Projects = append(out.Projects, p)
	}
	return out, nil
}

// JSON renders a list as stable indented JSON.
func (l List) JSON() ([]byte, error) {
	return json.MarshalIndent(l, "", "  ")
}
