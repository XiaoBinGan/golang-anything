package harness

import (
	"encoding/json"
	"iter"
	"os"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// secretNameParts are the parts of an environment variable's name that say
// its value is a secret. Only names are ever reported, never values.
var secretNameParts = []string{
	"SECRET",
	"TOKEN",
	"PASSWORD",
	"PASSWD",
	"PASSPHRASE",
	"CREDENTIAL",
	"API_KEY",
	"PRIVATE_KEY",
}

// minSecretChars keeps short, ordinary words from being reported as a leaked
// secret by coincidence.
const minSecretChars = 8

// RecordedSecret names an environment variable whose value appears in a
// recording, and the functions whose cases hold it.
type RecordedSecret struct {
	Name      string
	Functions []string
}

// UnicodeEnv yields the environment variables whose name and value are valid
// UTF-8. Variables that cannot be searched for as text are skipped.
func UnicodeEnv() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, entry := range os.Environ() {
			name, value, ok := strings.Cut(entry, "=")
			if !ok || !utf8.ValidString(name) || !utf8.ValidString(value) {
				continue
			}
			if !yield(name, value) {
				return
			}
		}
	}
}

// RecordedSecrets returns the secret-looking environment variables whose value
// appears in the recorded cases, each with the functions whose cases hold it.
// A value is found in the decoded JSON strings (so escaping by a driver does
// not hide it), and in non-JSON lines as written. Results are sorted by name.
func RecordedSecrets(cases string, environment iter.Seq2[string, string]) []RecordedSecret {
	found := []RecordedSecret{}
	environment(func(name, value string) bool {
		upper := strings.ToUpper(name)
		if utf8.RuneCountInString(value) < minSecretChars || !secretNameHolds(upper) {
			return true
		}
		functions := []string{}
		for _, line := range strings.Split(cases, "\n") {
			if !lineHolds(line, value) {
				continue
			}
			function := "?"
			var decoded map[string]any
			if json.Unmarshal([]byte(line), &decoded) == nil {
				if fn, ok := decoded["fn"].(string); ok {
					function = fn
				} else if class, ok := decoded["class"].(string); ok {
					function = class
				}
			}
			if !contains(functions, function) {
				functions = append(functions, function)
			}
		}
		if len(functions) > 0 {
			found = append(found, RecordedSecret{Name: name, Functions: functions})
		}
		return true
	})
	sort.Slice(found, func(i, j int) bool {
		if found[i].Name != found[j].Name {
			return found[i].Name < found[j].Name
		}
		return slices.Compare(found[i].Functions, found[j].Functions) < 0
	})
	return found
}

// secretNameHolds reports whether the uppercased variable name looks like it
// holds a secret.
func secretNameHolds(upper string) bool {
	for _, part := range secretNameParts {
		if strings.Contains(upper, part) {
			return true
		}
	}
	return false
}

// lineHolds reports whether line of a recording holds value: in one of its
// decoded strings or keys, or, for a line that is not JSON, as written.
func lineHolds(line, value string) bool {
	if !utf8.ValidString(line) {
		return strings.Contains(line, value)
	}
	var decoded any
	if err := json.Unmarshal([]byte(line), &decoded); err == nil {
		return inStrings(decoded, value)
	}
	return strings.Contains(line, value)
}

// inStrings searches every string and object key of a decoded JSON value.
func inStrings(value any, wanted string) bool {
	switch v := value.(type) {
	case string:
		return strings.Contains(v, wanted)
	case []any:
		for _, item := range v {
			if inStrings(item, wanted) {
				return true
			}
		}
	case map[string]any:
		for key, item := range v {
			if strings.Contains(key, wanted) || inStrings(item, wanted) {
				return true
			}
		}
	}
	return false
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
