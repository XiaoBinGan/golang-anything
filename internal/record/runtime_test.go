package record

import (
	"strings"
	"testing"
)

func TestRuntimeForCoversEveryJavaScriptFamilyExtension(t *testing.T) {
	cases := map[string]string{
		"a.ts": "node", "a.tsx": "node", "a.mts": "node", "a.cts": "node",
		"a.js": "node", "a.jsx": "node", "a.mjs": "node", "a.cjs": "node",
		"a.pyi": "python", "a.rake": "ruby", "a.kts": "kotlin", "a.psm1": "powershell",
		"a.cc": "cpp", "a.hpp": "cpp", "a.rs": "rust", "a.swift": "swift",
	}
	for file, want := range cases {
		got, err := runtimeFor(file)
		if err != nil || got != want {
			t.Errorf("runtimeFor(%q) = %q, %v; want %q", file, got, err, want)
		}
	}
}

func TestRuntimeForErrorNamesEveryRecorderLanguage(t *testing.T) {
	_, err := runtimeFor("a.coffee")
	if err == nil {
		t.Fatal("a .coffee file has no recorder")
	}
	for _, want := range []string{"TypeScript", "Python", "Ruby", "PHP", "Java", "Kotlin", "C#", "PowerShell", "C/C++", "Rust", "Swift"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the no-recorder message does not name %s: %v", want, err)
		}
	}
}
