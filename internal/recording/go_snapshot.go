package recording

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// snapshotForManifest hashes what a recording of the manifest's unit depends on. Outside Go,
// repository imports are followed before `ran` files are added. Go packages follow the package
// and first-party module imports upstream's snapshot_with covers; `ran` paths are absolute real
// paths, as ran_in returns them.
func snapshotForManifest(manifest VerifyManifest, files, ran []string) (Snapshot, error) {
	if manifest.Language == LangGo {
		return snapshotGo(manifest, files, ran)
	}
	closure := ImportedClosure(manifest.Root, files, manifest.Language)
	root := realPath(manifest.Root)
	relativeRan := make([]string, 0, len(ran))
	for _, file := range ran {
		if !filepath.IsAbs(file) {
			file = filepath.Join(root, filepath.FromSlash(file))
		}
		relative, err := filepath.Rel(root, file)
		if err != nil || !withinRoot(root, file) {
			continue
		}
		relativeRan = append(relativeRan, filepath.ToSlash(relative))
	}
	return snapshotWithRan(manifest.Root, closure, relativeRan)
}

// snapshotGo hashes the selected unit files, the files that ran, the unit's Go package and the
// non-test Go sources of first-party packages it imports from its module. Paths in the snapshot
// are relative to the module root, as upstream's snapshot_with does when it finds the nearest
// go.mod above the unit.
func snapshotGo(manifest VerifyManifest, files, ran []string) (Snapshot, error) {
	root, err := filepath.Abs(manifest.Root)
	if err != nil {
		return Snapshot{}, err
	}
	root = filepath.Clean(root)
	realRoot := realPath(root)
	seen := make(map[string]bool, len(files)+len(ran))
	selected := make([]string, 0, len(files)+len(ran))
	add := func(path string) {
		key := filepath.Clean(path)
		if real, err := filepath.EvalSymlinks(key); err == nil {
			key = real
		}
		if seen[key] {
			return
		}
		seen[key] = true
		selected = append(selected, path)
	}
	for _, file := range files {
		if !filepath.IsAbs(file) {
			file = filepath.Join(root, filepath.FromSlash(file))
		}
		add(filepath.Clean(file))
	}
	for _, file := range ran {
		if !filepath.IsAbs(file) {
			file = filepath.Join(realRoot, filepath.FromSlash(file))
		}
		add(filepath.Clean(file))
	}
	packageDir := goUnitDir(root, manifest.Unit)
	moduleRoot, modulePath, err := findGoModule(packageDir)
	if err != nil {
		return Snapshot{}, err
	}
	all, err := goPackageFiles(moduleRoot, modulePath, packageDir, selected)
	if err != nil {
		return Snapshot{}, err
	}
	base := moduleRoot
	if realPath(moduleRoot) != moduleRoot {
		base = realPath(moduleRoot)
	}
	relative := make([]string, 0, len(all))
	for _, file := range all {
		if base != moduleRoot {
			resolved, err := filepath.EvalSymlinks(file)
			if err != nil {
				return Snapshot{}, err
			}
			file = resolved
		}
		path, err := filepath.Rel(base, file)
		if err != nil {
			return Snapshot{}, err
		}
		relative = append(relative, filepath.ToSlash(path))
	}
	return SnapshotFiles(base, relative)
}

// goUnitDir is the folder of the unit's package: the file's folder for a file unit, the unit
// folder itself otherwise.
func goUnitDir(root, unit string) string {
	path := filepath.Join(root, filepath.FromSlash(strings.TrimRight(unit, "/")))
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		if dir := filepath.Dir(path); dir != "" {
			return dir
		}
	}
	return path
}

// findGoModule walks from a package folder to its nearest go.mod and returns that module's
// folder and module path.
func findGoModule(dir string) (string, string, error) {
	current := filepath.Clean(dir)
	for {
		goMod := filepath.Join(current, "go.mod")
		if _, err := os.Stat(goMod); err == nil {
			raw, err := os.ReadFile(goMod)
			if err != nil {
				return "", "", err
			}
			module, ok := goModulePath(string(raw))
			if !ok {
				return "", "", fmt.Errorf("no `module` line in %s", goMod)
			}
			return current, module, nil
		} else if !os.IsNotExist(err) {
			return "", "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", "", fmt.Errorf("no go.mod above %s", dir)
		}
		current = parent
	}
}

// goModulePath reads the first value of a single-line go.mod `module` directive.
func goModulePath(text string) (string, bool) {
	text = strings.TrimPrefix(text, "\ufeff")
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if comment := strings.Index(line, "//"); comment >= 0 {
			line = line[:comment]
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "module" {
			continue
		}
		if strings.HasPrefix(fields[1], "\"") {
			module, err := strconv.Unquote(fields[1])
			return module, err == nil
		}
		return fields[1], true
	}
	return "", false
}

// goSourceName keeps package sources and excludes hidden, underscore, and test files.
func goSourceName(name string) bool {
	return !strings.HasPrefix(name, ".") &&
		!strings.HasPrefix(name, "_") &&
		strings.HasSuffix(name, ".go") &&
		!strings.HasSuffix(name, "_test.go")
}

// goPackageFiles returns the selected files, module metadata, the package's non-test sources
// and every first-party package they import, within the physical module directory. The result
// is sorted and absolute.
func goPackageFiles(moduleRoot, modulePath, packageDir string, selected []string) ([]string, error) {
	boundary := realPath(moduleRoot)
	localFile := func(file string) bool {
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		real, err := filepath.EvalSymlinks(file)
		return err == nil && withinRoot(boundary, real)
	}
	files := make(map[string]bool, len(selected)+1)
	files[filepath.Join(moduleRoot, "go.mod")] = true
	sum := filepath.Join(moduleRoot, "go.sum")
	if _, err := os.Stat(sum); err == nil {
		files[sum] = true
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	for _, file := range selected {
		files[file] = true
	}
	for file := range files {
		if !localFile(file) {
			return nil, fmt.Errorf("Go snapshot file %s is not readable inside %s", file, boundary)
		}
	}
	pending := []string{packageDir}
	seen := make(map[string]bool)
	for len(pending) > 0 {
		packagePath := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		canonical, err := filepath.EvalSymlinks(packagePath)
		if err != nil {
			return nil, err
		}
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		entries, err := os.ReadDir(packagePath)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !goSourceName(entry.Name()) || entry.Type().IsDir() {
				continue
			}
			file := filepath.Join(packagePath, entry.Name())
			if !localFile(file) {
				return nil, fmt.Errorf("Go snapshot file %s is not readable inside %s", file, boundary)
			}
			files[file] = true
			raw, err := os.ReadFile(file)
			if err != nil {
				return nil, err
			}
			if !utf8.Valid(raw) {
				return nil, fmt.Errorf("Go source %s is not UTF-8", file)
			}
			for _, imported := range goImports(file, raw) {
				relative, ok := stripGoModule(imported, modulePath)
				if !ok || hasParentComponent(relative) {
					continue
				}
				candidate := filepath.Join(moduleRoot, filepath.FromSlash(relative))
				info, err := os.Stat(candidate)
				if err != nil || !info.IsDir() {
					continue
				}
				real, err := filepath.EvalSymlinks(candidate)
				if err != nil || !withinRoot(boundary, real) {
					return nil, fmt.Errorf("Go import %s leaves %s", imported, boundary)
				}
				pending = append(pending, candidate)
			}
		}
	}
	out := make([]string, 0, len(files))
	for file := range files {
		out = append(out, file)
	}
	sort.Strings(out)
	return out, nil
}

// stripGoModule returns the part of an import path below modulePath.
func stripGoModule(imported, modulePath string) (string, bool) {
	if modulePath == "" {
		return "", false
	}
	if imported == modulePath {
		return "", true
	}
	if strings.HasPrefix(imported, modulePath+"/") {
		return imported[len(modulePath)+1:], true
	}
	return "", false
}

func hasParentComponent(path string) bool {
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return true
		}
	}
	return false
}

// goImports reads the import paths of one Go source file. A file the parser cannot read
// contributes no imports; callers still keep it in the snapshot.
func goImports(file string, source []byte) []string {
	tree, _ := parser.ParseFile(token.NewFileSet(), file, source, parser.ImportsOnly)
	if tree == nil {
		return nil
	}
	imports := make([]string, 0, len(tree.Imports))
	for _, spec := range tree.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err == nil {
			imports = append(imports, path)
		}
	}
	return imports
}
