package ts

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FileKind classifies a discovered TS/JS file.
type FileKind string

const (
	FileSource FileKind = "source"
	FileTest   FileKind = "test"
	FileUI     FileKind = "ui"
)

// Package is a folder with a package.json.
type Package struct {
	Name       string
	Dir        string
	SrcRoot    string
	Deps       []string
	DevDeps    []string
	Namespaces []string
}

// SourceFile is one discovered source file relative to the root.
type SourceFile struct {
	Path    string
	Package int
	Kind    FileKind
}

// Workspace is the discovered packages and files.
type Workspace struct {
	Packages []Package
	Files    []SourceFile
}

var skipDirs = map[string]bool{"node_modules": true, "fixtures": true, "__fixtures__": true, "__snapshots__": true, "playground": true, "examples": true}
var outputDirs = map[string]bool{"dist": true, "build": true, "out": true, "target": true, "coverage": true}
var sourceExts = map[string]bool{"ts": true, "mts": true, "cts": true, "js": true, "mjs": true, "cjs": true}
var uiExts = map[string]bool{"tsx": true, "jsx": true, "vue": true, "svelte": true, "astro": true}
var testDirs = map[string]bool{"test": true, "tests": true, "__tests__": true, "e2e": true}

// Skips reports whether discovery skips a folder named name under parent.
func Skips(top, parent, name string) bool {
	if skipDirs[name] {
		return true
	}
	if outputDirs[name] && (parent == top || fileExists(filepath.Join(parent, "package.json"))) {
		return true
	}
	return false
}
func fileExists(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }

// ClassifyFile classifies a relative source path; declarations, configs and unknown files return ok=false.
func ClassifyFile(rel string) (FileKind, bool) {
	name := filepath.Base(rel)
	if strings.HasSuffix(name, ".d.ts") || strings.HasSuffix(name, ".d.mts") || strings.HasSuffix(name, ".d.cts") {
		return "", false
	}
	if strings.Contains(name, ".config.") || strings.HasPrefix(name, ".") {
		return "", false
	}
	ext := strings.TrimPrefix(filepath.Ext(name), ".")
	isTest := strings.Contains(name, ".test.") || strings.Contains(name, ".spec.")
	for _, part := range strings.Split(strings.ReplaceAll(rel, "\\", "/"), "/") {
		if testDirs[part] {
			isTest = true
		}
	}
	if sourceExts[ext] {
		if isTest {
			return FileTest, true
		}
		return FileSource, true
	}
	if uiExts[ext] {
		if isTest {
			return FileTest, true
		}
		return FileUI, true
	}
	return "", false
}

type packageJSON struct {
	Name                 string            `json:"name"`
	Dependencies         map[string]string `json:"dependencies"`
	PeerDependencies     map[string]string `json:"peerDependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
	DevDependencies      map[string]string `json:"devDependencies"`
}

func readPackage(root, rel string) (*Package, error) {
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, err
	}
	raw = []byte(strings.TrimPrefix(string(raw), "\ufeff"))
	var p packageJSON
	if json.Unmarshal(raw, &p) != nil {
		return nil, nil
	}
	dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(rel)))
	if dir == "." {
		dir = ""
	}
	srcRoot := dir
	srcDir := filepath.Join(root, filepath.FromSlash(dir), "src")
	if st, err := os.Stat(srcDir); err == nil && st.IsDir() {
		if dir == "" {
			srcRoot = "src"
		} else {
			srcRoot = dir + "/src"
		}
	}
	keys := func(m map[string]string) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		// A manifest without a usable name still belongs to the workspace. Upstream
		// calls the repository root "root" and a nested package by its folder, so
		// workspace dependency filtering and reports keep a stable identity.
		if dir == "" {
			name = "root"
		} else {
			name = dir
		}
	}
	deps := append(append(keys(p.Dependencies), keys(p.PeerDependencies)...), keys(p.OptionalDependencies)...)
	deps = uniqueSorted(deps)
	return &Package{Name: name, Dir: dir, SrcRoot: srcRoot, Deps: deps, DevDeps: keys(p.DevDependencies)}, nil
}
func uniqueSorted(in []string) []string {
	m := map[string]bool{}
	for _, s := range in {
		m[s] = true
	}
	out := make([]string, 0, len(m))
	for s := range m {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// Discover walks root for package.json manifests and TS/JS source files.
func Discover(root string) (Workspace, error) {
	var manifests, candidates []string
	kinds := map[string]FileKind{}
	top, err := filepath.Abs(root)
	if err != nil {
		return Workspace{}, err
	}
	err = filepath.WalkDir(top, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			// A missing permission on one nested folder must not hide the rest of
			// the workspace. The root itself still reports its error.
			if path == top {
				return err
			}
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if path != top && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() && path != top && Skips(top, filepath.Dir(path), d.Name()) {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(top, path)
		rel = filepath.ToSlash(rel)
		if rel == "package.json" || strings.HasSuffix(rel, "/package.json") {
			manifests = append(manifests, rel)
			return nil
		}
		if kind, ok := ClassifyFile(rel); ok {
			candidates = append(candidates, rel)
			kinds[rel] = kind
		}
		return nil
	})
	if err != nil {
		return Workspace{}, err
	}
	sort.Strings(manifests)
	sort.Strings(candidates)
	var packages []Package
	for _, rel := range manifests {
		if p, err := readPackage(top, rel); err == nil && p != nil {
			packages = append(packages, *p)
		}
	}
	rootPkg := false
	for _, p := range packages {
		if p.Dir == "" {
			rootPkg = true
		}
	}
	if !rootPkg {
		name := "root"
		if real, err := filepath.EvalSymlinks(top); err == nil {
			name = filepath.Base(real)
		}
		src := ""
		if st, err := os.Stat(filepath.Join(top, "src")); err == nil && st.IsDir() {
			src = "src"
		}
		packages = append(packages, Package{Name: name, Dir: "", SrcRoot: src})
	}
	sort.Slice(packages, func(i, j int) bool { return packages[i].Dir < packages[j].Dir })
	var files []SourceFile
	for _, rel := range candidates {
		files = append(files, SourceFile{Path: rel, Package: owning(packages, rel), Kind: kinds[rel]})
	}
	return Workspace{Packages: packages, Files: files}, nil
}
func owning(pkgs []Package, rel string) int {
	best, bestLen := 0, -1
	for i, p := range pkgs {
		if p.Dir == "" {
			if bestLen < 0 {
				best, bestLen = i, 0
			}
			continue
		}
		if strings.HasPrefix(rel, p.Dir+"/") && len(p.Dir) > bestLen {
			best, bestLen = i, len(p.Dir)
		}
	}
	return best
}
