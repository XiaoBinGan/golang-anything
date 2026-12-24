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

// wholeAppCSharpTestPackages are the NuGet packages upstream treats as marking a test project;
// every package that project references is dev-only and stays out of the runtime dependency list.
var wholeAppCSharpTestPackages = []string{
	"xunit", "NUnit", "NUnit3TestAdapter", "NUnitLite", "MSTest", "MSTest.TestAdapter",
	"MSTest.TestFramework", "TUnit", "TUnit.Core", "Microsoft.NET.Test.Sdk",
}

// wholeAppCSharpBuildOnly are prefixes of packages that only run at build or analysis time.
var wholeAppCSharpBuildOnly = []string{
	"Microsoft.SourceLink.", "Microsoft.NETFramework.ReferenceAssemblies",
	"Microsoft.CodeAnalysis.NetAnalyzers", "Microsoft.CodeAnalysis.PublicApiAnalyzers",
	"Microsoft.CodeAnalysis.BannedApiAnalyzers", "StyleCop.Analyzers", "Nerdbank.GitVersioning",
	"MinVer", "coverlet.", "Roslynator.", "SonarAnalyzer.",
}

type wholeAppCSharpRef struct {
	name      string
	buildOnly bool
}

// csharpDeclaredPackages reads the runtime PackageReference ids of every non-test project under
// root. PackageReference tags are parsed with quoted attributes in mind, XML comments are
// blanked first, and PrivateAssets="all" (attribute or child element) and build-only tooling
// packages are excluded, as upstream's C# discover does.
func csharpDeclaredPackages(root string) map[string]bool {
	out := map[string]bool{}
	for _, project := range wholeAppCsprojFiles(root) {
		text, ok := wholeAppReadText(filepath.Join(root, filepath.FromSlash(project)))
		if !ok {
			continue
		}
		text = withoutWholeAppXMLComments(text)
		refs := wholeAppCSharpPackageRefs(text)
		if wholeAppCSharpTestProject(text, refs) {
			continue
		}
		for _, ref := range refs {
			if ref.name != "" && !ref.buildOnly {
				out[ref.name] = true
			}
		}
	}
	return out
}

func wholeAppCSharpPackageRefs(text string) []wholeAppCSharpRef {
	var refs []wholeAppCSharpRef
	for _, tag := range strings.Split(text, "<PackageReference")[1:] {
		if tag == "" || !(isWholeAppXMLSpace(tag[0]) || tag[0] == '>' || tag[0] == '/') {
			continue
		}
		openEnd := wholeAppXMLTagEnd(tag)
		if openEnd < 0 {
			continue
		}
		open := tag[:openEnd]
		name := wholeAppXMLAttribute(open, "Include")
		if name == "" {
			continue
		}
		buildOnly := wholeAppCSharpBuildOnlyName(name)
		if !buildOnly {
			if value, ok := wholeAppXMLAttributeOK(open, "PrivateAssets"); ok && strings.EqualFold(strings.TrimSpace(value), "all") {
				buildOnly = true
			}
		}
		if !buildOnly && !strings.HasSuffix(strings.TrimSpace(open), "/") {
			after := tag[openEnd+1:]
			body := after
			if at := strings.Index(after, "</PackageReference>"); at >= 0 {
				body = after[:at]
			}
			if wholeAppCSharpPrivateAssetsAllRE.MatchString(body) {
				buildOnly = true
			}
		}
		refs = append(refs, wholeAppCSharpRef{name: name, buildOnly: buildOnly})
	}
	return refs
}

var wholeAppCSharpPrivateAssetsAllRE = regexp.MustCompile(`(?is)<PrivateAssets>\s*all\s*</PrivateAssets\s*>`)

func wholeAppCSharpTestProject(text string, refs []wholeAppCSharpRef) bool {
	for _, ref := range refs {
		for _, test := range wholeAppCSharpTestPackages {
			if strings.EqualFold(ref.name, test) {
				return true
			}
		}
		for _, family := range []string{"xunit.", "NUnit."} {
			if len(ref.name) >= len(family) && strings.EqualFold(ref.name[:len(family)], family) {
				return true
			}
		}
	}
	return wholeAppCSharpIsTestProjectRE.MatchString(text)
}

var wholeAppCSharpIsTestProjectRE = regexp.MustCompile(`(?is)<IsTestProject>\s*true\s*</IsTestProject\s*>`)

func wholeAppCSharpBuildOnlyName(name string) bool {
	for _, prefix := range wholeAppCSharpBuildOnly {
		if len(name) >= len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
			return true
		}
	}
	return false
}

func isWholeAppXMLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// wholeAppXMLTagEnd returns the index of the '>' that closes an XML open tag, ignoring '>'
// inside a single- or double-quoted attribute value.
func wholeAppXMLTagEnd(tag string) int {
	var quote byte
	for i := 0; i < len(tag); i++ {
		c := tag[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i
		}
	}
	return -1
}

// wholeAppXMLAttribute returns an attribute value or "" when absent.
func wholeAppXMLAttribute(tag, want string) string {
	value, _ := wholeAppXMLAttributeOK(tag, want)
	return value
}

// wholeAppXMLAttributeOK reads name="value" or name='value', with any amount of whitespace
// around '='. A name that only appears inside another quoted value is not an attribute.
func wholeAppXMLAttributeOK(tag, want string) (string, bool) {
	for i := 0; i < len(tag); {
		c := tag[i]
		if c == '"' || c == '\'' {
			quote := c
			i++
			for i < len(tag) && tag[i] != quote {
				i++
			}
			if i < len(tag) {
				i++
			}
			continue
		}
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_') {
			i++
			continue
		}
		end := i + 1
		for end < len(tag) && (tag[end] >= 'A' && tag[end] <= 'Z' || tag[end] >= 'a' && tag[end] <= 'z' ||
			tag[end] >= '0' && tag[end] <= '9' || tag[end] == '_' || tag[end] == '-' || tag[end] == ':' || tag[end] == '.') {
			end++
		}
		name := tag[i:end]
		j := end
		for j < len(tag) && isWholeAppXMLSpace(tag[j]) {
			j++
		}
		if j >= len(tag) || tag[j] != '=' {
			i = end
			continue
		}
		j++
		for j < len(tag) && isWholeAppXMLSpace(tag[j]) {
			j++
		}
		if j >= len(tag) || (tag[j] != '"' && tag[j] != '\'') {
			i = end
			continue
		}
		quote := tag[j]
		valueStart := j + 1
		valueEnd := valueStart
		for valueEnd < len(tag) && tag[valueEnd] != quote {
			valueEnd++
		}
		if valueEnd >= len(tag) {
			return "", false
		}
		if name == want {
			return tag[valueStart:valueEnd], true
		}
		i = valueEnd + 1
	}
	return "", false
}
