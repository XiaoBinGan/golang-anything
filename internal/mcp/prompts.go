package mcp

import (
	"fmt"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/rules"
	"github.com/XiaoBinGan/golang-anything/internal/rustguide"
)

const (
	promptPortUnit    = "port_unit"
	promptWholeApp    = "port_whole_app"
	promptNamesJoined = "`port_unit` and `port_whole_app`"
)

type languageGuide struct {
	Name string // the name the tools use; "typescript" is listed as "ts"
	File string
	Text string
}

// languageGuides is derived from the embedded resources, so a prompt never offers a guide the
// resource catalog does not ship.
func languageGuides() []languageGuide {
	guides := make([]languageGuide, 0)
	for _, file := range skillCatalog() {
		rest, ok := strings.CutPrefix(file.Name, "languages/")
		if !ok {
			continue
		}
		base, ok := strings.CutSuffix(rest, ".md")
		if !ok || base == "" {
			continue
		}
		name := base
		if base == "typescript" {
			name = "ts"
		}
		guides = append(guides, languageGuide{Name: name, File: base, Text: file.Text})
	}
	return guides
}

func languageNames() []string {
	guides := languageGuides()
	names := make([]string, 0, len(guides))
	for _, guide := range guides {
		names = append(names, guide.Name)
	}
	return names
}

func languageChoices() string {
	names := languageNames()
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	default:
		return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
	}
}

func languageText(name string) (string, bool) {
	for _, guide := range languageGuides() {
		if name == guide.Name || name == guide.File {
			return guide.Text, true
		}
	}
	return "", false
}

// promptList is the prompts/list result. The playbooks are the same workflow the skill
// resources carry, offered to clients that load prompts rather than skills.
func promptList() map[string]any {
	rustIssue := map[string]any{
		"name":        "rust_issue",
		"description": fmt.Sprintf("Add a behavior check for a Rust error code (e.g. E0382) or topic (%s).", rustguide.Topics()),
		"required":    false,
	}
	rustDomain := map[string]any{
		"name":        "domain",
		"description": fmt.Sprintf("With rust_issue, also check the caller in one domain (%s).", rustguide.Domains()),
		"required":    false,
	}
	return map[string]any{
		"prompts": []map[string]any{
			{
				"name":        promptPortUnit,
				"title":       "Port one unit to Go",
				"description": "Port one unit of a repository to Go: analyze, scaffold, record, port, bridge, gate and check.",
				"arguments": []map[string]any{
					{"name": "path", "description": "Repository root.", "required": true},
					{"name": "unit", "description": "Unit id from analyze; the best first port from `start_here` when omitted.", "required": false},
					{"name": "language", "description": fmt.Sprintf("The unit's language (%s): adds how its constructs map to Go and the traps that make cases differ.", languageChoices()), "required": false},
					rustIssue,
					rustDomain,
				},
			},
			{
				"name":        promptWholeApp,
				"title":       "Port a whole app to Go",
				"description": "Rewrite a whole CLI, server or library as a pure Go app: map the surface, record it, build a front door, port every unit and lift.",
				"arguments": []map[string]any{
					{"name": "path", "description": "Repository root.", "required": true},
					rustIssue,
					rustDomain,
				},
			},
		},
	}
}

// promptGet renders one prompt as a user message. Unknown names and invalid arguments are
// invalid-params errors; a missing resource is different from a missing prompt.
func promptGet(name string, arguments map[string]any) (map[string]any, error) {
	if name != promptPortUnit && name != promptWholeApp {
		return nil, fmt.Errorf("unknown prompt `%s`: the prompts are %s", name, promptNamesJoined)
	}
	path, ok := promptString(arguments, "path")
	if !ok {
		return nil, fmt.Errorf("prompt `%s` needs the `path` argument", name)
	}

	skill := markdownBody(skillCatalog()[0].Text)
	wholeApp := markdownBody(skillByName("whole-app.md"))
	var description, text string
	switch name {
	case promptPortUnit:
		target := fmt.Sprintf(
			"Port one unit of the repository at %s to Go with golang-anything: run analyze on it first and take the best first port from `start_here`.",
			path,
		)
		unit, hasUnit, err := promptOptionalString(name, arguments, "unit")
		if err != nil {
			return nil, err
		}
		if hasUnit {
			target = fmt.Sprintf("Port the unit `%s` of the repository at %s to Go with golang-anything.", unit, path)
		}
		lang, hasLanguage, err := promptOptionalString(name, arguments, "language")
		if err != nil {
			return nil, err
		}
		language := ""
		if hasLanguage {
			guide, found := languageText(lang)
			if !found {
				return nil, fmt.Errorf("`language` is one of %s, not `%s`", strings.Join(languageNames(), ", "), lang)
			}
			language = "\n\n" + strings.TrimSpace(guide)
		}
		description = "Port one unit to Go"
		text = fmt.Sprintf("%s Call the port done only when gate passes.\n\nFollow this guide:\n\n%s%s", target, skill, language)
	default:
		description = "Port a whole app to Go"
		text = fmt.Sprintf(
			"Rewrite the app at %s as a pure Go app with golang-anything, keeping the original only as reference. "+
				"The app is done only when every unit's `gate` passes and `golang-anything front-door lift <dir>` has passed after the fallback is removed. "+
				"Passing every recorded case is not enough while an obligation has no recorded case: run `golang-anything obligations %s --json` and surface what is not covered. "+
				"Waiving an obligation or editing evidence is the user's decision, never yours.\n\nFollow this guide:\n\n%s\n\nEach unit goes through the per-unit loop:\n\n%s",
			path, path, wholeApp, skill,
		)
	}
	rustIssue, hasIssue, err := promptOptionalString(name, arguments, "rust_issue")
	if err != nil {
		return nil, err
	}
	rustDomain, hasDomain, err := promptOptionalString(name, arguments, "domain")
	if err != nil {
		return nil, err
	}
	if hasIssue || hasDomain {
		var issue, domain *string
		if hasIssue {
			issue = &rustIssue
		}
		if hasDomain {
			domain = &rustDomain
		}
		guide, err := rustguide.Explain(issue, domain)
		if err != nil {
			return nil, err
		}
		text += "\n\n" + guide
	}
	text = appendProjectRules(text, path)
	return map[string]any{
		"description": description,
		"messages": []map[string]any{
			{
				"role":    "user",
				"content": map[string]any{"type": "text", "text": text},
			},
		},
	}, nil
}

// promptString returns a non-blank string argument. Missing, non-string and blank values are
// treated the same: optional arguments are omitted and `path` reports what it needs.
func promptString(arguments map[string]any, key string) (string, bool) {
	value, ok := arguments[key].(string)
	if !ok || strings.TrimSpace(value) == "" {
		return "", false
	}
	return value, true
}

// promptOptionalString distinguishes an omitted optional argument from one supplied with the
// wrong type, null or blank text. The latter is invalid params, as it is upstream, rather than
// silently selecting the default playbook.
func promptOptionalString(prompt string, arguments map[string]any, key string) (string, bool, error) {
	raw, present := arguments[key]
	if !present {
		return "", false, nil
	}
	value, ok := raw.(string)
	if !ok || strings.TrimSpace(value) == "" {
		return "", false, fmt.Errorf("prompt `%s` needs a nonempty string for `%s`", prompt, key)
	}
	return value, true, nil
}

func skillByName(name string) string {
	for _, file := range skillCatalog() {
		if file.Name == name {
			return file.Text
		}
	}
	return ""
}

// appendProjectRules adds the repository's learned rules to a rendered prompt, matching the
// behavior of a client that reads RULES.md before porting. A missing or unreadable rules file
// leaves the prompt intact.
func appendProjectRules(text, root string) string {
	learned, err := rules.Read(root)
	if err != nil || len(learned) == 0 {
		return text
	}
	var b strings.Builder
	b.WriteString(text)
	b.WriteString("\n\n## Project rules\n\n")
	for i, rule := range learned {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString("- ")
		b.WriteString(rule)
	}
	return b.String()
}
