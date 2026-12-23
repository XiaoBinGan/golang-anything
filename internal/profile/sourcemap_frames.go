package profile

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/sourcemap"
)

// ScriptMap is a compiled JavaScript file the run executed that names a source map.
// Sources lists the repository files its frames were reported at; Unmapped explains why
// the map could not be used, and ChangedSinceBuild names sources edited after the build.
type ScriptMap struct {
	Script            string   `json:"script"`
	Sources           []string `json:"sources,omitempty"`
	Unmapped          string   `json:"unmapped,omitempty"`
	ChangedSinceBuild []string `json:"changed_since_build,omitempty"`
}

// mappedScripts reads each script's source map once and records what it was used for.
type mappedScripts struct {
	root     string
	byScript map[string]*mappedScript
}

type mappedScript struct {
	mapFile *sourcemap.SourceMap
	err     error
	listed  bool
	summary ScriptMap
}

func newMappedScripts(root string) *mappedScripts {
	return &mappedScripts{root: root, byScript: map[string]*mappedScript{}}
}

// load returns the state for a script from the repository root, reading its map at most once.
func (m *mappedScripts) load(abs, script string) *mappedScript {
	if state, ok := m.byScript[script]; ok {
		return state
	}
	state := &mappedScript{}
	sm, err := sourcemap.ForScript(abs)
	switch {
	case err != nil:
		state.err = err
		state.listed = true
		state.summary.Script = script
	case sm != nil:
		state.mapFile = sm
		state.listed = true
		state.summary.Script = script
	}
	m.byScript[script] = state
	return state
}

// place reports where a generated frame (line and column are 0-based) should appear.
// mapped is false when it stays at the script; library is true when the map says its source
// is third-party code or outside the repository.
func (m *mappedScripts) place(abs, script string, line, column int) (string, int, bool, bool) {
	switch filepath.Ext(script) {
	case ".js", ".mjs", ".cjs":
	default:
		return "", 0, false, false
	}
	state := m.load(abs, script)
	if !state.listed {
		return "", 0, false, false
	}
	if state.err != nil {
		state.summary.Unmapped = state.err.Error()
		return "", 0, false, false
	}
	sm := state.mapFile
	orig := sm.Original(line, column)
	if orig == nil && line == 0 && column == 0 {
		if index, file, ok := sm.OnlySource(); ok {
			orig = &sourcemap.Original{File: file, Line: 0, Column: 0, Source: index}
		}
	}
	if orig == nil {
		return "", 0, false, false
	}
	if orig.Ignored {
		return "", 0, false, true
	}
	if info, err := os.Stat(orig.File); err != nil || !info.Mode().IsRegular() {
		if state.summary.Unmapped == "" {
			state.summary.Unmapped = fmt.Sprintf("it names `%s`, which is not on this machine", orig.File)
		}
		return "", 0, false, false
	}
	source := relTo(m.root, orig.File)
	if source == "<outside>" {
		return "", 0, false, true
	}
	if !containsString(state.summary.Sources, source) {
		state.summary.Sources = append(state.summary.Sources, source)
		if changed, known := sm.Changed(orig.Source); known && changed {
			state.summary.ChangedSinceBuild = append(state.summary.ChangedSinceBuild, source)
		}
	}
	return source, orig.Line + 1, true, false
}

// summary returns the scripts whose maps were read, ordered by script path.
func (m *mappedScripts) summary() []ScriptMap {
	out := make([]ScriptMap, 0, len(m.byScript))
	for _, state := range m.byScript {
		if !state.listed {
			continue
		}
		summary := state.summary
		summary.Sources = append([]string(nil), summary.Sources...)
		summary.ChangedSinceBuild = append([]string(nil), summary.ChangedSinceBuild...)
		out = append(out, summary)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Script < out[j].Script })
	return out
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// summariseMapped keeps the older three-value shape for callers that do not need run-level waits.
func summariseMapped(prof cpuProfile, repo string) ([]Hot, int, []ScriptMap) {
	detailed := nodeCPUProfile{Samples: prof.Samples}
	for _, n := range prof.Nodes {
		detailed.Nodes = append(detailed.Nodes, nodeCPUNode{
			ID:        n.ID,
			CallFrame: nodeCPUCallFrame{FunctionName: n.CallFrame.FunctionName, URL: n.CallFrame.URL, LineNumber: n.CallFrame.LineNumber, ColumnNumber: n.CallFrame.ColumnNumber},
			HitCount:  n.HitCount,
		})
	}
	hot, samples, maps, _ := summariseMappedDetail(detailed, repo)
	return hot, samples, maps
}

// sourceMapNotes says which generated scripts were reported at their sources, and warns when a
// map was missing or a source changed after the build.
func sourceMapNotes(maps []ScriptMap) []string {
	var notes []string
	var mapped []string
	for _, m := range maps {
		if len(m.Sources) > 0 {
			mapped = append(mapped, "`"+m.Script+"` -> `"+strings.Join(m.Sources, "`, `")+"`")
		}
	}
	if len(mapped) > 0 {
		shown := mapped
		more := ""
		if len(shown) > 3 {
			more = fmt.Sprintf("; %d more", len(shown)-3)
			shown = shown[:3]
		}
		notes = append(notes, "The run executed compiled JavaScript; its functions are shown at the source its source map names ("+strings.Join(shown, "; ")+more+").")
	}
	for _, m := range maps {
		if m.Unmapped != "" {
			notes = append(notes, fmt.Sprintf("`%s` names a source map that was not used (%s): its functions are shown in the compiled file, outside the analyzed units.", m.Script, m.Unmapped))
		}
		if len(m.ChangedSinceBuild) > 0 {
			notes = append(notes, fmt.Sprintf("`%s` changed since `%s` was built from it: the lines shown are those of the version that ran. Rebuild and profile again before porting by them.", strings.Join(m.ChangedSinceBuild, "`, `"), m.Script))
		}
	}
	return notes
}
