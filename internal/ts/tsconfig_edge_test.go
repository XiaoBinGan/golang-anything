package ts

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func writeTSFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertAliasCandidates(t *testing.T, aliases PathAliases, specifier string, want ...string) {
	t.Helper()
	if got := aliases.Candidates(specifier); !slices.Equal(got, want) {
		t.Fatalf("Candidates(%q) = %v, want %v (entries=%+v)", specifier, got, want, aliases.Entries)
	}
}

func TestAbsoluteTargetsInJSONCParentStayInsideProject(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "tsconfig.json"), `{"extends":"./parent.jsonc"}`)
	config := fmt.Sprintf(
		`{"compilerOptions":{"baseUrl":"web","paths":{"@/*":[%q,%q],"local":["./test"]}}}`,
		root+"/src/*", root+"/../external/*",
	)
	writeTSFile(t, filepath.Join(root, "parent.jsonc"), "// inherited\n"+config)

	aliases := (PathAliases{}).Nearest(root, "")
	assertAliasCandidates(t, aliases, "@/helper", "src/helper")
	assertAliasCandidates(t, aliases, "local", "web/test")
}

func TestReadsNearestJSConfigWhenTSConfigIsAbsent(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "web", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTSFile(t, filepath.Join(root, "web", "jsconfig.json"),
		`{"compilerOptions":{"paths":{"@/*":["src/*"]}}}`)
	jsAliases := (PathAliases{}).Nearest(root, "web/src")
	assertAliasCandidates(t, jsAliases, "@/math", "web/src/math")

	writeTSFile(t, filepath.Join(root, "web", "tsconfig.json"),
		`{"compilerOptions":{"paths":{"@/*":["generated/*"]}}}`)
	tsAliases := (PathAliases{}).Nearest(root, "web/src")
	assertAliasCandidates(t, tsAliases, "@/math", "web/generated/math")
}

func TestUnusableJSConfigDoesNotHideAncestorTSConfig(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "web", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTSFile(t, filepath.Join(root, "tsconfig.json"),
		`{"compilerOptions":{"paths":{"@/*":["shared/*"]}}}`)
	nested := filepath.Join(root, "web", "jsconfig.json")

	writeTSFile(t, nested, "{")
	malformed := (PathAliases{}).Nearest(root, "web/src")
	writeTSFile(t, nested, `{"compilerOptions":{"paths":{"@/*":[]}}}`)
	empty := (PathAliases{}).Nearest(root, "web/src")
	writeTSFile(t, nested, `{"compilerOptions":{"paths":{"@/*":["src/*"]}}}`)
	writeTSFile(t, filepath.Join(root, "web", "tsconfig.json"), "{}")
	authoritative := (PathAliases{}).Nearest(root, "web/src")

	assertAliasCandidates(t, malformed, "@/math", "shared/math")
	assertAliasCandidates(t, empty, "@/math", "shared/math")
	if len(authoritative.Entries) != 0 {
		t.Fatalf("entries=%+v", authoritative.Entries)
	}
}

func TestResolvesScopedPackageExtendsFromNodeModules(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "tsconfig.json"),
		`{"extends":"@tsconfig/node20/tsconfig.json","compilerOptions":{"paths":{"@app/*":["app/*"]}}}`)
	writeTSFile(t, filepath.Join(root, "node_modules", "@tsconfig", "node20", "tsconfig.json"),
		`{"compilerOptions":{"baseUrl":".","paths":{"@shared/*":["shared/*"]}}}`)

	aliases := (PathAliases{}).Nearest(root, "")
	assertAliasCandidates(t, aliases, "@shared/date")
	assertAliasCandidates(t, aliases, "@app/main", "node_modules/@tsconfig/node20/app/main")
}

func TestResolvesDottedExtensionlessConfigNames(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "tsconfig.json"),
		`{ "extends": "./configs/tsconfig.base" }`)
	writeTSFile(t, filepath.Join(root, "configs", "tsconfig.base.json"),
		`{ "compilerOptions": { "paths": { "@shared/*": ["src/*"] } } }`)

	aliases := (PathAliases{}).Nearest(root, "")
	assertAliasCandidates(t, aliases, "@shared/date", "configs/src/date")
}

func TestPackageJSONSymlinksCannotEscapeProjectRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs extra privileges on Windows")
	}
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "node_modules", "shared-config"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTSFile(t, filepath.Join(root, "tsconfig.json"), `{ "extends": "shared-config" }`)
	writeTSFile(t, filepath.Join(outside, "package.json"), `{ "tsconfig": "outside.json" }`)
	writeTSFile(t, filepath.Join(outside, "outside.json"),
		`{ "compilerOptions": { "paths": { "@outside/*": ["src/*"] } } }`)
	if err := os.Symlink(
		filepath.Join(outside, "package.json"),
		filepath.Join(root, "node_modules", "shared-config", "package.json"),
	); err != nil {
		t.Fatal(err)
	}

	aliases := (PathAliases{}).Nearest(root, "")
	assertAliasCandidates(t, aliases, "@outside/date")
}

func TestResolvesPackageRootUsingPackageJSONTSConfigField(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "tsconfig.json"), `{"extends":"shared-config"}`)
	writeTSFile(t, filepath.Join(root, "node_modules", "shared-config", "package.json"),
		`{"name":"shared-config","tsconfig":"config/base.json"}`)
	writeTSFile(t, filepath.Join(root, "node_modules", "shared-config", "config", "base.json"),
		`{"compilerOptions":{"paths":{"@shared/*":["src/*"]}}}`)

	aliases := (PathAliases{}).Nearest(root, "")
	assertAliasCandidates(t, aliases, "@shared/date", "node_modules/shared-config/config/src/date")
}

func TestResolvesPackageExtendsFromAncestorNodeModules(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "apps", "web", "tsconfig.json"),
		`{"extends":"shared-config"}`)
	writeTSFile(t, filepath.Join(root, "node_modules", "shared-config", "tsconfig.json"),
		`{"compilerOptions":{"paths":{"@shared/*":["src/*"]}}}`)

	aliases := (PathAliases{}).Nearest(root, "apps/web/src")
	assertAliasCandidates(t, aliases, "@shared/date", "node_modules/shared-config/src/date")
}

func TestPackageExtendsCannotEscapeProjectRoot(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "tsconfig.json"),
		`{"extends":"../../outside-config"}`)
	if aliases := (PathAliases{}).Nearest(root, ""); len(aliases.Entries) != 0 {
		t.Fatalf("entries=%+v", aliases.Entries)
	}
}

func TestJSON5ConfigSyntax(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "base.json5"),
		`{
			// inherited options
			compilerOptions: {
				paths: { '@base/*': ['lib/*'], },
			},
		}`)
	writeTSFile(t, filepath.Join(root, "tsconfig.json"),
		`{
			/* JSON5 keys, strings, numbers, and trailing commas are all accepted. */
			extends: './base.json5',
			compilerOptions: {
				baseUrl: 'web',
				paths: {
					'@app/*': ['src/*',],
					plain: ['only'],
				},
			},
			extras: { ratio: .5, mask: 0x2a, words: ['ok',], },
		}`)

	aliases := (PathAliases{}).Nearest(root, "")
	assertAliasCandidates(t, aliases, "@app/helper", "web/src/helper")
	assertAliasCandidates(t, aliases, "plain", "web/only")
	assertAliasCandidates(t, aliases, "@base/helper")
}

func TestExtendsArrayLaterParentWins(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "tsconfig.json"),
		`{ extends: ['./configs/base-a.json5', './configs/base-b.json', 7, null,], }`)
	writeTSFile(t, filepath.Join(root, "configs", "base-a.json5"),
		`{ compilerOptions: { baseUrl: 'a-base', paths: { '@pick/*': ['a/*'], }, }, }`)
	writeTSFile(t, filepath.Join(root, "configs", "base-b.json"),
		`{"compilerOptions":{"paths":{"@pick/*":["b/*"]}}}`)

	aliases := (PathAliases{}).Nearest(root, "")
	assertAliasCandidates(t, aliases, "@pick/x", "configs/a-base/b/x")
}

func TestBaseURLAndPathsInheritance(t *testing.T) {
	t.Run("child paths replace parent paths while inherited base URL remains", func(t *testing.T) {
		root := t.TempDir()
		writeTSFile(t, filepath.Join(root, "base.json"),
			`{"compilerOptions":{"baseUrl":"base","paths":{"@parent/*":["p/*"]}}}`)
		writeTSFile(t, filepath.Join(root, "tsconfig.json"),
			`{"extends":"./base.json","compilerOptions":{"paths":{"@child/*":["c/*"]}}}`)

		aliases := (PathAliases{}).Nearest(root, "")
		assertAliasCandidates(t, aliases, "@parent/x")
		assertAliasCandidates(t, aliases, "@child/x", "base/c/x")
	})

	t.Run("child base URL resolves inherited paths", func(t *testing.T) {
		root := t.TempDir()
		writeTSFile(t, filepath.Join(root, "configs", "base.json"),
			`{"compilerOptions":{"paths":{"@shared/*":["src/*"]}}}`)
		writeTSFile(t, filepath.Join(root, "tsconfig.json"),
			`{"extends":"./configs/base.json","compilerOptions":{"baseUrl":"web"}}`)

		aliases := (PathAliases{}).Nearest(root, "")
		assertAliasCandidates(t, aliases, "@shared/x", "web/src/x")
	})

	t.Run("escaping child base URL does not replace inherited base URL", func(t *testing.T) {
		root := t.TempDir()
		writeTSFile(t, filepath.Join(root, "base.json"),
			`{"compilerOptions":{"baseUrl":"web","paths":{"@x/*":["src/*"]}}}`)
		writeTSFile(t, filepath.Join(root, "tsconfig.json"),
			`{"extends":"./base.json","compilerOptions":{"baseUrl":"../outside"}}`)

		aliases := (PathAliases{}).Nearest(root, "")
		assertAliasCandidates(t, aliases, "@x/y", "web/src/y")
	})
}

func TestPathsOrderAndNonStringTargets(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "tsconfig.json"), `{"compilerOptions":{"paths":{
		"*b":["first/*"],
		"*ab":["second/*"],
		"literal":["lit.ts"],
		"filtered":[3,null,"ok"],
		"empty":7
	}}}`)

	aliases := (PathAliases{}).Nearest(root, "")
	var patterns []string
	for _, entry := range aliases.Entries {
		patterns = append(patterns, entry.Pattern)
	}
	if want := []string{"*b", "*ab", "literal", "filtered", "empty"}; !slices.Equal(patterns, want) {
		t.Fatalf("patterns=%v, want %v", patterns, want)
	}
	assertAliasCandidates(t, aliases, "ab", "first/a")
	assertAliasCandidates(t, aliases, "literal", "lit.ts")
	assertAliasCandidates(t, aliases, "filtered", "ok")
	if got := aliases.Entries[4].Targets; len(got) != 0 {
		t.Fatalf("empty targets=%v", got)
	}
}

func TestMalformedAndEmptyTSConfigStopsNearestSearch(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "tsconfig.json"),
		`{"compilerOptions":{"paths":{"@root/*":["shared/*"]}}}`)
	if err := os.MkdirAll(filepath.Join(root, "web", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTSFile(t, filepath.Join(root, "web", "jsconfig.json"),
		`{"compilerOptions":{"paths":{"@js/*":["js/*"]}}}`)

	for _, content := range []string{"", "  // comment only\n", "{", "{}", "[]"} {
		writeTSFile(t, filepath.Join(root, "web", "tsconfig.json"), content)
		if aliases := (PathAliases{}).Nearest(root, "web/src"); len(aliases.Entries) != 0 {
			t.Errorf("tsconfig %q: entries=%+v", content, aliases.Entries)
		}
	}

	if err := os.Remove(filepath.Join(root, "web", "tsconfig.json")); err != nil {
		t.Fatal(err)
	}
	jsAliases := (PathAliases{}).Nearest(root, "web/src")
	assertAliasCandidates(t, jsAliases, "@js/x", "web/js/x")
}

func TestPackageJSONMustBeStrictJSON(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "tsconfig.json"), `{"extends":"shared-config"}`)
	writeTSFile(t, filepath.Join(root, "node_modules", "shared-config", "package.json"),
		`{ // package.json is parsed as strict JSON
			"tsconfig": "commented.json"
		}`)
	writeTSFile(t, filepath.Join(root, "node_modules", "shared-config", "commented.json"),
		`{"compilerOptions":{"paths":{"@commented/*":["commented/*"]}}}`)
	writeTSFile(t, filepath.Join(root, "node_modules", "shared-config", "tsconfig.json"),
		`{"compilerOptions":{"paths":{"@fallback/*":["src/*"]}}}`)

	aliases := (PathAliases{}).Nearest(root, "")
	assertAliasCandidates(t, aliases, "@commented/x")
	assertAliasCandidates(t, aliases, "@fallback/x", "node_modules/shared-config/src/x")
}

func TestConfigDirectoryEntryPoint(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "tsconfig.json"), `{"extends":"./configs/shared"}`)
	writeTSFile(t, filepath.Join(root, "configs", "shared", "package.json"),
		`{"tsconfig":"base.json"}`)
	writeTSFile(t, filepath.Join(root, "configs", "shared", "base.json"),
		`{"compilerOptions":{"paths":{"@dir/*":["src/*"]}}}`)

	aliases := (PathAliases{}).Nearest(root, "")
	assertAliasCandidates(t, aliases, "@dir/x", "configs/shared/src/x")
}

func TestCyclicSelfExtendsStillReadsWildcardPaths(t *testing.T) {
	root := t.TempDir()
	writeTSFile(t, filepath.Join(root, "tsconfig.json"),
		`{"extends":["./tsconfig.json","./tsconfig.json","./tsconfig.json","./tsconfig.json"],"compilerOptions":{"paths":{"*":["src/*"]}}}`)
	writeTSFile(t, filepath.Join(root, "src", "index.ts"), "export const x = 1\n")
	aliases := (PathAliases{}).Nearest(root, "")
	assertAliasCandidates(t, aliases, "lodash", "src/lodash")
	assertAliasCandidates(t, aliases, "@scope/pkg", "src/@scope/pkg")
}
