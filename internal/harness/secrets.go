package harness

import (
	"encoding/json"
	"fmt"
	"iter"
	"os"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// secretNameParts are the parts of an environment variable's name that say
// its value is a secret. Only names are ever reported, never values.
var secretNameParts = [...]string{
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

// RefuseRecordedSecrets fails when casesPath holds the value of a
// secret-looking environment variable: a recording is meant to be committed.
//
// previous is the recording that was at casesPath before this run. A nil
// previous means there was none; a non-nil empty slice is an existing empty
// recording. When the current recording leaks a secret and previous holds
// none, previous is put back. Otherwise casesPath is removed, or emptied when
// it cannot be removed. An environment variable whose name or value is not
// valid UTF-8 cannot be searched for as text and is skipped.
//
// The returned error names the variables and functions, never the values.
func RefuseRecordedSecrets(casesPath string, previous []byte, environment iter.Seq2[string, string]) error {
	var vars [][2]string
	environment(func(name, value string) bool {
		vars = append(vars, [2]string{name, value})
		return true
	})
	raw, err := os.ReadFile(casesPath)
	if err != nil || !utf8.Valid(raw) {
		return nil
	}
	found := RecordedSecrets(string(raw), envSequence(vars))
	if len(found) == 0 {
		return nil
	}
	done := ""
	if previous != nil && len(RecordedSecrets(string(previous), envSequence(vars))) == 0 {
		if os.WriteFile(casesPath, previous, 0o644) == nil {
			done = "removed, and the previous recording put back"
		}
	}
	if done == "" {
		done, err = discardRecording(casesPath)
		if err != nil {
			return fmt.Errorf("the recording holds an environment secret and %s could be neither removed nor emptied: delete it by hand", casesPath)
		}
	}
	listed := make([]string, 0, len(found))
	for _, secret := range found {
		listed = append(listed, fmt.Sprintf("%s (in %s)", secret.Name, strings.Join(secret.Functions, ", ")))
	}
	return fmt.Errorf("the recording held the value of %s, and cases.jsonl is meant to be committed: it was %s. Record without those variables (`env -u NAME golang-anything record ...`), or change the functions or inputs that return them", strings.Join(listed, "; "), done)
}

// envSequence turns already-collected environment variables back into a
// sequence, so both the current and previous recordings see the same pairs.
func envSequence(vars [][2]string) iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, item := range vars {
			if !yield(item[0], item[1]) {
				return
			}
		}
	}
}

// discardRecording removes the recording, or empties it when the folder does
// not let it be removed. It reports which was done.
func discardRecording(path string) (string, error) {
	if err := os.Remove(path); err == nil {
		return "removed", nil
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		return "", err
	}
	return "emptied", nil
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
