package walk

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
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
	gitGlobal   bool
	dotIgnore   bool
	maxDepth    int
	filter      func(Entry) bool
	threads     int
}

// NewBuilder creates a walk builder rooted at root.
func NewBuilder(root string) *Builder {
	return &Builder{
		root:       root,
		skipHidden: true,
		requireGit: true,
		gitIgnore:  true,
		gitExclude: true,
		gitGlobal:  true,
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

// GitExclude controls reading <repository>/.git/info/exclude. For a linked
// worktree this is the common Git directory's info/exclude, not the worktree's
// .git file.
func (b *Builder) GitExclude(enabled bool) *Builder {
	b.gitExclude = enabled
	return b
}

// GitGlobal controls reading Git's global excludes file. As in Git, it only
// applies to a repository (or when RequireGit is false), and has lower
// precedence than .ignore, .gitignore and .git/info/exclude.
func (b *Builder) GitGlobal(enabled bool) *Builder {
	b.gitGlobal = enabled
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
// prunes its children. The root is never filtered. The callback may run on
// several goroutines when the walk is parallel, so it must be safe for
// concurrent use.
func (b *Builder) Filter(keep func(Entry) bool) *Builder {
	b.filter = keep
	return b
}

// Threads sets the number of walker goroutines. Zero chooses
// min(runtime.NumCPU, 4), like rust-anything's entries iterator. One keeps the
// walk serial. Small trees are always walked on the calling goroutine.
func (b *Builder) Threads(n int) *Builder {
	if n < 0 {
		n = 0
	}
	b.threads = n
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
	hasGitDir  bool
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

	rulesOff   bool
	global     *ignoreRuleSet
	globalRoot string
	stopSerial bool
	stop       bool
	dirCount   int
	threads    int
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
		rulesOff:    ignoreRulesDisabled(),
	}
	if hasRepo && matchRoot != repoRoot {
		state.parentDirs = directoriesBetween(repoRoot, matchRoot)
	}
	if b.threads > 0 {
		state.threads = b.threads
	} else {
		state.threads = runtime.NumCPU()
		if state.threads > parallelThreads {
			state.threads = parallelThreads
		}
	}
	if state.threads < 1 {
		state.threads = 1
	}
	if b.gitGlobal && !state.rulesOff {
		state.global, state.globalRoot = loadGlobalIgnoreRules()
	}
	return state
}

const (
	// rust-anything walks serially until the 65th directory, then lets the
	// ignore crate fan the rest out over at most four workers.
	serialDirs      = 64
	parallelThreads = 4
)

type walkTask struct {
	rel       string
	depth     int
	layers    []ignoreLayer
	ancestors map[string]string
}

func (s *walkState) run() {
	if s.threads <= 1 {
		s.runSerial(false)
		return
	}
	// Probe serially until the 65th directory. Small trees therefore keep
	// their errors in place and never start a worker goroutine.
	s.runSerial(true)
	if !s.stop {
		return
	}
	// The serial probe is discarded: the parallel walk starts at the root so
	// its output is the complete tree, not a continuation of partial output.
	s.results = nil
	s.stop = false
	s.stopSerial = false
	s.dirCount = 0
	s.runParallel()
}

func (s *walkState) runSerial(stopAfterDirs bool) {
	s.stopSerial = stopAfterDirs
	stack := []walkTask{{ancestors: map[string]string{}}}
	for len(stack) > 0 && !s.stop {
		last := len(stack) - 1
		task := stack[last]
		stack = stack[:last]
		batch, children := s.processTask(task)
		s.results = append(s.results, batch...)
		if s.stop {
			break
		}
		// Push in reverse so the first name is popped first, preserving the
		// depth-first, file-name order of the non-parallel walk.
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, children[i])
		}
	}
}

type taskResult struct {
	results  []Result
	children []walkTask
}

func (s *walkState) runParallel() {
	jobs := make(chan walkTask)
	finished := make(chan taskResult)
	var workers sync.WaitGroup
	for i := 0; i < s.threads; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for task := range jobs {
				batch, children := s.processTask(task)
				finished <- taskResult{results: batch, children: children}
			}
		}()
	}

	queue := []walkTask{{ancestors: map[string]string{}}}
	pending := 1
	for pending > 0 {
		var send chan<- walkTask
		var next walkTask
		if len(queue) > 0 {
			send = jobs
			next = queue[0]
		}
		select {
		case send <- next:
			queue = queue[1:]
		case result := <-finished:
			pending--
			s.results = append(s.results, result.results...)
			if len(result.children) > 0 {
				queue = append(queue, result.children...)
				pending += len(result.children)
			}
		}
	}
	close(jobs)
	workers.Wait()
	sortParallelResults(s.results)
}

// sortParallelResults restores the serial walk's observable order. Rust
// compares Path values component by component, which keeps a directory's
// descendants before a similarly named sibling ("a/inner" precedes "a-b").
// Errors follow all entries, as in rust-anything's parallel collector.
func sortParallelResults(results []Result) {
	sort.SliceStable(results, func(i, j int) bool {
		left, right := results[i], results[j]
		switch {
		case left.Err == nil && right.Err == nil:
			return comparePathComponents(left.Entry.Rel, right.Entry.Rel) < 0
		case left.Err == nil:
			return true
		case right.Err == nil:
			return false
		default:
			return false
		}
	})
}

func comparePathComponents(left, right string) int {
	if left == "." {
		left = ""
	}
	if right == "." {
		right = ""
	}
	ls := strings.Split(left, "/")
	rs := strings.Split(right, "/")
	if left == "" {
		ls = nil
	}
	if right == "" {
		rs = nil
	}
	for i := 0; i < len(ls) && i < len(rs); i++ {
		if ls[i] < rs[i] {
			return -1
		}
		if ls[i] > rs[i] {
			return 1
		}
	}
	switch {
	case len(ls) < len(rs):
		return -1
	case len(ls) > len(rs):
		return 1
	default:
		return 0
	}
}

// processTask visits one entry. A directory task also reads that directory
// and returns its children as independent tasks, so workers never share a
// mutable directory stack.
func (s *walkState) processTask(task walkTask) ([]Result, []walkTask) {
	var batch []Result
	rel, depth := task.rel, task.depth
	layers, ancestors := task.layers, task.ancestors
	displayPath := joinRel(s.displayRoot, rel)
	actualPath := joinRel(s.absRoot, rel)
	matchPath := joinRel(s.matchRoot, rel)

	info, err := os.Lstat(actualPath)
	if err != nil {
		batch = append(batch, errorResult(displayPath, depth, "lstat", err))
		return batch, nil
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
		// Hidden and basename rules suppress a broken symlink before it is
		// followed, just as the ignore crate does.
		if !isRoot {
			if s.skipHidden(entry.Name) || s.skippedByIgnore(matchPath, false, layers) {
				return nil, nil
			}
		}
		targetInfo, err := os.Stat(actualPath)
		if err != nil {
			batch = append(batch, errorResult(displayPath, depth, "stat", err))
			return batch, nil
		}
		if !isRoot && s.skippedByIgnore(matchPath, targetInfo.IsDir(), layers) {
			return nil, nil
		}
		entry.Mode = targetInfo.Mode()
		if targetInfo.IsDir() {
			canonical, err := filepath.EvalSymlinks(actualPath)
			if err != nil {
				batch = append(batch, errorResult(displayPath, depth, "stat", err))
				return batch, nil
			}
			if ancestor, loop := ancestors[canonical]; loop {
				batch = append(batch, errorResult(displayPath, depth, "walk", &LoopError{Ancestor: ancestor, Child: displayPath}))
				return batch, nil
			}
		}
	}

	if !isRoot {
		if !(entry.Symlink && s.builder.followLinks) {
			if s.skipHidden(entry.Name) || s.skippedByIgnore(matchPath, entry.IsDir(), layers) {
				return nil, nil
			}
		}
		if s.projectSkipped(entry, actualPath) {
			return nil, nil
		}
		if s.rulesOff && neverFolder(rel) {
			return nil, nil
		}
		if s.builder.filter != nil && !s.builder.filter(entry) {
			return nil, nil
		}
	}

	batch = append(batch, Result{Entry: entry})
	if !entry.IsDir() {
		return batch, nil
	}
	if s.stopSerial {
		s.dirCount++
		if s.dirCount >= serialDirs+1 {
			s.stop = true
			return batch, nil
		}
	}
	if s.builder.maxDepth >= 0 && depth >= s.builder.maxDepth {
		return batch, nil
	}

	// Read first: an unreadable directory yields its own readdir error, not
	// noisy errors from probing ignore files inside it.
	children, err := os.ReadDir(actualPath)
	if err != nil {
		batch = append(batch, errorResult(displayPath, depth, "readdir", err))
		return batch, nil
	}

	nextAncestors := ancestors
	if canonical, err := filepath.EvalSymlinks(actualPath); err == nil {
		if ancestor, exists := ancestors[canonical]; exists && entry.Symlink && s.builder.followLinks {
			batch = append(batch, errorResult(displayPath, depth, "walk", &LoopError{Ancestor: ancestor, Child: displayPath}))
			return batch, nil
		}
		nextAncestors = copyAncestors(ancestors)
		nextAncestors[canonical] = displayPath
	}

	if isRoot && !s.rulesOff {
		parentLayers, parentErrs := s.loadParentLayers()
		batch = append(batch, parentErrs...)
		layers = parentLayers
	}
	if !s.rulesOff {
		layer, layerErrs := s.loadDirLayer(matchPath, actualPath, displayPath, layers, depth)
		batch = append(batch, layerErrs...)
		layers = appendLayers(layers, layer)
	}

	sort.Slice(children, func(i, j int) bool { return children[i].Name() < children[j].Name() })
	tasks := make([]walkTask, 0, len(children))
	for _, child := range children {
		childRel := child.Name()
		if rel != "" {
			childRel = rel + "/" + child.Name()
		}
		tasks = append(tasks, walkTask{
			rel:       childRel,
			depth:     depth + 1,
			layers:    layers,
			ancestors: nextAncestors,
		})
	}
	return batch, tasks
}

func copyAncestors(source map[string]string) map[string]string {
	copy := make(map[string]string, len(source)+1)
	for path, display := range source {
		copy[path] = display
	}
	return copy
}

func (s *walkState) projectSkipped(entry Entry, actualPath string) bool {
	if entry.Depth == 0 || !entry.IsDir() {
		return false
	}
	// A generated bridge crate reuses the original's names. Walking a crate
	// directly (depth 0 above) still sees every file in it.
	if manifestIsFile(filepath.Join(actualPath, "rust-anything.json")) {
		return true
	}
	// Once rust-anything records an app or front door in a repository, its
	// top-level rust/ folder is all generated state and port output.
	if entry.Depth != 1 || entry.Name != "rust" {
		return false
	}
	return manifestIsFile(filepath.Join(actualPath, "app-cases", "rust-anything.json")) ||
		manifestIsFile(filepath.Join(actualPath, "app", "rust-anything.json"))
}

func manifestIsFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func neverFolder(rel string) bool {
	if rel == "" {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if NeverHoldsSource(part) {
			return true
		}
	}
	return false
}

func (s *walkState) skipHidden(name string) bool {
	return s.builder.skipHidden && strings.HasPrefix(name, ".")
}

func (s *walkState) skippedByIgnore(matchPath string, isDir bool, layers []ignoreLayer) bool {
	if s.rulesOff {
		return false
	}
	return ignoredByLayersWithGlobal(layers, matchPath, isDir, s.builder.requireGit, s.global, s.globalRoot)
}

// ignoredByLayers checks directories from the entry's parent up to the walk's
// outermost loaded layer. The nearest .ignore match beats every .gitignore
// match, which beats <git>/info/exclude, which beats Git's global excludes,
// matching the ignore crate's precedence. Within each file the last matching
// line wins. Once a directory containing .git or .jj is reached, Git files
// above it no longer apply; .ignore files still do.
func ignoredByLayers(layers []ignoreLayer, absPath string, isDir, requireGit bool) bool {
	return ignoredByLayersWithGlobal(layers, absPath, isDir, requireGit, nil, "")
}

func ignoredByLayersWithGlobal(layers []ignoreLayer, absPath string, isDir, requireGit bool, global *ignoreRuleSet, globalRoot string) bool {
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
	globalResult := ignoreNoMatch
	if anyGit && globalResult == ignoreNoMatch && global != nil {
		candidate := absPath
		if globalRoot != "" {
			if rel, ok := relativeUnder(globalRoot, absPath); ok {
				candidate = rel
			}
		}
		globalResult = global.match(filepath.ToSlash(candidate), isDir)
	}
	switch {
	case ignoreResult != ignoreNoMatch:
		return ignoreResult == ignoreExcluded
	case gitResult != ignoreNoMatch:
		return gitResult == ignoreExcluded
	case excludeResult != ignoreNoMatch:
		return excludeResult == ignoreExcluded
	case globalResult != ignoreNoMatch:
		return globalResult == ignoreExcluded
	default:
		return false
	}
}

func (s *walkState) loadParentLayers() ([]ignoreLayer, []Result) {
	var layers []ignoreLayer
	var results []Result
	for _, dir := range s.parentDirs {
		layer := ignoreLayer{
			dir:       dir,
			hasGit:    dir == s.repoRoot,
			hasGitDir: hasGitDirMarker(dir),
		}
		if s.builder.gitIgnore {
			rules, err := loadIgnoreRules(filepath.Join(dir, ".gitignore"))
			if err != nil {
				results = append(results, errorResult(filepath.Join(dir, ".gitignore"), 0, "read-ignore", err))
			}
			layer.gitignore = rules
		}
		if layer.hasGitDir && s.builder.gitExclude {
			if exclude, ok := gitExcludeFile(dir); ok {
				rules, err := loadIgnoreRules(exclude)
				if err != nil {
					results = append(results, errorResult(exclude, 0, "read-ignore", err))
				}
				layer.gitExclude = rules
			}
		}
		layers = append(layers, layer)
	}
	return layers, results
}

func (s *walkState) loadDirLayer(matchDir, actualDir, displayDir string, layers []ignoreLayer, depth int) (ignoreLayer, []Result) {
	layer := ignoreLayer{
		dir:       matchDir,
		hasGit:    hasGitMarker(matchDir),
		hasGitDir: hasGitDirMarker(matchDir),
	}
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
	if layer.hasGitDir && s.builder.gitExclude {
		if exclude, ok := gitExcludeFile(matchDir); ok {
			rules, err := loadIgnoreRules(exclude)
			if err != nil {
				results = append(results, errorResult(exclude, depth, "read-ignore", err))
			}
			layer.gitExclude = rules
		}
	}
	return layer, results
}

// gitExcludeFile finds the info/exclude belonging to a repository or linked
// worktree. The ignore crate reads GIT_COMMON_DIR recorded by a .git file's
// gitdir and commondir rather than GIT_DIR/GIT_COMMON_DIR process variables.
func gitExcludeFile(dir string) (string, bool) {
	gitPath := filepath.Join(dir, ".git")
	info, err := os.Stat(gitPath)
	if err != nil {
		return "", false
	}
	common := gitPath
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return "", false
		}
		data, err := os.ReadFile(gitPath)
		if err != nil {
			return "", false
		}
		line := firstLine(string(data))
		rest, ok := strings.CutPrefix(line, "gitdir: ")
		if !ok || strings.TrimSpace(rest) == "" {
			return "", false
		}
		gitDir := strings.TrimSpace(rest)
		if !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(dir, gitDir)
		}
		commondirData, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
		if err != nil {
			// The ignore crate treats a .git file without commondir as having
			// no usable local exclude, even if the target git dir has one.
			return "", false
		}
		common = strings.TrimSpace(firstLine(string(commondirData)))
		if common == "" {
			return "", false
		}
		if !filepath.IsAbs(common) {
			common = filepath.Join(gitDir, common)
		}
	}
	return filepath.Join(filepath.Clean(common), "info", "exclude"), true
}

func firstLine(text string) string {
	line := text
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	return strings.TrimSuffix(line, "\r")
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

func hasGitDirMarker(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// hasGitMarker includes Jujutsu workspaces, which the ignore crate treats as
// a Git-ignore boundary even when no colocated .git directory exists.
func hasGitMarker(dir string) bool {
	if hasGitDirMarker(dir) {
		return true
	}
	_, err := os.Stat(filepath.Join(dir, ".jj"))
	return err == nil
}

// findRepoRoot returns the nearest directory containing a .git or .jj marker.
// Ignore files above that directory never apply to the walk.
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
