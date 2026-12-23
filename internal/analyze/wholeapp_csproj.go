package analyze

import (
	"bytes"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// This file ports the C# project-file part of the upstream whole-app manifest planner. It reads
// root and nested .csproj files: the Web SDK makes a server, the Worker SDK makes a CLI (its
// OutputType is implicit), and an explicit OutputType of Exe makes a CLI. Comments are removed
// before matching so a commented-out SDK or OutputType is not an entry point, and the Web match
// requires a word boundary so WebAssembly is not mistaken for Web.

var wholeAppOutputTypeExeRE = regexp.MustCompile(`(?i)<OutputType(\s([^>"']|"[^"]*"|'[^']*')*)?>\s*Exe\s*</OutputType\s*>`)

// csprojManifestEntries reports one entry point per executable or server C# project. Paths are
// the project's directory relative to root, so a root project yields "." and covers the code
// entries beneath it; the name is the project file name without its extension.
func csprojManifestEntries(root string) []EntryPoint {
	out := []EntryPoint{}
	for _, project := range wholeAppCsprojFiles(root) {
		text, ok := wholeAppReadText(filepath.Join(root, filepath.FromSlash(project)))
		if !ok {
			continue
		}
		text = withoutWholeAppXMLComments(text)
		dir := "."
		name := project
		if slash := strings.LastIndex(project, "/"); slash >= 0 {
			dir = project[:slash]
			name = project[slash+1:]
		}
		name = strings.TrimSuffix(name, ".csproj")
		switch {
		case wholeAppCsprojUsesSDK(text, "Web"):
			out = append(out, EntryPoint{
				Kind:     WholeAppServer,
				Path:     dir,
				Name:     name,
				Evidence: "`" + project + "` uses the web SDK",
			})
		case wholeAppCsprojUsesSDK(text, "Worker"):
			out = append(out, EntryPoint{
				Kind:     WholeAppCLI,
				Path:     dir,
				Name:     name,
				Evidence: "`" + project + "` uses the worker SDK",
			})
		case wholeAppOutputTypeExeRE.MatchString(text):
			out = append(out, EntryPoint{
				Kind:     WholeAppCLI,
				Path:     dir,
				Name:     name,
				Evidence: "`" + project + "` builds an executable",
			})
		}
	}
	return out
}

// wholeAppCsprojFiles walks the project tree for .csproj files, skipping generated build and
// package directories. The returned slash-separated paths are relative to root and sorted.
func wholeAppCsprojFiles(root string) []string {
	if root == "" {
		return nil
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil
	}
	var out []string
	_ = filepath.WalkDir(abs, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry == nil {
			return nil
		}
		if entry.IsDir() {
			if path == abs {
				return nil
			}
			switch entry.Name() {
			case "bin", "obj", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(entry.Name()) != ".csproj" {
			return nil
		}
		rel, err := filepath.Rel(abs, path)
		if err != nil {
			return nil
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(out)
	return out
}

// wholeAppCsprojUsesSDK reports whether the project names Microsoft.NET.Sdk.<name>. A longer
// SDK name such as Microsoft.NET.Sdk.WebAssembly does not match because of the word boundary.
func wholeAppCsprojUsesSDK(text, name string) bool {
	re, err := regexp.Compile(`Microsoft\.NET\.Sdk\.` + name + `\b`)
	return err == nil && re.MatchString(text)
}

// withoutWholeAppXMLComments blanks XML comments while keeping offsets and line breaks, so
// tags that exist only in comments cannot become entry points.
func withoutWholeAppXMLComments(text string) string {
	out := []byte(text)
	start := 0
	for start < len(out) {
		open := bytes.Index(out[start:], []byte("<!--"))
		if open < 0 {
			break
		}
		open += start
		closeAt := bytes.Index(out[open+4:], []byte("-->"))
		end := len(out)
		if closeAt >= 0 {
			end = open + 4 + closeAt + 3
		}
		for i := open; i < end; i++ {
			if out[i] != '\n' && out[i] != '\r' {
				out[i] = ' '
			}
		}
		start = end
	}
	return string(out)
}
