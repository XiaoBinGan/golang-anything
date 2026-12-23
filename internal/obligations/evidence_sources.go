// This file ports the guarded source reader from upstream
// src/obligations/evidence/sources.rs: a file is opened only while its resolved path stays under
// the canonical repository root and names a regular file, and a directory is listed only while
// that same guard holds for every entry name. It also ports the unit-case JSONL parser and its
// reference aggregation. Reading recorded CLI/HTTP cases and manifests, the application config,
// and the full Sources value remain outside this bounded port.

package obligations

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	evidenceUnitCasesFile = "cases.jsonl"
)

type evidenceOpenedKind uint8

const (
	evidenceSourceAbsent evidenceOpenedKind = iota
	evidenceSourceText
	evidenceSourceBytes
	evidenceSourceRefused
)

// evidenceOpenedBytes is the byte-level result of the guarded open. Absence is distinct from a
// refusal: a missing optional file reads as no cases, while a file that exists but cannot be
// safely read is reported in the source's refused list.
type evidenceOpenedBytes struct {
	kind    evidenceOpenedKind
	bytes   []byte
	refusal string
}

// evidenceOpenedText is the text-level result of the guarded open. Bytes that are not UTF-8 are
// refused rather than replaced, because a lossy read would change the case text.
type evidenceOpenedText struct {
	absent  bool
	text    string
	refusal string
}

// evidenceOpenBytes reads rel under root only when it stays inside root after symlinks are
// resolved and is a regular file. root is expected to be canonical, as in upstream.
func evidenceOpenBytes(root, rel string) evidenceOpenedBytes {
	path := filepath.Join(root, filepath.FromSlash(rel))
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return evidenceOpenedBytes{kind: evidenceSourceAbsent}
		}
		return evidenceOpenedBytes{kind: evidenceSourceRefused, refusal: "could not be examined: " + err.Error()}
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return evidenceOpenedBytes{kind: evidenceSourceRefused, refusal: "a link to nothing"}
	}
	if !evidenceInside(root, resolved) {
		return evidenceOpenedBytes{kind: evidenceSourceRefused, refusal: "a link that leaves the repository"}
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return evidenceOpenedBytes{kind: evidenceSourceRefused, refusal: "a link to nothing"}
	}
	if !info.Mode().IsRegular() {
		return evidenceOpenedBytes{kind: evidenceSourceRefused, refusal: "not a regular file"}
	}
	raw, err := os.ReadFile(resolved)
	if err != nil {
		return evidenceOpenedBytes{kind: evidenceSourceRefused, refusal: "could not be read"}
	}
	return evidenceOpenedBytes{kind: evidenceSourceBytes, bytes: raw}
}

// evidenceOpen is the text form of evidenceOpenBytes.
func evidenceOpen(root, rel string) evidenceOpenedText {
	opened := evidenceOpenBytes(root, rel)
	switch opened.kind {
	case evidenceSourceAbsent:
		return evidenceOpenedText{absent: true}
	case evidenceSourceRefused:
		return evidenceOpenedText{refusal: opened.refusal}
	default:
		if !utf8.Valid(opened.bytes) {
			return evidenceOpenedText{refusal: "could not be read as text"}
		}
		return evidenceOpenedText{text: string(opened.bytes)}
	}
}

// evidenceList returns the sorted names of the entries of rel. A missing directory has no
// entries. A link that leaves root, a non-directory, and a directory holding a name that is not
// UTF-8 are errors: silently omitting such an entry would hide a file from the reader.
func evidenceList(root, rel string) ([]string, string) {
	path := filepath.Join(root, filepath.FromSlash(rel))
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []string{}, ""
		}
		return nil, "could not be examined: " + err.Error()
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !evidenceInside(root, resolved) {
		return nil, "a link that leaves the repository"
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, "could not be examined: " + err.Error()
	}
	if !info.IsDir() {
		return nil, "not a folder"
	}
	entries, err := os.ReadDir(resolved)
	if err != nil {
		return nil, "could not be listed: " + err.Error()
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !utf8.ValidString(name) {
			return nil, fmt.Sprintf("holds an entry whose name is not UTF-8 (`%s`)", strings.ToValidUTF8(name, "\uFFFD"))
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, ""
}

func evidenceInside(root, resolved string) bool {
	inside, err := filepath.Rel(root, resolved)
	return err == nil && inside != ".." && !strings.HasPrefix(inside, ".."+string(filepath.Separator)) && !filepath.IsAbs(inside)
}

// evidenceUnitCase is one JSON object line of a unit crate's cases.jsonl. Line counts blank
// lines, so it is the line a person sees in the file.
type evidenceUnitCase struct {
	Line  int
	Value map[string]any
}

// parseEvidenceUnitCases returns the lines that are JSON objects. Malformed JSON and non-object
// values are skipped, as upstream's parse_cases does; being unable to use one line is not a
// reason to drop the rest of the crate's cases.
func parseEvidenceUnitCases(text string) []evidenceUnitCase {
	lines := strings.Split(text, "\n")
	out := make([]evidenceUnitCase, 0)
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var value map[string]any
		if err := json.Unmarshal([]byte(line), &value); err != nil || value == nil {
			continue
		}
		out = append(out, evidenceUnitCase{Line: i + 1, Value: value})
	}
	return out
}

// evidenceUnitCrate holds the folder and cases read for one unit crate.
type evidenceUnitCrate struct {
	Folder string
	Cases  []evidenceUnitCase
}

// evidenceReadUnitCases reads folder/cases.jsonl under the canonical root. A missing cases file
// has no cases and no refusal; an existing file that cannot be opened safely is reported as a
// refusal and contributes no cases.
func evidenceReadUnitCases(root, folder string) ([]evidenceUnitCase, string) {
	rel := strings.TrimSuffix(filepath.ToSlash(folder), "/") + "/" + evidenceUnitCasesFile
	opened := evidenceOpen(root, rel)
	switch {
	case opened.absent:
		return []evidenceUnitCase{}, ""
	case opened.refusal != "":
		return []evidenceUnitCase{}, rel + ": " + opened.refusal
	default:
		return parseEvidenceUnitCases(opened.text), ""
	}
}

// evidenceUnitReferences returns every unit case reference that exists, sorted as upstream's
// `unit:<folder>:<line>` form. Duplicate crate entries and duplicate lines yield one reference.
func evidenceUnitReferences(crates []evidenceUnitCrate) []string {
	seen := make(map[string]bool)
	for _, crate := range crates {
		folder := strings.TrimSuffix(filepath.ToSlash(crate.Folder), "/")
		for _, unitCase := range crate.Cases {
			seen[fmt.Sprintf("unit:%s:%d", folder, unitCase.Line)] = true
		}
	}
	out := make([]string, 0, len(seen))
	for reference := range seen {
		out = append(out, reference)
	}
	sort.Strings(out)
	return out
}
