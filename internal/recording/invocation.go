package recording

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Invocation is the arguments a recording was made with and the folder it ran from. It is what
// `record --again` replays, saved in RecordedFromFile under "invocation".
type Invocation struct {
	Args []string
	// Cwd is the absolute or crate-relative folder the recording ran from, resolved against the
	// crate folder by SavedInvocation.
	Cwd string
}

// SaveInvocation writes args and cwd into RecordedFromFile's "invocation" object, leaving the
// manifest's other fields alone. The folder is stored relative to the crate when the paths share
// a root, so a crate moved with its repository keeps a usable working folder.
func SaveInvocation(crateDir string, args []string, cwd string) error {
	path := filepath.Join(crateDir, RecordedFromFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var saved any
	if err := decoder.Decode(&saved); err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	if err := onlyWhitespace(decoder); err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	manifest, ok := saved.(map[string]any)
	if !ok || manifest == nil {
		return fmt.Errorf("reading %s: the recording manifest is not a JSON object", path)
	}

	// A nil Go slice encodes as JSON null, while upstream's empty arguments are []. Keep the slice
	// non-nil and copy it so a caller changing args later cannot change what was saved.
	storedArgs := make([]string, len(args))
	copy(storedArgs, args)
	manifest["invocation"] = map[string]any{
		"args": storedArgs,
		"cwd":  folderFrom(crateDir, cwd),
	}

	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(manifest); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}

	tmp := filepath.Join(crateDir, fmt.Sprintf(".%s.%d.tmp", RecordedFromFile, os.Getpid()))
	if err := os.WriteFile(tmp, out.Bytes(), 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// SavedInvocation reads the invocation recorded in RecordedFromFile. Cwd is resolved the way
// Rust's Path::join does: an absolute stored folder stays absolute, otherwise it is joined to the
// crate folder. A missing, unreadable, or malformed manifest and one that predates invocations
// have different errors, because the caller suggests different ways to recover.
func SavedInvocation(crateDir string) (Invocation, error) {
	path := filepath.Join(crateDir, RecordedFromFile)
	unreadable := func() error {
		return fmt.Errorf(
			"%s is missing or unreadable, so there is no `record` to run again: run "+
				"`golang-anything record %s` with the flags you mean",
			path,
			crateDir,
		)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Invocation{}, unreadable()
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var saved any
	if err := decoder.Decode(&saved); err != nil {
		return Invocation{}, unreadable()
	}
	if err := onlyWhitespace(decoder); err != nil {
		return Invocation{}, unreadable()
	}

	manifest, _ := saved.(map[string]any)
	invocation, _ := manifest["invocation"].(map[string]any)
	args, ok := stringArray(invocation["args"])
	cwd, cwdOK := invocation["cwd"].(string)
	if !ok || !cwdOK {
		return Invocation{}, fmt.Errorf(
			"%s does not say how the recording was made (it was made by an older golang-anything, "+
				"through MCP or `go`): run `golang-anything record %s` with the flags you mean, and "+
				"`--again` repeats them from then on",
			path,
			crateDir,
		)
	}
	if !filepath.IsAbs(cwd) {
		cwd = filepath.Join(crateDir, cwd)
	}
	return Invocation{Args: args, Cwd: cwd}, nil
}

// stringArray reads a JSON array whose every entry is a string, rejecting null and any non-string
// entry. An empty array yields a non-nil empty slice, as serde_json's collect does.
func stringArray(value any) ([]string, bool) {
	items, ok := value.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		text, ok := item.(string)
		if !ok {
			return nil, false
		}
		out = append(out, text)
	}
	return out, true
}

// onlyWhitespace reports whether the decoder is at the end of its input. serde_json's from_str
// rejects trailing text after the JSON value, so "{} x" is unreadable rather than an empty object.
func onlyWhitespace(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("trailing data after the JSON value")
	}
	return err
}

// folderFrom is upstream's folder_from: the folder `to` written relative to `base` when they share
// a root, otherwise `to` as given. Components are compared lexically; `..` is kept only when
// walking up from base, and separators are written as "/" like the paths in recorded-from.json.
func folderFrom(base, to string) string {
	from := pathComponents(base)
	target := pathComponents(to)
	common := 0
	for common < len(from) && common < len(target) && from[common] == target[common] {
		common++
	}
	// A base with a root that is not also in the common prefix (an absolute base and a relative
	// target, or paths on different volumes) cannot be expressed relative to the target: keep the
	// target as the person wrote it.
	rootedCommon := 0
	if common > 0 && isRootComponent(from[0]) {
		rootedCommon = 1
	}
	if rootedCommon < countRoots(from) {
		return to
	}
	parts := make([]string, 0, len(from)-common+len(target)-common)
	for i := common; i < len(from); i++ {
		parts = append(parts, "..")
	}
	parts = append(parts, target[common:]...)
	if len(parts) == 0 {
		return "."
	}
	return strings.Join(parts, "/")
}

// pathComponents splits a cleaned path into its root (if any) and non-empty components, dropping
// "." as Rust's Path::components does. The root is one token so paths on different volumes do not
// share a component.
func pathComponents(path string) []string {
	cleaned := filepath.Clean(path)
	volume := filepath.VolumeName(cleaned)
	rest := strings.TrimPrefix(cleaned, volume)
	root := volume
	separator := string(filepath.Separator)
	if strings.HasPrefix(rest, separator) {
		root += separator
		rest = strings.TrimPrefix(rest, separator)
	}
	if cleaned == separator && root == separator {
		// "/" has a root and no path components below it.
		return []string{root}
	}
	components := make([]string, 0, strings.Count(rest, separator)+2)
	if root != "" {
		components = append(components, root)
	}
	for _, part := range strings.Split(rest, separator) {
		if part == "" || part == "." {
			continue
		}
		components = append(components, part)
	}
	return components
}

func isRootComponent(component string) bool {
	if component == "" || component == "." || component == ".." {
		return false
	}
	cleaned := filepath.Clean(component)
	return filepath.IsAbs(cleaned) || filepath.VolumeName(cleaned) != ""
}

func countRoots(components []string) int {
	roots := 0
	for _, component := range components {
		if isRootComponent(component) {
			roots++
		}
	}
	return roots
}
