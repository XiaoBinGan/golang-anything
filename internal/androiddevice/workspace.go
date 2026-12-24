package androiddevice

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/recording"
)

// WorkDir is the host folder for one Android device attempt. An earlier
// attempt's files are removed so stale JARs and output cannot be mistaken for
// this run's.
func WorkDir(crateDir, mode string) (string, error) {
	dir := filepath.Join(crateDir, "work", "android-device", mode)
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// CheckLanguage refuses an Android profile for a crate whose original is not
// Java or Kotlin. Only JVM units can be recorded and diffed under ART.
func CheckLanguage(language recording.Language) error {
	switch strings.ToLower(string(language)) {
	case "java", "kotlin":
		return nil
	}
	return fmt.Errorf("--profile android needs a JVM crate (Java or Kotlin), not %s", languageName(language))
}

func languageName(language recording.Language) string {
	switch strings.ToLower(string(language)) {
	case "ts", "typescript", "js", "javascript":
		return "TypeScript/JavaScript"
	case "python":
		return "Python"
	case "c":
		return "C"
	case "go":
		return "Go"
	case "ruby":
		return "Ruby"
	case "java":
		return "Java"
	case "kotlin":
		return "Kotlin"
	case "php":
		return "PHP"
	case "csharp":
		return "C#"
	case "powershell":
		return "PowerShell"
	case "swift":
		return "Swift"
	}
	if language == "" {
		return "unknown"
	}
	return string(language)
}
