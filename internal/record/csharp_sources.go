package record

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// CopyCSharpSiblings copies the C# sources beside a unit into <dir>/Sib/<relative path>, preserving
// subdirectories. C# projects usually split a namespace across folders (Collections/, WellKnownTypes/,
// Reflection/); copying only the direct *.cs files made every such unit fail with CS0234, and the flat
// Sibling_<name>.cs copies also collided on repeated basenames. build outputs, version control, work
// directories and port crates are skipped.
func CopyCSharpSiblings(unitPath, dir string) error {
	root := filepath.Dir(unitPath)
	absUnit, err := filepath.Abs(unitPath)
	if err != nil {
		absUnit = unitPath
	}
	count := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if path == root {
				return nil
			}
			switch d.Name() {
			case "bin", "obj", "go-ports", ".git", "work", "node_modules", ".golang-anything":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".cs") {
			return nil
		}
		abs, err := filepath.Abs(path)
		if err == nil && abs == absUnit {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		count++
		if count > 2000 {
			return fmt.Errorf("more than 2000 C# sibling files under %s; use a unit from a narrower project", root)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		dst := filepath.Join(dir, "Sib", rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, body, 0o644)
	})
	if err != nil {
		return fmt.Errorf("copying C# siblings: %w", err)
	}
	return nil
}
