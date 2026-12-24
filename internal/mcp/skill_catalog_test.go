//go:build cgo

package mcp

import (
	"io/fs"
	"strings"
	"testing"
)

func TestSkillCatalogListsEveryEmbeddedSkillFile(t *testing.T) {
	listed := map[string]bool{}
	for _, name := range skillNames {
		if listed[name] {
			t.Errorf("skill name %q is listed twice", name)
		}
		listed[name] = true
		if _, err := fs.Stat(embeddedSkills, "skills/port-to-go/"+name); err != nil {
			t.Errorf("listed skill file %q is not embedded: %v", name, err)
		}
	}
	err := fs.WalkDir(embeddedSkills, "skills/port-to-go", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name := strings.TrimPrefix(path, "skills/port-to-go/")
		if !listed[name] {
			t.Errorf("embedded skill file %q is not in skillNames and would not be installed", name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The installed skill follows rust-anything v6.3.0's skill folder (the root guide, whole-app,
// new-app and one guide per upstream language) and adds a guide for every language this port
// supports beyond that set.
func TestSkillCatalogInstallsEveryUpstreamGuideAndEverySupportedLanguage(t *testing.T) {
	want := []string{
		"SKILL.md", "whole-app.md", "new-app.md",
		"languages/typescript.md", "languages/python.md", "languages/go.md",
		"languages/ruby.md", "languages/java.md", "languages/kotlin.md",
		"languages/c.md", "languages/php.md", "languages/csharp.md",
		"languages/powershell.md", "languages/swift.md",
		// Languages this port supports beyond the upstream skill set.
		"languages/cpp.md", "languages/rust.md", "languages/scala.md",
		"languages/elixir.md", "languages/bash.md", "languages/lua.md",
	}
	have := map[string]bool{}
	for _, name := range skillNames {
		have[name] = true
	}
	for _, name := range want {
		if !have[name] {
			t.Errorf("skill catalog lacks %q", name)
		}
	}
	for _, guide := range want[3:] {
		text, err := embeddedSkills.ReadFile("skills/port-to-go/" + guide)
		if err != nil {
			t.Errorf("reading %q: %v", guide, err)
			continue
		}
		if !strings.HasPrefix(string(text), "# ") || len(text) < 200 {
			t.Errorf("skill guide %q is empty or has no heading", guide)
		}
	}
}
