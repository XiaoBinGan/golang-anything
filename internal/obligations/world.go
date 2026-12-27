// This file wires the standing world the way upstream standing::World::load does: decisions
// first, then the ledger, the evidence and the cases, the expected-file wildcards, the stored
// fallbacks, and the lens that judges them. The individual readers are ported elsewhere; this
// file makes them compose.
package obligations

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/XiaoBinGan/golang-anything/internal/cache"
)

// evidenceFallbackLens adapts the evidence lens to the fallback classifier. It carries the
// already-read sources so gains can add in-memory probes without touching disk again.
type evidenceFallbackLens struct {
	lens evidenceLens
}

func (l evidenceFallbackLens) CLIRecorded(args []string, stdin *FallbackDigest) bool {
	return l.lens.cliRecorded(args, stdin)
}

func (l evidenceFallbackLens) HTTPRecorded(method, target string, body *FallbackDigest) bool {
	return l.lens.httpRecorded(method, target, body)
}

func (l evidenceFallbackLens) CLIExplained(args []string) error { return l.lens.cliExplained(args) }

func (l evidenceFallbackLens) HTTPExplained(method, target string) (string, error) {
	return l.lens.httpExplained(method, target)
}

func (l evidenceFallbackLens) Gains(ledger *Ledger, uncovered map[string]bool, clis []FallbackCLIProbe, https []FallbackHTTPProbe) map[string][]string {
	out := map[string][]string{}
	if len(clis) > 0 {
		for name, ids := range evidenceCLIGains(*ledger, l.lens.sources.CLI, uncovered, clis) {
			out[name] = append(out[name], ids...)
		}
	}
	if len(https) > 0 {
		requests := make([]evidenceHTTPCase, 0, len(l.lens.sources.HTTP)+len(https))
		for _, request := range l.lens.sources.HTTP {
			requests = append(requests, evidenceHTTPCase{
				Name: request.Name, Method: request.Method, Path: request.Path, Status: request.Status,
			})
		}
		for name, ids := range evidenceHTTPRouteGains(*ledger, requests, uncovered, https) {
			out[name] = append(out[name], ids...)
		}
	}
	return out
}

// obligationsFrontDoorDir is the Go port's front-door directory. Upstream stores the same state
// under rust/app; both spellings are read so a repository made by either side can be judged.
var obligationsFrontDoorDirs = []string{"go-app", "rust/app"}

// fallbackAppKind reads the front door's kind: the stored fallback lines are read as the kind of
// the application whose front door wrote them.
func fallbackAppKind(root string) (FallbackAppKind, error) {
	for _, dir := range obligationsFrontDoorDirs {
		for _, file := range []string{"golang-anything.json", "rust-anything.json"} {
			rel := dir + "/" + file
			opened := evidenceOpen(root, rel)
			if opened.absent {
				continue
			}
			if opened.refusal != "" {
				return "", fmt.Errorf("%s is not opened: %s", rel, opened.refusal)
			}
			var state struct {
				Kind string `json:"kind"`
			}
			if err := json.Unmarshal([]byte(opened.text), &state); err != nil {
				return "", fmt.Errorf("parsing %s: %w", rel, err)
			}
			switch state.Kind {
			case "", "cli":
				return FallbackAppCLI, nil
			case "http":
				return FallbackAppHTTP, nil
			case "library":
				return FallbackAppLibrary, nil
			default:
				return "", fmt.Errorf("parsing %s: unknown app kind %q", rel, state.Kind)
			}
		}
	}
	return "", fmt.Errorf("no front door in %s: run `golang-anything front-door %s` first", filepath.Join(root, "go-app"), root)
}

// readStoredFallbacks reads rust/obligations-fallbacks.jsonl strictly: a fault is an error,
// never "nothing blocks".
func readStoredFallbacks(root string) ([]FallbackEntry, error) {
	opened := evidenceOpen(root, FallbackStoredFile)
	if opened.absent {
		return nil, nil
	}
	if opened.refusal != "" {
		return nil, fmt.Errorf("%s is not opened: %s", FallbackStoredFile, opened.refusal)
	}
	kind, err := fallbackAppKind(root)
	if err != nil {
		return nil, fmt.Errorf("%s is there, and its lines are read as the kind of the application: %w", FallbackStoredFile, err)
	}
	read := ReadFallbackStored(opened.text, FallbackStoredFile, kind)
	entries := make([]FallbackEntry, 0, len(read.Entries))
	for _, line := range read.Entries {
		entries = append(entries, line.Entry)
	}
	merged := MergeFallbacks(entries)
	faults := append([]string(nil), read.Faults...)
	faults = append(faults, FallbackCollisions(merged, func(e FallbackEntry) string { return e.ID() })...)
	if len(faults) > 0 {
		return nil, fmt.Errorf("invalid %s:\n  - %s", FallbackStoredFile, strings.Join(faults, "\n  - "))
	}
	return merged, nil
}

// loadStandingWorld reads the repository the way World::load does. Decisions come first so a
// bad file fails before any computation.
func loadStandingWorld(repo string) (StandingWorld, error) {
	return loadStandingWorldWithLedger(repo, nil)
}

// loadStandingWorldWithLedger is loadStandingWorld with a ledger the caller already built.
// CheckFor needs the ledger to decide whether anything is listed at all, then needs the same
// standing world; rebuilding it there analyzed every source file twice.
func loadStandingWorldWithLedger(repo string, ledger *Ledger) (StandingWorld, error) {
	root, err := canonicalRepositoryRoot(repo)
	if err != nil {
		return StandingWorld{}, err
	}
	decisions, err := ReadDecisions(root)
	if err != nil {
		return StandingWorld{}, err
	}
	if ledger == nil {
		ledger, err = Build(root)
		if err != nil {
			return StandingWorld{}, err
		}
	}
	evidence, err := EvidenceFor(root, ledger)
	if err != nil {
		return StandingWorld{}, err
	}
	lens, err := evidenceLoadLens(root, *ledger, evidenceProductionReaders())
	if err != nil {
		return StandingWorld{}, err
	}
	wildcards := scanWildcards(root, lens.sources)
	stored, err := readStoredFallbacks(root)
	if err != nil {
		return StandingWorld{}, err
	}
	uncovered := map[string]bool{}
	world := StandingWorld{
		Root:      root,
		Ledger:    ledger,
		Decisions: decisions,
		Wildcards: wildcards,
		Aliases:   map[string]string{},
	}
	for _, entry := range evidence.entries() {
		if entry.State == EvidenceUncovered {
			uncovered[entry.ID] = true
			world.Uncovered = append(world.Uncovered, UncoveredObligation{
				ID: entry.ID, Family: entry.Family, Note: entry.Note, Candidate: entry.Candidate,
			})
		}
	}
	world.Fallbacks = JudgeFallbacks(evidenceFallbackLens{lens: lens}, ledger, uncovered, stored, false)
	return world, nil
}

// entries returns the evidence entries, for callers that need the aggregate rather than a copy
// of its uncovered list.
func (e EvidenceReport) entries() []EvidenceEntry { return e.Entries }

// evidenceWildcardFinding builds a wildcard id exactly as upstream Found does.
func evidenceWildcardFinding(caseRef, field string, bytes []byte) WildcardFinding {
	return WildcardFinding{
		ID:    fmt.Sprintf("wildcard:%s#%s@%s", caseRef, field, Fingerprint(bytes)),
		Case:  caseRef,
		Field: field,
	}
}

func evidenceWildcardUnread(caseRef, field, path, why string) WildcardFinding {
	reason := why
	return WildcardFinding{ID: "wildcard:unread:" + path, Case: caseRef, Field: field, Unread: &reason}
}

func evidenceHasLineWildcard(text string) bool {
	for _, line := range strings.Split(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n") {
		if line == "..." {
			return true
		}
	}
	return false
}

func evidenceExamineWildcard(caseRef, field string, bytes []byte, found *[]WildcardFinding) {
	if strings.HasPrefix(string(bytes), "") { // valid UTF-8 is checked below
	}
	if !utf8.Valid(bytes) {
		return
	}
	if evidenceHasLineWildcard(string(bytes)) {
		*found = append(*found, evidenceWildcardFinding(caseRef, field, bytes))
	}
}

// scanWildcards ports the expected-file wildcard sweep: a `...` line in stdout, stderr, effects,
// a written file, an HTTP body or HTTP effects is a blocker the person must knowingly waive or
// remove. The full recording exemption (wild lists, float files, unordered fields) requires the
// recording meta the Go port does not write; files that cannot be opened are blockers too.
func scanWildcards(root string, sources evidenceSources) []WildcardFinding {
	found := []WildcardFinding{}
	examineFile := func(caseRef, field, rel string) {
		opened := evidenceOpenBytes(root, rel)
		switch opened.kind {
		case evidenceSourceAbsent:
		case evidenceSourceRefused:
			found = append(found, evidenceWildcardUnread(caseRef, field, rel, opened.refusal))
		default:
			evidenceExamineWildcard(caseRef, field, opened.bytes, &found)
		}
	}
	for _, c := range sources.CLI {
		caseRef := "cli:" + c.Name
		base := evidenceRecordedCasesDir + "/" + c.Name
		opened := evidenceOpen(root, base+".toml")
		if opened.absent {
			continue
		}
		if opened.refusal != "" {
			found = append(found, evidenceWildcardUnread(caseRef, "case", base+".toml", opened.refusal))
			continue
		}
		doc, err := cache.ParseTOMLDocument([]byte(opened.text))
		if err != nil {
			found = append(found, evidenceWildcardUnread(caseRef, "case", base+".toml", "does not parse: "+err.Error()))
			continue
		}
		if binary, _ := doc.Values["binary"].(bool); binary {
			continue
		}
		for _, field := range []string{"stdout", "stderr", "effects"} {
			if value, ok := doc.Values[field].(string); ok {
				evidenceExamineWildcard(caseRef, field, []byte(value), &found)
				continue
			}
			examineFile(caseRef, field, base+"."+field)
		}
		scanEvidenceOut(root, caseRef, c.Name, &found)
	}
	for _, request := range sources.HTTP {
		caseRef := "http:" + request.Name
		dir := evidenceRecordedCasesDir + "/http"
		base := dir + "/" + request.Name
		opened := evidenceOpen(root, base+".toml")
		if opened.absent {
			continue
		}
		if opened.refusal != "" {
			found = append(found, evidenceWildcardUnread(caseRef, "case", base+".toml", opened.refusal))
			continue
		}
		doc, err := cache.ParseTOMLDocument([]byte(opened.text))
		if err != nil {
			found = append(found, evidenceWildcardUnread(caseRef, "case", base+".toml", "does not parse: "+err.Error()))
			continue
		}
		literal := map[string]bool{}
		if response, ok := doc.Values["response"].(map[string]any); ok {
			if list, ok := response["literal"].([]any); ok {
				for _, item := range list {
					if text, ok := item.(string); ok {
						literal[text] = true
					}
				}
			}
		}
		responseBinary := false
		if response, ok := doc.Values["response"].(map[string]any); ok {
			responseBinary, _ = response["binary"].(bool)
		}
		for _, field := range []string{"body", "effects"} {
			if literal[field] {
				continue
			}
			if field == "body" && responseBinary {
				continue
			}
			examineFile(caseRef, field, base+"."+field)
		}
	}
	for _, refusal := range sources.Refused {
		path := refusal
		why := "not opened"
		if cut := strings.Index(refusal, ": "); cut >= 0 {
			path, why = refusal[:cut], refusal[cut+2:]
		}
		if path == evidenceRecordedCasesDir || strings.HasPrefix(path, evidenceRecordedCasesDir+"/") {
			found = append(found, evidenceWildcardUnread("case", "case", path, why))
		}
	}
	// Stable order and duplicate removal by id, as upstream sorts and dedupes.
	return sortWildcardFindings(found)
}

func scanEvidenceOut(root, caseRef, name string, found *[]WildcardFinding) {
	dir := evidenceRecordedCasesDir + "/" + name + ".out"
	path := filepath.Join(root, filepath.FromSlash(dir))
	info, err := os.Lstat(path)
	if err != nil {
		return
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if !evidenceInside(root, path) {
			*found = append(*found, evidenceWildcardUnread(caseRef, "out", dir, "a link that leaves the repository"))
			return
		}
	}
	if resolved, err := filepath.EvalSymlinks(path); err != nil || !info.IsDir() {
		if stat, err := os.Stat(path); err != nil || !stat.IsDir() {
			return
		}
		resolved = path
		if r, err := filepath.EvalSymlinks(path); err == nil {
			resolved = r
		}
		if !evidenceInside(root, resolved) {
			*found = append(*found, evidenceWildcardUnread(caseRef, "out", dir, "a link that leaves the repository"))
			return
		}
	}
	var walk func(rel string, depth int)
	walk = func(rel string, depth int) {
		if depth > 32 {
			*found = append(*found, evidenceWildcardUnread(caseRef, "out", rel, "too deep to be a folder of written files"))
			return
		}
		names, why := evidenceList(root, rel)
		if why != "" {
			*found = append(*found, evidenceWildcardUnread(caseRef, "out", rel, why))
			return
		}
		for _, entry := range names {
			child := rel + "/" + entry
			info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(child)))
			if err != nil {
				continue
			}
			switch {
			case info.IsDir():
				walk(child, depth+1)
			case info.Mode().IsRegular():
				inside := strings.TrimPrefix(child, dir+"/")
				opened := evidenceOpenBytes(root, child)
				if opened.kind == evidenceSourceRefused {
					*found = append(*found, evidenceWildcardUnread(caseRef, "out/"+inside, child, opened.refusal))
				} else if opened.kind == evidenceSourceBytes {
					evidenceExamineWildcard(caseRef, "out/"+inside, opened.bytes, found)
				}
			}
		}
	}
	walk(dir, 0)
}

func sortWildcardFindings(found []WildcardFinding) []WildcardFinding {
	sort.SliceStable(found, func(i, j int) bool { return found[i].ID < found[j].ID })
	out := make([]WildcardFinding, 0, len(found))
	for i, item := range found {
		if i == 0 || item.ID != found[i-1].ID {
			out = append(out, item)
		}
	}
	return out
}
