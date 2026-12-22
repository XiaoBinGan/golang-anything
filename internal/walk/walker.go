package walk

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Entry is one filesystem object visited by a walk. Path uses the same form as
// the root passed to NewBuilder; Rel is slash-separated and "." for the root.
//
// For a symlink, Symlink is true. Without FollowLinks, Mode is the link's own
// mode. With FollowLinks, Mode is the target's mode, so IsDir and IsRegular
// describe what the walk traversed.
type Entry struct {
	Path    string
	Rel     string
	Name    string
	Depth   int
	Mode    fs.FileMode
	Symlink bool
}

// IsDir reports whether the entry is a directory (or a followed symlink to one).
func (e Entry) IsDir() bool { return e.Mode.IsDir() }

// IsRegular reports whether the entry is a regular file (or a followed
// symlink to one).
func (e Entry) IsRegular() bool { return e.Mode.IsRegular() }

// IsSymlink reports whether the filesystem entry itself is a symbolic link.
func (e Entry) IsSymlink() bool { return e.Symlink }

// WalkError is a non-fatal error at one point of a walk. Its Depth is the root
// (0) or the directory depth of the entry that could not be read. Op is one
// of "lstat", "stat", "readdir", "read-ignore" or "walk" (for a loop).
type WalkError struct {
	Path  string
	Depth int
	Op    string
	Err   error
}

func (e *WalkError) Error() string {
	if e.Op == "" {
		return fmt.Sprintf("%s: %v", e.Path, e.Err)
	}
	return fmt.Sprintf("%s %s: %v", e.Op, e.Path, e.Err)
}

func (e *WalkError) Unwrap() error { return e.Err }

// LoopError reports a symbolic-link cycle. Ancestor and Child are display
// paths under the walk root.
type LoopError struct {
	Ancestor string
	Child    string
}

func (e *LoopError) Error() string {
	return fmt.Sprintf("file system loop: %s points back to %s", e.Child, e.Ancestor)
}

// Result is either one entry (Err == nil) or one non-fatal walk error.
type Result struct {
	Entry Entry
	Err   error
}

// Builder configures a recursive walk. The defaults mirror the ignore crate's
// WalkBuilder and rust-anything's filtered walk: dot files are skipped,
// nested .ignore/.gitignore files are honored, Git ignore files only apply
// inside a Git repository, and symbolic links are not followed.
type Builder struct {
	root        string
	skipHidden  bool
	followLinks bool
	requireGit  bool
	gitIgnore   bool
	gitExclude  bool
	dotIgnore   bool
	maxDepth    int
	filter      func(Entry) bool
}

// NewBuilder creates a walk builder rooted at root.
func NewBuilder(root string) *Builder {
	return &Builder{
		root:       root,
		skipHidden: true,
		requireGit: true,
		gitIgnore:  true,
		gitExclude: true,
		dotIgnore:  true,
		maxDepth:   -1,
	}
}

// Hidden controls whether dot-prefixed entries below the root are skipped.
// The root itself is never skipped. It corresponds to WalkBuilder::hidden.
func (b *Builder) Hidden(skip bool) *Builder {
	b.skipHidden = skip
	return b
}

// FollowLinks controls whether symbolic links to directories are traversed.
// Cycles are reported as errors and are not entered.
func (b *Builder) FollowLinks(follow bool) *Builder {
	b.followLinks = follow
	return b
}

// GitIgnore controls reading .gitignore files.
func (b *Builder) GitIgnore(enabled bool) *Builder {
	b.gitIgnore = enabled
	return b
}

// GitExclude controls reading <repository>/.git/info/exclude.
func (b *Builder) GitExclude(enabled bool) *Builder {
	b.gitExclude = enabled
	return b
}

// Ignore controls reading .ignore files. They apply even outside a repository.
func (b *Builder) Ignore(enabled bool) *Builder {
	b.dotIgnore = enabled
	return b
}

// RequireGit controls whether .gitignore files are ignored outside a Git
// repository. A nested repository still activates its own ignore files.
func (b *Builder) RequireGit(require bool) *Builder {
	b.requireGit = require
	return b
}

// MaxDepth limits how deep below the root the walk descends. The root is
// depth 0. A negative depth removes the limit.
func (b *Builder) MaxDepth(depth int) *Builder {
	if depth < 0 {
		depth = -1
	}
	b.maxDepth = depth
	return b
}

// Filter keeps only entries for which keep returns true. Filtering a directory
// prunes its children. The root is never filtered.
func (b *Builder) Filter(keep func(Entry) bool) *Builder {
	b.filter = keep
	return b
}

// Build returns a walker over root. Files are visited depth first in name
// order. Filesystem and ignore-file errors do not abort the walk; they are
// yielded at the point where they occur.
func (b *Builder) Build() *Walker {
	state := newWalkState(b)
	state.run()
	return &Walker{results: state.results}
}

// Entries builds the walk and returns all entries and non-fatal errors.
func (b *Builder) Entries() []Result {
	return b.Build().Entries()
}

// Walk returns rust-anything's default walk of root.
func Walk(root string) []Result {
	return NewBuilder(root).Entries()
}

// Walker iterates over the results collected by Build.
type Walker struct {
	results []Result
	next    int
}

// Next returns the next entry or error, and false once the walk is exhausted.
func (w *Walker) Next() (Result, bool) {
	if w.next >= len(w.results) {
		return Result{}, false
	}
	result := w.results[w.next]
	w.next++
	return result, true
}

// Entries drains the remaining results in walk order.
func (w *Walker) Entries() []Result {
	if w.next == 0 {
		w.next = len(w.results)
		return append([]Result(nil), w.results...)
	}
	rest := append([]Result(nil), w.results[w.next:]...)
	w.next = len(w.results)
	return rest
}

// ignoreLayer holds the ignore files read in one directory. Layers run from
// outermost to the entry's directory; ignoredByLayers applies source
// precedence first and then picks the nearest directory for each source.
type ignoreLayer struct {
	dir        string
	hasGit     bool
	ignore     *ignoreRuleSet
	gitignore  *ignoreRuleSet
	gitExclude *ignoreRuleSet
}

type walkState struct {
	builder     *Builder
	displayRoot string
	absRoot     string
	matchRoot   string
	repoRoot    string
	parentDirs  []string
	results     []Result
}

func newWalkState(b *Builder) *walkState {
	displayRoot := filepath.Clean(b.root)
	absRoot, err := filepath.Abs(displayRoot)
	if err != nil {
		absRoot = displayRoot
	}
	matchRoot := absRoot
	if resolved, err := filepath.EvalSymlinks(absRoot); err == nil {
		matchRoot = resolved
	}
	repoRoot, hasRepo := findRepoRoot(matchRoot)
	state := &walkState{
		builder:     b,
		displayRoot: displayRoot,
		absRoot:     absRoot,
		matchRoot:   matchRoot,
		repoRoot:    repoRoot,
	}
	if hasRepo && matchRoot != repoRoot {
		state.parentDirs = directoriesBetween(repoRoot, matchRoot)
	}
	return state
}

func (s *walkState) run() {
	s.walk("", 0, nil, map[string]string{})
}

func (s *walkState) walk(rel string, depth int, layers []ignoreLayer, ancestors map[string]string) {
	displayPath := joinRel(s.displayRoot, rel)
	actualPath := joinRel(s.absRoot, rel)
	matchPath := joinRel(s.matchRoot, rel)

	info, err := os.Lstat(actualPath)
	if err != nil {
		s.addError(displayPath, depth, "lstat", err)
		return
	}

	isRoot := depth == 0
	entry := Entry{
		Path:    displayPath,
		Rel:     relForDisplay(rel),
		Name:    info.Name(),
		Depth:   depth,
		Mode:    info.Mode(),
		Symlink: info.Mode()&fs.ModeSymlink != 0,
	}

	if entry.Symlink && s.builder.followLinks {
		// Hidden and basename rules can suppress a broken symlink before it is
		// followed, just as the ignore crate does.
		if !isRoot {
			if s.skipHidden(entry.Name) || s.skippedByIgnore(matchPath, false, layers) {
				return
			}
		}
		targetInfo, err := os.Stat(actualPath)
		if err != nil {
			s.addError(displayPath, depth, "stat", err)
			return
		}
		if !isRoot && s.skippedByIgnore(matchPath, targetInfo.IsDir(), layers) {
			return
		}
		entry.Mode = targetInfo.Mode()
		if targetInfo.IsDir() {
			canonical, err := filepath.EvalSymlinks(actualPath)
			if err != nil {
				s.addError(displayPath, depth, "stat", err)
				return
			}
			if ancestor, loop := ancestors[canonical]; loop {
				s.addError(displayPath, depth, "walk", &LoopError{Ancestor: ancestor, Child: displayPath})
				return
			}
		}
	}

	if !isRoot && !(entry.Symlink && s.builder.followLinks) {
		if s.skipHidden(entry.Name) ||
			s.skippedByIgnore(matchPath, entry.IsDir(), layers) ||
			(s.builder.filter != nil && !s.builder.filter(entry)) {
			return
		}
	} else if !isRoot && s.builder.filter != nil && !s.builder.filter(entry) {
		return
	}

	s.results = append(s.results, Result{Entry: entry})
	if !entry.IsDir() {
		return
	}
	if s.builder.maxDepth >= 0 && depth >= s.builder.maxDepth {
		return
	}

	// Read first: an unreadable directory must yield its own readdir error,
	// not noisy errors from probing .ignore/.gitignore inside it.
	children, err := os.ReadDir(actualPath)
	if err != nil {
		s.addError(displayPath, depth, "readdir", err)
		return
	}

	canonicalDir := ""
	if canonical, err := filepath.EvalSymlinks(actualPath); err == nil {
		canonicalDir = canonical
	}
	if canonicalDir != "" {
		if _, exists := ancestors[canonicalDir]; exists && entry.Symlink && s.builder.followLinks {
			s.addError(displayPath, depth, "walk", &LoopError{Ancestor: ancestors[canonicalDir], Child: displayPath})
			return
		}
		ancestors[canonicalDir] = displayPath
		defer delete(ancestors, canonicalDir)
	}

	if isRoot {
		parentLayers, parentErrs := s.loadParentLayers()
		s.results = append(s.results, parentErrs...)
		layers = parentLayers
	}
	layer, layerErrs := s.loadDirLayer(matchPath, actualPath, displayPath, layers, depth)
	s.results = append(s.results, layerErrs...)
	layers = appendLayers(layers, layer)

	sort.Slice(children, func(i, j int) bool { return children[i].Name() < children[j].Name() })
	for _, child := range children {
		childRel := child.Name()
		if rel != "" {
			childRel = rel + "/" + child.Name()
		}
		s.walk(childRel, depth+1, layers, ancestors)
	}
}

func (s *walkState) skipHidden(name string) bool {
	return s.builder.skipHidden && strings.HasPrefix(name, ".")
}

func (s *walkState) skippedByIgnore(matchPath string, isDir bool, layers []ignoreLayer) bool {
	return ignoredByLayers(layers, matchPath, isDir, s.builder.requireGit)
}

// ignoredByLayers checks directories from the entry's parent up to the walk's
// outermost loaded layer. The nearest .ignore match beats every .gitignore
// match, which beats <git>/info/exclude, matching the ignore crate's
// precedence. Within each file the last matching line wins. Once a directory
// containing .git is reached, Git files above it no longer apply; .ignore
// files still do.
func ignoredByLayers(layers []ignoreLayer, absPath string, isDir, requireGit bool) bool {
	anyGit := !requireGit
	for _, layer := range layers {
		if layer.hasGit {
			anyGit = true
			break
		}
	}
	sawGit := false
	ignoreResult := ignoreNoMatch
	gitResult := ignoreNoMatch
	excludeResult := ignoreNoMatch
	for i := len(layers) - 1; i >= 0; i-- {
		layer := &layers[i]
		rel, ok := relativeUnder(layer.dir, absPath)
		if !ok {
			continue
		}
		if ignoreResult == ignoreNoMatch {
			if match := layer.ignore.match(rel, isDir); match != ignoreNoMatch {
				ignoreResult = match
			}
		}
		if anyGit && !sawGit {
			if gitResult == ignoreNoMatch {
				if match := layer.gitignore.match(rel, isDir); match != ignoreNoMatch {
					gitResult = match
				}
			}
			if excludeResult == ignoreNoMatch {
				if match := layer.gitExclude.match(rel, isDir); match != ignoreNoMatch {
					excludeResult = match
				}
			}
		}
		if layer.hasGit {
			sawGit = true
		}
	}
	switch {
	case ignoreResult != ignoreNoMatch:
		return ignoreResult == ignoreExcluded
	case gitResult != ignoreNoMatch:
		return gitResult == ignoreExcluded
	case excludeResult != ignoreNoMatch:
		return excludeResult == ignoreExcluded
	default:
		return false
	}
}

func (s *walkState) loadParentLayers() ([]ignoreLayer, []Result) {
	var layers []ignoreLayer
	var results []Result
	for _, dir := range s.parentDirs {
		layer := ignoreLayer{dir: dir, hasGit: dir == s.repoRoot}
		if s.builder.gitIgnore {
			rules, err := loadIgnoreRules(filepath.Join(dir, ".gitignore"))
			if err != nil {
				results = append(results, errorResult(filepath.Join(dir, ".gitignore"), 0, "read-ignore", err))
			}
			layer.gitignore = rules
		}
		if layer.hasGit && s.builder.gitExclude {
			exclude := filepath.Join(dir, ".git", "info", "exclude")
			rules, err := loadIgnoreRules(exclude)
			if err != nil {
				results = append(results, errorResult(exclude, 0, "read-ignore", err))
			}
			layer.gitExclude = rules
		}
		layers = append(layers, layer)
	}
	return layers, results
}

func (s *walkState) loadDirLayer(matchDir, actualDir, displayDir string, layers []ignoreLayer, depth int) (ignoreLayer, []Result) {
	layer := ignoreLayer{dir: matchDir, hasGit: hasGitMarker(matchDir)}
	var results []Result

	read := func(rel string) *ignoreRuleSet {
		rules, err := loadIgnoreRules(filepath.Join(actualDir, filepath.FromSlash(rel)))
		if err != nil {
			results = append(results, errorResult(joinRel(displayDir, rel), depth, "read-ignore", err))
		}
		return rules
	}

	if s.builder.dotIgnore {
		layer.ignore = read(".ignore")
	}
	gitActive := !s.builder.requireGit || layer.hasGit || layersHaveGit(layers)
	if s.builder.gitIgnore && gitActive {
		layer.gitignore = read(".gitignore")
	}
	if layer.hasGit && s.builder.gitExclude {
		layer.gitExclude = read(".git/info/exclude")
	}
	return layer, results
}

func layersHaveGit(layers []ignoreLayer) bool {
	for _, layer := range layers {
		if layer.hasGit {
			return true
		}
	}
	return false
}

func appendLayers(layers []ignoreLayer, layer ignoreLayer) []ignoreLayer {
	next := make([]ignoreLayer, len(layers)+1)
	copy(next, layers)
	next[len(layers)] = layer
	return next
}

func hasGitMarker(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// findRepoRoot returns the nearest directory containing a .git file or
// directory. Ignore files above that directory never apply to the walk.
func findRepoRoot(start string) (string, bool) {
	dir := start
	for {
		if hasGitMarker(dir) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// directoriesBetween returns the directories from root down to the parent of
// leaf. root is excluded when leaf is root; leaf itself is never included.
func directoriesBetween(root, leaf string) []string {
	var reversed []string
	for dir := filepath.Dir(leaf); ; dir = filepath.Dir(dir) {
		if dir == root {
			reversed = append(reversed, dir)
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		reversed = append(reversed, dir)
	}
	dirs := make([]string, len(reversed))
	for i := range reversed {
		dirs[len(reversed)-1-i] = reversed[i]
	}
	return dirs
}

func relativeUnder(dir, absPath string) (string, bool) {
	rel, err := filepath.Rel(dir, absPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func joinRel(base, rel string) string {
	if rel == "" {
		return base
	}
	return filepath.Join(base, filepath.FromSlash(rel))
}

func relForDisplay(rel string) string {
	if rel == "" {
		return "."
	}
	return rel
}

func errorResult(path string, depth int, op string, err error) Result {
	return Result{Err: &WalkError{Path: path, Depth: depth, Op: op, Err: err}}
}

func (s *walkState) addError(path string, depth int, op string, err error) {
	s.results = append(s.results, errorResult(path, depth, op, err))
}

// IsLoop reports whether err contains a symbolic-link loop error.
func IsLoop(err error) bool {
	var loop *LoopError
	return errors.As(err, &loop)
}
