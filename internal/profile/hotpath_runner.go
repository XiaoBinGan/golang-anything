package profile

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// hotpathBuildError is one compiler error from the instrumented copy's cargo build. File is
// empty when the diagnostic has no primary span under src/.
type hotpathBuildError struct {
	file     string
	line     int
	message  string
	rendered string
}

// hotpathPrimarySpan returns a diagnostic's primary source location, following macro expansions
// back to the src/ file that contains the user code, as upstream's primary_span does.
func hotpathPrimarySpan(message map[string]any) (string, int, bool) {
	spans, _ := message["spans"].([]any)
	var span map[string]any
	for _, raw := range spans {
		candidate, ok := raw.(map[string]any)
		if ok && candidate["is_primary"] == true {
			span = candidate
			break
		}
	}
	for span != nil {
		file, _ := span["file_name"].(string)
		if strings.HasPrefix(file, "src/") {
			line, ok := hotpathLineNumber(span["line_start"])
			if !ok {
				return "", 0, false
			}
			return file, line, true
		}
		expansion, _ := span["expansion"].(map[string]any)
		span, _ = expansion["span"].(map[string]any)
	}
	return "", 0, false
}

// hotpathLineNumber mirrors serde_json's as_u64 for a JSON line number and then usize's range.
func hotpathLineNumber(value any) (int, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseUint(number.String(), 10, 64)
	if err != nil || n > uint64(int(^uint(0)>>1)) {
		return 0, false
	}
	return int(n), true
}

func hotpathManifestKey(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return filepath.Clean(abs)
}

func decodeHotpathJSONLine(line []byte) (any, bool) {
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, false
	}
	return value, true
}

// parseHotpathBuildErrors keeps error diagnostics for the instrumented crate's manifest from
// cargo's JSON output. Malformed lines and diagnostics for dependencies are skipped.
func parseHotpathBuildErrors(stdout []byte, manifestPath string) []hotpathBuildError {
	want := hotpathManifestKey(manifestPath)
	var errors []hotpathBuildError
	for _, line := range bytes.Split(stdout, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		value, ok := decodeHotpathJSONLine(line)
		if !ok {
			continue
		}
		entry, ok := value.(map[string]any)
		if !ok || entry["reason"] != "compiler-message" {
			continue
		}
		manifest, _ := entry["manifest_path"].(string)
		if manifest == "" || hotpathManifestKey(manifest) != want {
			continue
		}
		message, _ := entry["message"].(map[string]any)
		if message == nil || message["level"] != "error" {
			continue
		}
		text, _ := message["message"].(string)
		rendered, _ := message["rendered"].(string)
		file, lineNo, found := hotpathPrimarySpan(message)
		if !found {
			file, lineNo = "", 0
		}
		errors = append(errors, hotpathBuildError{
			file: file, line: lineNo, message: text, rendered: rendered,
		})
	}
	return errors
}

// hotpathMeasuredLineForError picks the injected function at or before a compiler error line, the
// same way upstream's replay loop does when it removes a measure attribute that would not build.
func hotpathMeasuredLineForError(measured []int, line int) (int, bool) {
	for i := len(measured) - 1; i >= 0; i-- {
		if measured[i] <= line {
			return measured[i], true
		}
	}
	return 0, false
}

// hotpathPattern renders the match-arm patterns for the generated replay program: the JavaScript
// name, and the Rust name when it differs after trimming a raw-identifier prefix.
func hotpathPattern(jsName, rustName string) string {
	names := []string{strconv.Quote(jsName)}
	rust := strings.TrimPrefix(rustName, "r#")
	if rust != jsName {
		names = append(names, strconv.Quote(rust))
	}
	return strings.Join(names, " | ")
}

// hotpathWithoutLifetime removes a leading lifetime from a borrowed Rust type.
func hotpathWithoutLifetime(ty string) string {
	ty = strings.TrimLeftFunc(ty, unicode.IsSpace)
	if strings.HasPrefix(ty, "'") {
		if space := strings.IndexFunc(ty, unicode.IsSpace); space >= 0 {
			return strings.TrimLeftFunc(ty[space:], unicode.IsSpace)
		}
	}
	return ty
}

// hotpathOwned turns a borrowed Rust type into the owned type decoded from the case JSON.
func hotpathOwned(ty string) string {
	if ty == "str" {
		return "String"
	}
	if strings.HasPrefix(ty, "[") && strings.HasSuffix(ty, "]") {
		inner := ty[1 : len(ty)-1]
		if !strings.Contains(inner, ";") {
			return "Vec<" + inner + ">"
		}
	}
	return ty
}
