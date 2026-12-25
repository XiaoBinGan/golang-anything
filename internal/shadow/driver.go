package shadow

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// mirrorLiterals are the escaped values the generated TS and Python modules embed.
type mirrorValues struct {
	sample      string
	until       string
	sideEffects string
}

func mirrorLiterals(opts Options) (mirrorValues, error) {
	sample := opts.Sample
	if sample == 0 {
		sample = 1
	}
	if math.IsNaN(sample) || math.IsInf(sample, 0) || sample <= 0 || sample > 1 {
		return mirrorValues{}, fmt.Errorf("`--sample` is the share of calls to compare: above 0 and at most 1, not %v", opts.Sample)
	}
	until := "null"
	if opts.Until != "" {
		day, err := time.Parse("2006-01-02", opts.Until)
		if err != nil || day.Format("2006-01-02") != opts.Until {
			return mirrorValues{}, fmt.Errorf("`--until %s`: write the last UTC day to compare as YYYY-MM-DD", opts.Until)
		}
		until = strconv.FormatInt(day.AddDate(0, 0, 1).Unix(), 10)
	}
	effects, err := json.Marshal(opts.SideEffects)
	if err != nil {
		return mirrorValues{}, err
	}
	if opts.SideEffects == nil {
		effects = []byte("[]")
	}
	return mirrorValues{
		sample:      strconv.FormatFloat(sample, 'g', -1, 64),
		until:       until,
		sideEffects: string(effects),
	}, nil
}

func validateMirror(opts Options) error {
	if _, err := mirrorLiterals(opts); err != nil {
		return err
	}
	known := make(map[string]bool, len(opts.Exports))
	for _, name := range opts.Exports {
		known[name] = true
	}
	for _, name := range opts.SideEffects {
		if !known[name] {
			return fmt.Errorf("`--side-effects %s`: no ported function is called %s (ported: %s)",
				name, name, strings.Join(opts.Exports, ", "))
		}
	}
	return nil
}

func shadowLanguage(opts Options) string {
	if opts.Language != "" {
		return normalizeLanguage(opts.Language)
	}
	switch strings.ToLower(filepath.Ext(opts.Unit)) {
	case ".py", ".pyi":
		return "python"
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs":
		return "js"
	case ".rb":
		return "ruby"
	case ".go":
		return "go"
	case ".php":
		return "php"
	case ".java":
		return "java"
	case ".kt", ".kts":
		return "kotlin"
	case ".cs":
		return "csharp"
	case ".ps1", ".psm1":
		return "powershell"
	case ".swift":
		return "swift"
	case ".c", ".h":
		return "c"
	case ".cc", ".cpp", ".cxx", ".hpp", ".hh":
		return "cpp"
	}
	return normalizeLanguage(opts.Language)
}

func normalizeLanguage(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "py", "python", "python3":
		return "python"
	case "js", "javascript", "ts", "typescript", "node", "nodejs":
		return "js"
	case "rb", "ruby":
		return "ruby"
	case "kt", "kotlin":
		return "kotlin"
	case "cs", "csharp", "c#":
		return "csharp"
	case "ps", "ps1", "powershell", "pwsh":
		return "powershell"
	case "c++", "cpp", "cxx":
		return "cpp"
	default:
		return strings.ToLower(strings.TrimSpace(lang))
	}
}

func isJSLanguage(lang string) bool { return lang == "js" || lang == "" }

// unsupportedShadow names the languages that bind calls before a runtime wrapper can intercept
// them, and the bridge/diff path that does work for them today. This is the Go port's equivalent
// of upstream's manual_switch_advice: never a misleading TS file for a Ruby or PHP crate.
func unsupportedShadow(lang string) error {
	name := lang
	if name == "" {
		name = "this language"
	}
	return fmt.Errorf("shadow has no %s wrapper yet: %s binds calls before a drop-in can compare them. "+
		"`gate`, `diff` and `check` cover the recorded cases; once `diff` passes, use the generated "+
		"bridge wrapper in place of the original",
		name, name)
}

// exportedParam is the part of golang-anything.json the Python driver needs for keyword calls.
type exportedParam struct {
	Crate   string `json:"crate"`
	Exports []struct {
		Name   string   `json:"name"`
		Params []string `json:"params"`
	} `json:"exports"`
}

func readShadowManifest(crateDir string) (exportedParam, error) {
	var m exportedParam
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	return m, nil
}

func shadowParams(opts Options, crateDir string) map[string][]string {
	if opts.Params != nil {
		return opts.Params
	}
	m, err := readShadowManifest(crateDir)
	if err != nil {
		return map[string][]string{}
	}
	params := make(map[string][]string, len(m.Exports))
	for _, e := range m.Exports {
		params[e.Name] = e.Params
	}
	return params
}

func shadowStem(opts Options, crateDir string) string {
	if m, err := readShadowManifest(crateDir); err == nil && m.Crate != "" {
		stem := strings.TrimSuffix(m.Crate, "-rs")
		stem = strings.ReplaceAll(stem, "-", "_")
		if stem != "" {
			return stem
		}
	}
	base := filepath.Base(opts.Unit)
	return strings.ReplaceAll(strings.TrimSuffix(base, filepath.Ext(base)), "-", "_")
}

// writeShadowFile writes a generated module, optionally with an exclusive create. Exclusive mode
// removes a partial file on a write error so a crashed writer does not leave a shadow that imports
// nothing; callers still get fs.ErrExist wrapped when the target was already there.
func writeShadowFile(path string, text []byte, exclusive bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if exclusive {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			if os.IsExist(err) {
				return fmt.Errorf("%s exists; remove it first or pass --out: %w", path, os.ErrExist)
			}
			return err
		}
		if _, err := file.Write(text); err != nil {
			file.Close()
			os.Remove(path)
			return err
		}
		if err := file.Close(); err != nil {
			os.Remove(path)
			return err
		}
		return nil
	}
	return os.WriteFile(path, text, 0o644)
}
