// This file ports the disk-facing readers the evidence aggregate needs: the recorded CLI and
// HTTP case headers and the bridge unit manifests with their cases.jsonl. It deliberately reads
// only the fields upstream evidence reads; an unreadable manifest is listed under refused so a
// broken unit never looks like a unit that does not exist.
package obligations

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/cache"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func evidenceTOMLValueString(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		raw, _ := json.Marshal(v)
		return string(raw)
	}
}

// evidenceShellSplit is the bounded shell word split the recorded case header uses for a
// string `args`. Quotes group words and a backslash quotes the next byte.
func evidenceShellSplit(text string) ([]string, error) {
	words := []string{}
	var word strings.Builder
	inWord, quote := false, byte(0)
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else if quote == '"' && c == '\\' && i+1 < len(text) {
				i++
				word.WriteByte(text[i])
			} else {
				word.WriteByte(c)
			}
			inWord = true
		case c == '\'' || c == '"':
			quote, inWord = c, true
		case c == '\\' && i+1 < len(text):
			i++
			word.WriteByte(text[i])
			inWord = true
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteByte(c)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote")
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, nil
}

// parseEvidenceCLICase reads the header of a recorded CLI case: args, env.add and status.
func parseEvidenceCLICase(name, text string) (evidenceRecordedCase, error) {
	doc, err := cache.ParseTOMLDocument([]byte(text))
	if err != nil {
		return evidenceRecordedCase{}, fmt.Errorf("parsing %s: %w", name, err)
	}
	out := evidenceRecordedCase{
		Name:   name,
		Args:   []string{},
		EnvAdd: map[string]string{},
		Status: evidenceRecordedStatus{kind: evidenceStatusCode, code: 0},
		Stdin:  evidenceRecordedStdin{kind: evidenceRecordedStdinFile, file: name + ".stdin"},
	}
	if raw, present := doc.Values["args"]; present {
		if list, ok := raw.([]any); ok {
			for _, item := range list {
				out.Args = append(out.Args, evidenceTOMLValueString(item))
			}
		} else if text, ok := raw.(string); ok {
			words, err := evidenceShellSplit(text)
			if err != nil {
				return evidenceRecordedCase{}, fmt.Errorf("%s: %w", name, err)
			}
			out.Args = words
		}
	}
	if raw, present := doc.Values["env"]; present {
		if env, ok := raw.(map[string]any); ok {
			if add, ok := env["add"].(map[string]any); ok {
				for key, value := range add {
					text, _ := value.(string)
					out.EnvAdd[key] = text
				}
			}
		}
	}
	if raw, present := doc.Values["status"]; present {
		switch value := raw.(type) {
		case string:
			switch value {
			case "success":
				out.Status = evidenceRecordedStatus{kind: evidenceStatusCode, code: 0}
			case "failed":
				out.Status = evidenceRecordedStatus{kind: evidenceStatusFailed}
			case "interrupted":
				out.Status = evidenceRecordedStatus{kind: evidenceStatusInterrupted}
			case "skipped":
				out.Status = evidenceRecordedStatus{kind: evidenceStatusSkipped}
			default:
				return evidenceRecordedCase{}, fmt.Errorf("%s: unknown `status`", name)
			}
		case map[string]any:
			code, ok := value["code"].(int64)
			if !ok {
				return evidenceRecordedCase{}, fmt.Errorf("%s: unknown `status`", name)
			}
			out.Status = evidenceRecordedStatus{kind: evidenceStatusCode, code: int(code)}
		default:
			return evidenceRecordedCase{}, fmt.Errorf("%s: unknown `status`", name)
		}
	}
	if raw, present := doc.Values["stdin"]; present {
		if text, ok := raw.(string); ok {
			out.Stdin = evidenceRecordedStdin{kind: evidenceRecordedStdinInline, text: text}
		}
	}
	return out, nil
}

func evidenceRecordedBodyOf(request map[string]any) evidenceRecordedBody {
	values := []any{}
	present := 0
	for _, key := range []string{"body", "body_base64", "body_file"} {
		if value, ok := request[key]; ok {
			values = append(values, value)
			present++
		}
	}
	if present == 0 {
		return evidenceRecordedBody{kind: evidenceBodyNone}
	}
	if present == 1 {
		switch value := values[0].(type) {
		case string:
			if _, isBase64 := request["body_base64"]; isBase64 {
				raw, err := base64.StdEncoding.DecodeString(value)
				if err == nil {
					return evidenceRecordedBody{kind: evidenceBodyBytes, bytes: raw}
				}
				return evidenceRecordedBody{kind: evidenceBodyUnread}
			}
			if _, isFile := request["body_file"]; isFile {
				return evidenceRecordedBody{kind: evidenceBodyUnread}
			}
			return evidenceRecordedBody{kind: evidenceBodyBytes, bytes: []byte(value)}
		}
	}
	return evidenceRecordedBody{kind: evidenceBodyUnread}
}

// parseEvidenceHTTPCase reads the recorded request header: method, path, body and status.
func parseEvidenceHTTPCase(name, text string) (evidenceRecordedRequest, error) {
	doc, err := cache.ParseTOMLDocument([]byte(text))
	if err != nil {
		return evidenceRecordedRequest{}, fmt.Errorf("parsing %s: %w", name, err)
	}
	request, ok := doc.Values["request"].(map[string]any)
	if !ok {
		return evidenceRecordedRequest{}, fmt.Errorf("%s: no [request]", name)
	}
	response, ok := doc.Values["response"].(map[string]any)
	if !ok {
		return evidenceRecordedRequest{}, fmt.Errorf("%s: no [response]", name)
	}
	path, ok := request["path"].(string)
	if !ok {
		return evidenceRecordedRequest{}, fmt.Errorf("%s: no request.path", name)
	}
	if _, flow := doc.Values["flow"]; flow {
		recorded, ok := doc.Values["recorded_path"].(string)
		if !ok {
			return evidenceRecordedRequest{}, fmt.Errorf("%s: a flow case must include its recorded_path", name)
		}
		path = recorded
	}
	method, _ := request["method"].(string)
	if method == "" {
		method = "GET"
	}
	status, ok := response["status"].(int64)
	if !ok || status < 0 || status > 65535 {
		return evidenceRecordedRequest{}, fmt.Errorf("%s: no response.status", name)
	}
	return evidenceRecordedRequest{
		Name:     name,
		Method:   method,
		Path:     evidenceRequestTargetPath(path),
		FullPath: path,
		Body:     evidenceRecordedBodyOf(request),
		Status:   int(status),
	}, nil
}

type evidenceManifestJSOnly struct {
	Name   string
	File   string
	Line   uint32
	Reason string
}

// parseEvidenceManifest reads the fields the evidence rules need from a bridge@1 manifest.
// Unknown top-level fields are refused, as the bridge's own strict reader refuses them.
func parseEvidenceManifest(text, crateDir, root string) (evidenceUnitManifest, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return evidenceUnitManifest{}, err
	}
	allowed := map[string]bool{
		"schema": true, "root": true, "unit": true, "language": true, "kind": true,
		"crate_name": true, "exports": true, "classes": true, "js_only": true,
		"batches": true, "allocator": true, "float_tolerance": true,
		"ignore_key_order": true, "messages": true, "no_messages": true,
		"end_state": true, "domain": true, "legacy_recording": true,
	}
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !allowed[key] {
			return evidenceUnitManifest{}, fmt.Errorf("parsing %s: unknown field `%s`: a misspelled setting, or one from a newer rust-anything (update it)", crateDir, key)
		}
	}
	required := []string{"schema", "root", "unit", "kind", "crate_name", "exports"}
	for _, key := range required {
		if _, ok := raw[key]; !ok {
			return evidenceUnitManifest{}, fmt.Errorf("parsing %s: missing field `%s`", crateDir, key)
		}
	}
	var schema, declaredRoot, unit, language string
	if err := json.Unmarshal(raw["schema"], &schema); err != nil {
		return evidenceUnitManifest{}, fmt.Errorf("parsing %s: %w", crateDir, err)
	}
	if schema != "rust-anything/bridge@1" {
		return evidenceUnitManifest{}, fmt.Errorf("parsing %s: unsupported schema `%s`", crateDir, schema)
	}
	if err := json.Unmarshal(raw["root"], &declaredRoot); err != nil {
		return evidenceUnitManifest{}, fmt.Errorf("parsing %s: %w", crateDir, err)
	}
	if err := json.Unmarshal(raw["unit"], &unit); err != nil {
		return evidenceUnitManifest{}, fmt.Errorf("parsing %s: %w", crateDir, err)
	}
	if value, ok := raw["language"]; ok {
		if err := json.Unmarshal(value, &language); err != nil {
			return evidenceUnitManifest{}, fmt.Errorf("parsing %s: %w", crateDir, err)
		}
	}
	resolved := declaredRoot
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(crateDir, filepath.FromSlash(resolved))
	}
	resolved, _ = filepath.Abs(resolved)
	if canonical, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = canonical
	}
	if canonical, err := filepath.EvalSymlinks(root); err == nil {
		root = canonical
	}
	if filepath.Clean(resolved) != filepath.Clean(root) {
		return evidenceUnitManifest{}, fmt.Errorf("manifest root names another repository")
	}
	manifest := evidenceUnitManifest{
		Unit:     strings.ReplaceAll(unit, `\`, "/"),
		Language: normalizeLanguage(language),
		Root:     root,
	}
	if len(manifest.Language) == 0 {
		manifest.Language = LangTS
	}
	if err := json.Unmarshal(raw["exports"], &manifest.Exports); err != nil {
		return evidenceUnitManifest{}, fmt.Errorf("parsing %s: %w", crateDir, err)
	}
	for i := range manifest.Exports {
		manifest.Exports[i].File = strings.ReplaceAll(manifest.Exports[i].File, `\`, "/")
	}
	if value, ok := raw["classes"]; ok {
		if err := json.Unmarshal(value, &manifest.Classes); err != nil {
			return evidenceUnitManifest{}, fmt.Errorf("parsing %s: %w", crateDir, err)
		}
		for i := range manifest.Classes {
			manifest.Classes[i].File = strings.ReplaceAll(manifest.Classes[i].File, `\`, "/")
		}
	}
	if value, ok := raw["js_only"]; ok {
		var kept []evidenceManifestJSOnly
		if err := json.Unmarshal(value, &kept); err != nil {
			return evidenceUnitManifest{}, fmt.Errorf("parsing %s: %w", crateDir, err)
		}
		for _, item := range kept {
			manifest.JSOnly = append(manifest.JSOnly, evidenceUnitJSOnly{Name: item.Name, File: item.File, Reason: item.Reason})
		}
	}
	return manifest, nil
}

// evidenceUnitCrates reads the unit crates below rust/: manifest schema bridge@1 whose root is
// this repository, with the unit cases of each. A broken manifest is left out and listed under
// refused, never silently treated as a unit that does not exist.
func evidenceUnitCrates(root string, refused *[]string) []evidenceUnitCrate {
	names, why := evidenceList(root, "rust")
	if why != "" {
		*refused = append(*refused, "rust: "+why)
		return []evidenceUnitCrate{}
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err == nil {
		root = canonical
	}
	out := []evidenceUnitCrate{}
	for _, name := range names {
		folder := "rust/" + name
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(folder)))
		if err != nil || !info.IsDir() {
			continue
		}
		if !evidenceInside(root, filepath.Join(root, filepath.FromSlash(folder))) {
			*refused = append(*refused, folder+": a link that leaves the repository")
			continue
		}
		manifestPath := folder + "/rust-anything.json"
		opened := evidenceOpen(root, manifestPath)
		if opened.absent {
			continue
		}
		if opened.refusal != "" {
			*refused = append(*refused, manifestPath+": "+opened.refusal)
			continue
		}
		var probe map[string]any
		if err := json.Unmarshal([]byte(opened.text), &probe); err != nil {
			*refused = append(*refused, manifestPath+": "+err.Error())
			continue
		}
		if schema, _ := probe["schema"].(string); schema != "rust-anything/bridge@1" {
			continue
		}
		if declaredRoot, ok := probe["root"].(string); ok {
			resolved := declaredRoot
			if !filepath.IsAbs(resolved) {
				resolved = filepath.Join(root, filepath.FromSlash(folder), filepath.FromSlash(resolved))
			}
			if canonical, err := filepath.EvalSymlinks(resolved); err == nil {
				resolved = canonical
			}
			if filepath.Clean(resolved) != filepath.Clean(root) {
				continue
			}
		}
		manifest, err := parseEvidenceManifest(opened.text, filepath.Join(root, filepath.FromSlash(folder)), root)
		if err != nil {
			*refused = append(*refused, manifestPath+": "+err.Error())
			continue
		}
		cases, refusal := evidenceReadUnitCases(root, folder)
		if refusal != "" {
			*refused = append(*refused, refusal)
		}
		out = append(out, evidenceUnitCrate{Folder: folder, Manifest: manifest, Cases: cases})
	}
	return out
}

// caseReadersForEvidence wires the readers the evidence aggregate uses to the on-disk case
// formats. The unit reader is supplied by the manifest reader above.
func evidenceProductionReaders() evidenceSourceCaseReaders {
	unitCrates := func(root string, refused *[]string) []evidenceUnitCrate {
		return evidenceUnitCrates(root, refused)
	}
	return evidenceSourceCaseReaders{
		CLI:   parseEvidenceCLICase,
		HTTP:  parseEvidenceHTTPCase,
		Units: unitCrates,
	}
}

// evidenceOriginalFile reads an original source file for TypeScript export alias resolution.
func evidenceOriginalFile(root string) func(string) (string, bool) {
	return func(file string) (string, bool) {
		opened := evidenceOpen(root, file)
		if opened.absent || opened.refusal != "" {
			return "", false
		}
		return opened.text, true
	}
}

var _ = ts.ExportedFn{}
