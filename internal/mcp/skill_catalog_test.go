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
