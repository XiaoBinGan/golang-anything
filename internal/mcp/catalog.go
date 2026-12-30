package mcp

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"strings"
	"sync"
)

const (
	// skillRoot is where the workflow skill's files live for the MCP skills extension.
	skillRoot       = "skill://golang-anything/"
	skillsExtension = "io.modelcontextprotocol/skills"
)

// instructions tells a client what the server is for before it starts listing capabilities.
const instructions = "Port existing code to Go one verified unit at a time: analyze -> scaffold -> " +
	"record -> write Go -> bridge -> gate -> check. Never call a port done before gate passes; " +
	"read RULES.md before porting and use rules to record corrections from the user."

// The skill files this build ships. Keeping the list explicit makes the resource and prompt
// catalogs deterministic instead of dependent on filesystem walk order.
var skillNames = [...]string{
	"SKILL.md",
	"whole-app.md",
	"new-app.md",
	"languages/typescript.md",
	"languages/python.md",
	"languages/ruby.md",
	"languages/java.md",
	"languages/kotlin.md",
	"languages/csharp.md",
	"languages/php.md",
	"languages/powershell.md",
	"languages/c.md",
	"languages/cpp.md",
	"languages/rust.md",
	"languages/swift.md",
	"languages/lua.md",
	"languages/bash.md",
	"languages/scala.md",
	"languages/elixir.md",
	"languages/go.md",
}

//go:embed skills/port-to-go
var embeddedSkills embed.FS

type skillFile struct {
	Name string
	Text string
}

// SkillFile is one file of the workflow skill embedded in this binary. Setup installs these same
// bytes into an agent's skills directory, so the installed skill and MCP resource cannot drift.
type SkillFile struct {
	Name string
	Text string
}

// SkillFiles returns a copy of the embedded workflow skill files in catalog order.
func SkillFiles() []SkillFile {
	files := make([]SkillFile, 0, len(skillCatalog()))
	for _, file := range skillCatalog() {
		files = append(files, SkillFile{Name: file.Name, Text: file.Text})
	}
	return files
}

var skillCatalogOnce sync.Once
var skillCatalogValue []skillFile

// skillCatalog reads the embedded workflow skill once, in the order resources are listed.
// Zero-value once state keeps analyze, which never serves skills, from running an init task.
func skillCatalog() []skillFile {
	skillCatalogOnce.Do(func() { skillCatalogValue = mustSkillCatalog() })
	return skillCatalogValue
}

func mustSkillCatalog() []skillFile {
	files := make([]skillFile, 0, len(skillNames))
	for _, name := range skillNames {
		raw, err := embeddedSkills.ReadFile("skills/port-to-go/" + name)
		if err != nil {
			panic(fmt.Sprintf("embedded MCP skill resource %q: %v", name, err))
		}
		files = append(files, skillFile{Name: name, Text: string(raw)})
	}
	return files
}

// capabilities is the initialize/server/discover surface. The existing tools stay exactly as
// they were; prompts, resources and the skills extension are additional opt-in surfaces.
func capabilities() map[string]any {
	return map[string]any{
		"tools":      map[string]any{},
		"prompts":    map[string]any{},
		"resources":  map[string]any{},
		"extensions": map[string]any{skillsExtension: map[string]any{}},
	}
}

// splitFrontmatter separates YAML-like frontmatter from a Markdown document. A document without
// a closing delimiter is not frontmatter: its text is kept whole, as the prompt playbooks expect.
func splitFrontmatter(markdown string) (header, body string, ok bool) {
	firstEnd := strings.IndexByte(markdown, '\n')
	if firstEnd < 0 || strings.TrimSuffix(markdown[:firstEnd], "\r") != "---" {
		return "", "", false
	}
	rest := markdown[firstEnd+1:]
	offset := 0
	for {
		relEnd := strings.IndexByte(rest[offset:], '\n')
		lineEnd := len(rest)
		if relEnd >= 0 {
			lineEnd = offset + relEnd
		}
		if strings.TrimSuffix(rest[offset:lineEnd], "\r") == "---" {
			bodyStart := lineEnd
			if relEnd >= 0 {
				bodyStart = lineEnd + 1
			}
			return rest[:offset], strings.TrimSpace(rest[bodyStart:]), true
		}
		if relEnd < 0 {
			return "", "", false
		}
		offset = lineEnd + 1
	}
}

// markdownBody strips frontmatter and surrounding whitespace from a skill document, leaving
// documents without frontmatter unchanged apart from trimming.
func markdownBody(markdown string) string {
	if _, body, ok := splitFrontmatter(markdown); ok {
		return body
	}
	return strings.TrimSpace(markdown)
}

// skillFrontmatter parses the simple `key: value` header lines the embedded skill uses.
func skillFrontmatter(markdown string) map[string]string {
	out := map[string]string{}
	header, _, ok := splitFrontmatter(markdown)
	if !ok {
		return out
	}
	for _, line := range strings.Split(header, "\n") {
		key, value, found := strings.Cut(strings.TrimSuffix(line, "\r"), ":")
		if !found {
			continue
		}
		out[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return out
}

func skillDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return fmt.Sprintf("sha256:%x", sum[:])
}

// skillEntry is the one skill exposed by the MCP skills extension, with each file's digest and
// byte size so a client can cache or verify the resources it reads.
func skillEntry() map[string]any {
	files := make([]map[string]any, 0, len(skillCatalog()))
	for _, file := range skillCatalog() {
		files = append(files, map[string]any{
			"uri":    skillRoot + file.Name,
			"digest": skillDigest(file.Text),
			"size":   len(file.Text),
		})
	}
	frontmatter := map[string]any{}
	for key, value := range skillFrontmatter(skillCatalog()[0].Text) {
		frontmatter[key] = value
	}
	return map[string]any{
		"uri":         skillRoot + "SKILL.md",
		"frontmatter": frontmatter,
		"resources":   files,
	}
}

func resourceList() []map[string]any {
	resources := make([]map[string]any, 0, len(skillCatalog()))
	for _, file := range skillCatalog() {
		resources = append(resources, map[string]any{
			"uri":      skillRoot + file.Name,
			"name":     "golang-anything/" + file.Name,
			"mimeType": "text/markdown",
		})
	}
	return resources
}

// resourceText returns the embedded Markdown for a skill resource URI, and never reads files
// outside the embedded catalog.
func resourceText(uri string) (string, bool) {
	name, found := strings.CutPrefix(uri, skillRoot)
	if !found || name == "" {
		return "", false
	}
	for _, file := range skillCatalog() {
		if file.Name == name {
			return file.Text, true
		}
	}
	return "", false
}

// skillByURI answers the skills/get method. Only the entry document names a skill; its other
// files are resources, not separate skills.
func skillByURI(uri string) (map[string]any, bool) {
	if uri != skillRoot+"SKILL.md" {
		return nil, false
	}
	return skillEntry(), true
}
