// This file ports the guarded source reader from upstream
// src/obligations/evidence/sources.rs: a file is opened only while its resolved path stays under
// the canonical repository root and names a regular file, and a directory is listed only while
// that same guard holds for every entry name. It also ports the unit-case JSONL parser and its
// reference aggregation, the generic .toml case reader, the application-config read, and the
// bounded Sources value with its references and skipped sets. The upstream recorded CLI/HTTP
// case parsers and the bridge manifest reader live in other packages and are injected through
// evidenceSourceCaseReaders; reading unit crates from manifests remains outside this port.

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

	"github.com/XiaoBinGan/golang-anything/internal/app"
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
	Folder   string
	Manifest evidenceUnitManifest
	Cases    []evidenceUnitCase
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

// evidenceSources is upstream evidence::Sources: the recorded CLI and HTTP cases, the
// application config when it can be read, the unit crates's cases, and every file that was not
// opened as `path: reason`.
type evidenceSources struct {
	CLI     []evidenceRecordedCase
	HTTP    []evidenceRecordedRequest
	Config  *app.Config
	Units   []evidenceUnitCrate
	Refused []string
}

// references returns every case reference that exists, sorted and deduplicated as upstream's
// BTreeSet. It is used to validate the bindings.
func (s evidenceSources) references() []string {
	seen := make(map[string]bool)
	for _, c := range s.CLI {
		seen["cli:"+c.Name] = true
	}
	for _, c := range s.HTTP {
		seen["http:"+c.Name] = true
	}
	for _, reference := range evidenceUnitReferences(s.Units) {
		seen[reference] = true
	}
	out := make([]string, 0, len(seen))
	for reference := range seen {
		out = append(out, reference)
	}
	sort.Strings(out)
	return out
}

// skipped returns the cases that exist but exercise nothing: the CLI cases marked skipped.
func (s evidenceSources) skipped() []string {
	seen := make(map[string]bool)
	for _, c := range s.CLI {
		if c.Status.kind == evidenceStatusSkipped {
			seen["cli:"+c.Name] = true
		}
	}
	out := make([]string, 0, len(seen))
	for reference := range seen {
		out = append(out, reference)
	}
	sort.Strings(out)
	return out
}

// evidenceSortedUnique returns the refusals in a fixed order, one line per refusal: the same
// refusal can come from two reads, and directory order depends on the file system.
func evidenceSortedUnique(refused []string) []string {
	out := append([]string(nil), refused...)
	sort.Strings(out)
	unique := out[:0]
	for _, reason := range out {
		if len(unique) == 0 || unique[len(unique)-1] != reason {
			unique = append(unique, reason)
		}
	}
	return unique
}

// evidenceSourceCaseReaders holds the format readers that upstream's sources.rs imports from
// app::recorded_case and http::recorded_request, plus the unit-crate reader that needs the
// bridge manifest parser. Units may be nil when the caller supplies no unit reader; the CLI and
// HTTP readers are required, because a source read that silently treated unreadable cases as
// absent would understate the case set.
type evidenceSourceCaseReaders struct {
	CLI   func(name, text string) (evidenceRecordedCase, error)
	HTTP  func(name, text string) (evidenceRecordedRequest, error)
	Units func(root string, refused *[]string) []evidenceUnitCrate
}

// evidenceIsNewApp is upstream spec::is_new_app: the new layout's config is a file and the
// legacy cases folder the registry reads is not a directory. The Go app package's legacy folder
// name differs from the upstream evidence layout, so the two paths are named here directly.
func evidenceIsNewApp(root string) bool {
	config := filepath.Join(root, filepath.FromSlash(app.NewAppDir), app.ConfigFile)
	info, err := os.Stat(config)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	legacy := filepath.Join(root, filepath.FromSlash(evidenceRecordedCasesDir))
	info, err = os.Stat(legacy)
	return err != nil || !info.IsDir()
}

// evidenceReadSources is the bounded form of upstream Sources::read. It refuses a repository
// whose cases live in the new-app layout, reads the `.toml` cases of rust/app-cases and
// rust/app-cases/http, reads the application config when it parses, and delegates unit crates
// to the supplied reader. A missing cases folder gives zero cases rather than an error; a case
// file that cannot be parsed is an error, so it is not read as "no case".
func evidenceReadSources(root string, readers evidenceSourceCaseReaders) (evidenceSources, error) {
	if readers.CLI == nil || readers.HTTP == nil {
		return evidenceSources{}, errors.New("reading recorded cases: the CLI and HTTP case readers are required")
	}
	if evidenceIsNewApp(root) {
		return evidenceSources{}, fmt.Errorf(
			"the recorded cases of this repository are in %s (an app started with `golang-anything new`), which the obligation registry does not read: it reads %s only",
			app.NewAppDir, evidenceRecordedCasesDir)
	}
	var refused []string
	cli, err := evidenceTOMLCases(root, evidenceRecordedCasesDir, &refused, readers.CLI)
	if err != nil {
		return evidenceSources{}, err
	}
	httpDir := evidenceRecordedCasesDir + "/http"
	httpCases, err := evidenceTOMLCases(root, httpDir, &refused, readers.HTTP)
	if err != nil {
		return evidenceSources{}, err
	}
	config, configRefusal := evidenceReadConfig(root)
	if configRefusal != "" {
		refused = append(refused, configRefusal)
	}
	units := []evidenceUnitCrate(nil)
	if readers.Units != nil {
		units = readers.Units(root, &refused)
	}
	return evidenceSources{
		CLI:     cli,
		HTTP:    httpCases,
		Config:  config,
		Units:   units,
		Refused: evidenceSortedUnique(refused),
	}, nil
}

// evidenceReadConfig reads rust/app-cases/golang-anything.json under the guarded open. A
// missing config is no config and no refusal; a refused file is reported as `path: reason`; text
// that does not parse as the app config is no config, as upstream's `.ok()`.
func evidenceReadConfig(root string) (*app.Config, string) {
	rel := evidenceRecordedCasesDir + "/" + app.ConfigFile
	opened := evidenceOpen(root, rel)
	switch {
	case opened.absent:
		return nil, ""
	case opened.refusal != "":
		return nil, rel + ": " + opened.refusal
	default:
		var config app.Config
		if err := json.Unmarshal([]byte(opened.text), &config); err != nil {
			return nil, ""
		}
		return &config, ""
	}
}

// evidenceTOMLCases reads the `.toml` files of dir, without descending into subfolders, using
// parse on the file's stem and text. Listing failures and refused files are recorded in refused
// and contribute no cases; a parse failure names the file and stops the read, as upstream's
// `with_context(|| format!("reading {rel}"))?`.
func evidenceTOMLCases[T any](root, dir string, refused *[]string, parse func(name, text string) (T, error)) ([]T, error) {
	names, why := evidenceList(root, dir)
	if why != "" {
		*refused = append(*refused, dir+": "+why)
		return []T{}, nil
	}
	out := make([]T, 0)
	for _, file := range names {
		if !strings.HasSuffix(file, ".toml") {
			continue
		}
		rel := dir + "/" + file
		opened := evidenceOpen(root, rel)
		switch {
		case opened.absent:
		case opened.refusal != "":
			*refused = append(*refused, rel+": "+opened.refusal)
		default:
			name := strings.TrimSuffix(file, ".toml")
			caseValue, err := parse(name, opened.text)
			if err != nil {
				return nil, fmt.Errorf("reading %s: %w", rel, err)
			}
			out = append(out, caseValue)
		}
	}
	return out, nil
}
