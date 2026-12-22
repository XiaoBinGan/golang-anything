package cache

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var dependencyKinds = []string{"dependencies", "build-dependencies", "dev-dependencies"}

// crateNames reads the package name and the distinct library name a crate
// builds under. ok is false when the manifest cannot be read, does not parse,
// or names no package; an empty slice means a path dependency inside the crate
// would share another crate's build, so it keeps a crate-local target.
func crateNames(dir string) ([]string, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "Cargo.toml"))
	if err != nil {
		return nil, false
	}
	doc, err := parseTOML(raw)
	if err != nil {
		return nil, false
	}
	pkg, ok := doc["package"].(map[string]any)
	if !ok {
		return nil, false
	}
	packageName, ok := pkg["name"].(string)
	if !ok {
		return nil, false
	}
	if hasInnerPathDependency(doc, dir) {
		return []string{}, true
	}
	libName := strings.ReplaceAll(packageName, "-", "_")
	if lib, ok := doc["lib"].(map[string]any); ok {
		if explicit, ok := lib["name"].(string); ok {
			libName = explicit
		}
	}
	names := []string{packageName}
	if libName != packageName {
		names = append(names, libName)
	}
	return names, true
}

type dependencyEntry struct {
	name  string
	table map[string]any
}

func dependencyEntries(doc map[string]any) []dependencyEntry {
	items := []map[string]any{doc}
	if targets, ok := doc["target"].(map[string]any); ok {
		for _, target := range targets {
			if cfg, ok := target.(map[string]any); ok {
				items = append(items, cfg)
			}
		}
	}
	var out []dependencyEntry
	for _, item := range items {
		for _, kind := range dependencyKinds {
			deps, ok := item[kind].(map[string]any)
			if !ok {
				continue
			}
			for name, raw := range deps {
				if table, ok := raw.(map[string]any); ok {
					out = append(out, dependencyEntry{name: name, table: table})
				}
			}
		}
	}
	return out
}

func hasInnerPathDependency(doc map[string]any, crateDir string) bool {
	for _, dep := range dependencyEntries(doc) {
		path, ok := dep.table["path"].(string)
		if !ok {
			continue
		}
		target := path
		if !filepath.IsAbs(target) {
			target = filepath.Join(crateDir, target)
		}
		if resolved, err := filepath.EvalSymlinks(target); err == nil {
			target = resolved
		} else {
			target = filepath.Clean(target)
		}
		relative, err := filepath.Rel(crateDir, target)
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// crateTypes reads [lib].crate-type. known is false when the manifest cannot be
// read or parsed, or crate-type is not an array, in which case PublishDated
// publishes every candidate kind.
func crateTypes(crateDir string) (types []string, known bool) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "Cargo.toml"))
	if err != nil {
		return nil, false
	}
	doc, err := parseTOML(raw)
	if err != nil {
		return nil, false
	}
	lib, ok := doc["lib"].(map[string]any)
	if !ok {
		return []string{"lib"}, true
	}
	rawTypes, ok := lib["crate-type"]
	if !ok {
		return []string{"lib"}, true
	}
	array, ok := rawTypes.([]any)
	if !ok {
		return nil, false
	}
	out := []string{}
	for _, rawType := range array {
		if value, ok := rawType.(string); ok {
			out = append(out, value)
		}
	}
	return out, true
}

func cargoLockfile(dir string) (string, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	manifest := filepath.Join(root, "Cargo.toml")
	raw, err := os.ReadFile(manifest)
	if err != nil {
		if os.IsNotExist(err) {
			return filepath.Join(root, "Cargo.lock"), nil
		}
		return "", err
	}
	doc, err := parseTOML(raw)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", manifest, err)
	}
	workspace, ok, err := parentWorkspace(root, doc)
	if err != nil {
		return "", err
	}
	if ok {
		return filepath.Join(workspace, "Cargo.lock"), nil
	}
	return filepath.Join(root, "Cargo.lock"), nil
}

func parentWorkspace(dir string, doc map[string]any) (string, bool, error) {
	_, workspaceIsTable := doc["workspace"]
	packageTable, _ := doc["package"].(map[string]any)
	var pointer any
	hasPointer := false
	if packageTable != nil {
		pointer, hasPointer = packageTable["workspace"]
	}
	if workspaceIsTable && hasPointer {
		return "", false, fmt.Errorf("conflicting Cargo workspace roots")
	}
	if hasPointer {
		relative, ok := pointer.(string)
		if !ok {
			return "", false, fmt.Errorf("invalid package.workspace")
		}
		root := relative
		if !filepath.IsAbs(root) {
			root = filepath.Join(dir, root)
		}
		canonical, err := filepath.EvalSymlinks(root)
		if err != nil {
			return "", false, err
		}
		raw, err := os.ReadFile(filepath.Join(canonical, "Cargo.toml"))
		if err != nil {
			return "", false, fmt.Errorf("missing explicit Cargo workspace manifest: %w", err)
		}
		parentDoc, err := parseTOML(raw)
		if err != nil {
			return "", false, fmt.Errorf("reading %s: %w", filepath.Join(canonical, "Cargo.toml"), err)
		}
		if _, ok := parentDoc["workspace"].(map[string]any); !ok {
			return "", false, fmt.Errorf("package.workspace does not point to a Cargo workspace")
		}
		return canonical, true, nil
	}
	if workspaceIsTable {
		return "", false, nil
	}
	requiresWorkspace := manifestRequiresWorkspace(doc, packageTable)
	for parent := filepath.Dir(dir); ; parent = filepath.Dir(parent) {
		raw, err := os.ReadFile(filepath.Join(parent, "Cargo.toml"))
		if err == nil {
			parentDoc, parseErr := parseTOML(raw)
			if parseErr != nil {
				return "", false, fmt.Errorf("reading %s: %w", filepath.Join(parent, "Cargo.toml"), parseErr)
			}
			if workspace, ok := parentDoc["workspace"].(map[string]any); ok {
				relative, relErr := filepath.Rel(parent, dir)
				if relErr != nil {
					return "", false, relErr
				}
				membership := workspaceMembership(workspace, relative)
				if membership == workspaceExcluded {
					break
				}
				if membership == workspaceListed || requiresWorkspace {
					return parent, true, nil
				}
				implicit, implicitErr := implicitMember(dir, parent, workspace)
				if implicitErr != nil {
					return "", false, implicitErr
				}
				if implicit {
					return parent, true, nil
				}
				break
			}
		} else if !os.IsNotExist(err) {
			return "", false, err
		}
		if parent == filepath.Dir(parent) {
			break
		}
	}
	if requiresWorkspace {
		return "", false, fmt.Errorf("cannot resolve inherited Cargo workspace settings")
	}
	return "", false, nil
}

func manifestRequiresWorkspace(doc, pkg map[string]any) bool {
	for name, value := range pkg {
		if name != "metadata" && inherited(value) {
			return true
		}
	}
	if inherited(doc["lints"]) {
		return true
	}
	for _, dep := range dependencyEntries(doc) {
		if inherited(dep.table) {
			return true
		}
	}
	return false
}

func inherited(value any) bool {
	table, ok := value.(map[string]any)
	if !ok {
		return false
	}
	workspace, ok := table["workspace"].(bool)
	return ok && workspace
}

type workspaceMatch int

const (
	workspaceListed workspaceMatch = iota
	workspaceExcluded
	workspaceUnlisted
)

func workspaceMembership(workspace map[string]any, relative string) workspaceMatch {
	rel := pathParts(relative)
	excluded := false
	literalMember := false
	for _, pattern := range stringArray(workspace["exclude"]) {
		if hasPathPrefix(pathParts(pattern), rel) {
			excluded = true
			break
		}
	}
	for _, pattern := range stringArray(workspace["members"]) {
		if hasPathPrefix(pathParts(pattern), rel) {
			literalMember = true
			break
		}
	}
	if excluded && !literalMember {
		return workspaceExcluded
	}
	for _, pattern := range stringArray(workspace["members"]) {
		if pathGlob(pathParts(pattern), rel) {
			return workspaceListed
		}
	}
	return workspaceUnlisted
}

func hasPathPrefix(prefix, path []string) bool {
	if len(prefix) > len(path) {
		return false
	}
	for i := range prefix {
		if prefix[i] != path[i] {
			return false
		}
	}
	return true
}

func pathParts(value string) []string {
	parts := strings.FieldsFunc(value, func(r rune) bool { return r == '/' || r == '\\' })
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" && part != "." {
			out = append(out, part)
		}
	}
	return out
}

func pathGlob(pattern, value []string) bool {
	if len(pattern) == 0 {
		return len(value) == 0
	}
	if pattern[0] == "**" {
		for skip := 0; skip <= len(value); skip++ {
			if pathGlob(pattern[1:], value[skip:]) {
				return true
			}
		}
		return false
	}
	if len(value) == 0 {
		return false
	}
	return nameGlob(pattern[0], value[0]) && pathGlob(pattern[1:], value[1:])
}

func nameGlob(pattern, value string) bool {
	for len(pattern) > 0 {
		switch pattern[0] {
		case '*':
			for skip := 0; skip <= len(value); skip++ {
				if nameGlob(pattern[1:], value[skip:]) {
					return true
				}
			}
			return false
		case '?':
			if len(value) == 0 {
				return false
			}
			pattern = pattern[1:]
			value = value[1:]
		default:
			if len(value) == 0 || pattern[0] != value[0] {
				return false
			}
			pattern = pattern[1:]
			value = value[1:]
		}
	}
	return len(value) == 0
}

// implicitMember follows path dependencies of workspace members, which Cargo
// adds to the workspace without listing them in members.
func implicitMember(dir, root string, workspace map[string]any) (bool, error) {
	pending := []string{root}
	if array, ok := workspace["members"].([]any); ok {
		for _, raw := range array {
			pattern, ok := raw.(string)
			if !ok {
				return false, fmt.Errorf("invalid Cargo workspace member")
			}
			if !strings.ContainsAny(pattern, "*?[") {
				pending = append(pending, filepath.Join(root, pattern))
				continue
			}
			prefix, literal := strings.CutSuffix(pattern, "/*")
			if !literal || strings.ContainsAny(prefix, "*?[") {
				// Conservatively bind complex member globs to the workspace.
				return true, nil
			}
			folder := filepath.Join(root, prefix)
			if info, err := os.Stat(folder); err != nil || !info.IsDir() {
				continue
			}
			entries, err := os.ReadDir(folder)
			if err != nil {
				return false, err
			}
			for _, entry := range entries {
				pending = append(pending, filepath.Join(root, prefix, entry.Name()))
				if len(pending) > 256 {
					return true, nil
				}
			}
		}
	}
	seen := map[string]bool{}
	workspaceDeps, _ := workspace["dependencies"].(map[string]any)
	for len(pending) > 0 {
		member := filepath.Clean(pending[len(pending)-1])
		pending = pending[:len(pending)-1]
		if seen[member] {
			continue
		}
		seen[member] = true
		if len(seen) > 256 || member == dir {
			return true, nil
		}
		if relative, err := filepath.Rel(root, member); err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			if workspaceMembership(workspace, relative) == workspaceExcluded {
				continue
			}
		}
		info, err := os.Stat(member)
		if err != nil || !info.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(member, "Cargo.toml"))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return false, err
		}
		doc, err := parseTOML(raw)
		if err != nil {
			return false, fmt.Errorf("reading %s: %w", filepath.Join(member, "Cargo.toml"), err)
		}
		if member != root {
			if _, nestedWorkspace := doc["workspace"]; nestedWorkspace {
				continue
			}
		}
		for _, path := range dependencyPaths(doc, member, root, workspaceDeps) {
			path = filepath.Clean(path)
			if insideDir(root, path) {
				pending = append(pending, path)
			}
		}
	}
	return false, nil
}

func dependencyPaths(doc map[string]any, memberDir, root string, workspaceDeps map[string]any) []string {
	var out []string
	for _, dep := range dependencyEntries(doc) {
		table := dep.table
		base := memberDir
		if inherited(table) {
			shared, ok := workspaceDeps[dep.name].(map[string]any)
			if !ok {
				continue
			}
			table = shared
			base = root
		}
		path, ok := table["path"].(string)
		if !ok {
			continue
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(base, path)
		}
		out = append(out, path)
	}
	return out
}

func insideDir(dir, path string) bool {
	relative, err := filepath.Rel(dir, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

func stringArray(value any) []string {
	array, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(array))
	for _, item := range array {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}
