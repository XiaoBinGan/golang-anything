package recording

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/knownfailures"
)

// Loosening is the comparison policy a recording is judged under, for the first lines of
// every verdict. Counting the recorded errors and the known-difference entries only reads
// the crate's files, so a caller can print the policy before replaying anything.
type Loosening struct {
	FloatTolerance    *float64 `json:"float_tolerance"`
	IgnoreKeyOrder    bool     `json:"ignore_key_order"`
	Messages          bool     `json:"messages"`
	UncheckedMessages int      `json:"unchecked_messages"`
	ErrorsByOutcome   bool     `json:"errors_by_outcome,omitempty"`
	TextCompared      int      `json:"text_compared,omitempty"`
	Language          Language `json:"-"`
	hasLanguage       bool
	KnownDiffs        int    `json:"known_diffs"`
	KnownFailures     int    `json:"known_failures,omitempty"`
	Dropped           uint64 `json:"dropped"`
}

// manifestSettings is the part of rust-anything.json that changes how a recording is
// compared.
type manifestSettings struct {
	language       Language
	floatTolerance *float64
	ignoreKeyOrder bool
	messages       bool
	noMessages     bool
}

// readManifestSettings reads the comparison settings. The second result is false when the
// manifest is missing or unreadable, in which case the zero settings apply.
func readManifestSettings(crateDir string) (manifestSettings, bool) {
	data, err := os.ReadFile(filepath.Join(crateDir, ManifestFile))
	if err != nil {
		return manifestSettings{}, false
	}
	decoded, err := decodeJSONValue(data)
	if err != nil {
		return manifestSettings{}, false
	}
	raw, ok := decoded.(map[string]any)
	if !ok {
		return manifestSettings{}, false
	}
	settings := manifestSettings{}
	if language, ok := raw["language"].(string); ok {
		settings.language = Language(language)
	}
	settings.floatTolerance = asFloat(raw["float_tolerance"])
	settings.ignoreKeyOrder, _ = raw["ignore_key_order"].(bool)
	settings.messages, _ = raw["messages"].(bool)
	settings.noMessages, _ = raw["no_messages"].(bool)
	return settings, true
}

// asFloat reads a JSON number as serde_json's Value::as_f64 does. A missing or non-number
// value is nil, which is how a recording says it has no float tolerance.
func asFloat(value any) *float64 {
	switch n := value.(type) {
	case json.Number:
		f, err := strconv.ParseFloat(n.String(), 64)
		if err != nil {
			return nil
		}
		return &f
	case float64:
		return &n
	case float32:
		f := float64(n)
		return &f
	case int:
		f := float64(n)
		return &f
	case int64:
		f := float64(n)
		return &f
	default:
		return nil
	}
}

// byText reports languages whose errors are compared by their text unless the crate was
// recorded with `--no-messages`: Go and C errors have no class, and a Swift error's text is
// its enum case.
func byText(language Language) bool {
	return language == LangGo || language == LangC || language == LangSwift
}

// ReadLoosening reads the comparison settings and counts what loosens the verdict. A missing
// manifest leaves the zero settings; an unreadable cases file counts no errors.
func ReadLoosening(crateDir string) Loosening {
	settings, present := readManifestSettings(crateDir)
	byClass := present && settings.language != LangC && (!byText(settings.language) || settings.noMessages)
	byTextNow := present && (settings.language == LangGo || settings.language == LangSwift) && !settings.noMessages
	read := Loosening{}
	if present {
		read.FloatTolerance = settings.floatTolerance
		read.IgnoreKeyOrder = settings.ignoreKeyOrder
		read.Messages = settings.messages
		read.Language = settings.language
		read.hasLanguage = true
		read.ErrorsByOutcome = settings.noMessages && settings.language == LangGo
	}
	if byTextNow {
		read.TextCompared = recordedErrors(crateDir)
	}
	if byClass && !read.Messages {
		read.UncheckedMessages = recordedErrors(crateDir)
	}
	if entries, err := KnownDiffs(crateDir); err == nil {
		read.KnownDiffs = len(entries)
	}
	if entries, err := knownfailures.Read(crateDir); err == nil {
		read.KnownFailures = len(entries)
	}
	if data, err := os.ReadFile(filepath.Join(crateDir, RecordedFromFile)); err == nil {
		if decoded, err := decodeJSONValue(data); err == nil {
			if saved, ok := decoded.(map[string]any); ok {
				if dropped, ok := asUint64(saved["dropped"]); ok {
					read.Dropped = dropped
				}
			}
		}
	}
	return read
}

// IsExact reports whether the comparison ran with no tolerance, no known differences or
// failures, and no dropped inputs.
func (l Loosening) IsExact() bool {
	return l.FloatTolerance == nil &&
		!l.IgnoreKeyOrder &&
		l.KnownDiffs == 0 &&
		l.KnownFailures == 0 &&
		l.Dropped == 0
}

// Line renders `comparison: exact`, or what was loosened.
func (l Loosening) Line() string {
	if l.IsExact() {
		return "comparison: exact"
	}
	var parts []string
	if l.FloatTolerance != nil {
		parts = append(parts, fmt.Sprintf("float tolerance %s", strconv.FormatFloat(*l.FloatTolerance, 'g', -1, 64)))
	}
	if l.IgnoreKeyOrder {
		parts = append(parts, "key order ignored")
	}
	if l.KnownDiffs > 0 {
		parts = append(parts, fmt.Sprintf("%s in %s", countLines(uint64(l.KnownDiffs), "known difference"), KnownDiffsFile))
	}
	if l.KnownFailures > 0 {
		parts = append(parts, fmt.Sprintf("%s in %s", countLines(uint64(l.KnownFailures), "known failure"), knownfailures.File))
	}
	if l.Dropped > 0 {
		parts = append(parts, fmt.Sprintf("%s left out of the recording", countLines(l.Dropped, "input")))
	}
	return "comparison loosened: " + strings.Join(parts, ", ")
}

// MessagesLine is one line when recorded errors were matched on their class only, or, in Go
// and Swift, on their whole text. The second result is false when there is nothing to say.
func (l Loosening) MessagesLine() (string, bool) {
	if l.TextCompared > 0 {
		n := countLines(uint64(l.TextCompared), "recorded error")
		if l.hasLanguage && l.Language == LangSwift {
			return fmt.Sprintf(
				"error text compared: each of the %s must have the same type and text in the port "+
					"(`record --no-messages` compares the type and enum case only)", n), true
		}
		return fmt.Sprintf(
			"error text compared: Go errors have no class, so each of the %s must have the same "+
				"text in the port (`record --no-messages` checks only that it fails)", n), true
	}
	if l.UncheckedMessages == 0 {
		return "", false
	}
	n := countLines(uint64(l.UncheckedMessages), "recorded error")
	switch {
	case l.ErrorsByOutcome:
		return fmt.Sprintf(
			"error text not compared: %s only have to fail in the port too, a recorded Go sentinel "+
				"still the same one (`record --messages` compares the text again)", n), true
	case l.hasLanguage && l.Language == LangSwift:
		return fmt.Sprintf(
			"error text not compared: %s checked by type and enum case only (`record --messages` "+
				"compares the text again)", n), true
	default:
		return fmt.Sprintf(
			"error messages not compared: %s checked by class only (`record --messages` compares "+
				"the text too)", n), true
	}
}

// recordedErrors counts cases that end in an error, a class scenario counting once when any
// step threw. A recorded trap is not a returned error.
func recordedErrors(crateDir string) int {
	data, err := os.ReadFile(filepath.Join(crateDir, CasesFile))
	if err != nil {
		return 0
	}
	count := 0
	for _, row := range CaseLines(string(data)) {
		decoded, err := decodeJSONValue([]byte(row.Text))
		if err != nil {
			continue
		}
		value, ok := decoded.(map[string]any)
		if !ok {
			continue
		}
		_, hasError := value["error"]
		errorType, _ := value["error_type"].(string)
		if (hasError && errorType != "trap") || classStepFailed(value) {
			count++
		}
	}
	return count
}

func classStepFailed(value map[string]any) bool {
	results, _ := value["results"].([]any)
	for _, raw := range results {
		step, _ := raw.(map[string]any)
		if _, hasError := step["error"]; hasError {
			return true
		}
	}
	return false
}
