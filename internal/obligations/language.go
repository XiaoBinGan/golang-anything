package obligations

import "strings"

// Language is the language code written in the ledger, in upstream's lowercase form. A plan
// that mixed several languages carries them joined by "+".
type Language string

// The upstream language codes.
const (
	LangTS         Language = "ts"
	LangPython     Language = "python"
	LangC          Language = "c"
	LangGo         Language = "go"
	LangRuby       Language = "ruby"
	LangJava       Language = "java"
	LangKotlin     Language = "kotlin"
	LangPHP        Language = "php"
	LangCSharp     Language = "csharp"
	LangPowerShell Language = "powershell"
	LangSwift      Language = "swift"
)

// languageKey normalises the aliases this repository's analyze package uses for the same
// languages to upstream's codes. Other names are kept: a language this port reads that upstream
// does not is still reported conservatively rather than as a proven-complete export family.
func languageKey(part string) string {
	switch strings.ToLower(strings.TrimSpace(part)) {
	case "typescript", "javascript", "tsx", "ts", "js":
		return "ts"
	case "python", "py":
		return "python"
	case "csharp", "c#":
		return "csharp"
	case "powershell", "pwsh":
		return "powershell"
	case "c":
		return "c"
	case "go":
		return "go"
	case "ruby":
		return "ruby"
	case "java":
		return "java"
	case "kotlin":
		return "kotlin"
	case "php":
		return "php"
	case "swift":
		return "swift"
	}
	return strings.ToLower(strings.TrimSpace(part))
}

func languageParts(lang Language) []string {
	raw := strings.Split(string(lang), "+")
	out := make([]string, 0, len(raw))
	for _, part := range raw {
		if strings.TrimSpace(part) == "" {
			continue
		}
		out = append(out, languageKey(part))
	}
	if len(out) == 0 {
		out = append(out, "")
	}
	return out
}

// normalizeLanguage maps the language names reported by analyze ("typescript", a
// "+"-joined mix) to upstream's codes for the single-language aliases.
func normalizeLanguage(s string) Language {
	parts := strings.Split(s, "+")
	for i, part := range parts {
		parts[i] = languageKey(part)
	}
	return Language(strings.Join(parts, "+"))
}

// Name is the display name used in prose: "TypeScript/JavaScript", "Go", "Python"...
func (l Language) Name() string {
	names := make([]string, 0, 2)
	for _, key := range languageParts(l) {
		switch key {
		case "ts":
			names = append(names, "TypeScript/JavaScript")
		case "python":
			names = append(names, "Python")
		case "c":
			names = append(names, "C")
		case "go":
			names = append(names, "Go")
		case "ruby":
			names = append(names, "Ruby")
		case "java":
			names = append(names, "Java")
		case "kotlin":
			names = append(names, "Kotlin")
		case "php":
			names = append(names, "PHP")
		case "csharp":
			names = append(names, "C#")
		case "powershell":
			names = append(names, "PowerShell")
		case "swift":
			names = append(names, "Swift")
		case "":
			names = append(names, string(l))
		default:
			names = append(names, key)
		}
	}
	return strings.Join(names, "+")
}

// readsRaises follows upstream error_paths::reads_raises: every known language except C has a
// failure-statement scan once the port supplies one.
func languageReadsRaises(lang Language) bool {
	for _, key := range languageParts(lang) {
		switch key {
		case "ts", "python", "go", "ruby", "java", "kotlin", "php", "csharp", "powershell", "swift":
		default:
			return false
		}
	}
	return true
}

// hasASTErrors reports the languages whose explicit failure statements are read from a tree.
func languageHasASTErrors(lang Language) bool {
	for _, key := range languageParts(lang) {
		if key != "ts" && key != "python" {
			return false
		}
	}
	return true
}

// languageIncludes reports whether one of the "+"-joined language parts is key. The Python
// manifest reader runs for a repository that contains Python even when analyze also reported a
// shell or other language beside it.
func languageIncludes(lang Language, key string) bool {
	for _, part := range languageParts(lang) {
		if part == key {
			return true
		}
	}
	return false
}
