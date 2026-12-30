package bridge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRunWritesEveryWrapperAndTheWireEachSpeaks: `bridge` is the one place that decides which language talks JSON and which talks the tab protocol, and it had no test at all.
// Java, Kotlin and PowerShell have no JSON reader in their standard libraries, so they must ask for `--tab`; the rest must not.
func TestRunWritesEveryWrapperAndTheWireEachSpeaks(t *testing.T) {
	dir := t.TempDir()
	files, err := Run(Options{CrateDir: dir, Crate: "example.com/x/crate", Unit: "src/a.ts", Exports: []string{"pad"}})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	// `portctl` itself is compiled by `build`; what `bridge` writes is its source, `cmd/portctl/main.go`.
	for _, want := range []string{"index.cjs", "port.py", "port.rb", "port.sh", "port.lua", "port.exs", "Port.scala", "port.php", "Port.cs", "Port.java", "Port.kt", "port.ps1", "Port.swift", "answer.go"} {
		found := false
		for _, f := range files {
			if filepath.Base(f) == want {
				found = true
			}
		}
		if !found {
			t.Errorf("bridge did not report writing %s (said %v)", want, files)
		}
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Errorf("%s was reported but is not on disk: %v", want, err)
		}
	}
	tab := map[string]bool{"Port.java": true, "Port.kt": true, "Port.scala": true, "port.ps1": true, "Port.swift": true, "port.sh": true, "port.lua": true}
	for name := range tab {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "--tab") {
			t.Errorf("%s speaks the tab protocol but does not ask for --tab", name)
		}
	}
	for _, name := range []string{"port.py", "port.rb", "port.php", "port.exs", "Port.cs"} {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), "--tab") {
			t.Errorf("%s reads JSON, so it must not ask for --tab", name)
		}
	}
}

// TestEveryWrapperNamesTheExport: a wrapper that does not carry the export is a bridge that answers "not ported" for a function the crate does carry.
func TestEveryWrapperNamesTheExport(t *testing.T) {
	dir := t.TempDir()
	if _, err := Run(Options{CrateDir: dir, Crate: "example.com/x/crate", Unit: "src/a.ts", Exports: []string{"pad"}}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, name := range []string{"port.py", "port.rb", "port.php", "port.exs", "Port.scala", "Port.cs", "Port.java", "Port.kt", "port.ps1", "Port.swift"} {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "pad") {
			t.Errorf("%s does not mention the export `pad`", name)
		}
	}
}

func TestPowerShellWrapperDoesNotEchoUnitAndAvoidsArgsCollision(t *testing.T) {
	dir := t.TempDir()
	if _, err := Run(Options{
		CrateDir: dir, Crate: "example.com/x/crate",
		Unit:    "mod.psm1\nWrite-Host bad",
		Exports: []string{"Get-ItemVal"},
	}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(dir, "port.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "Write-Host bad") {
		t.Error("the unit name, which can contain a newline, leaked into the generated PowerShell wrapper")
	}
	if !strings.Contains(string(body), "param([Parameter(ValueFromRemainingArguments = $true)]$Rest)") {
		t.Error("the wrapper no longer binds its own argument variable")
	}
	if !strings.Contains(string(body), `Invoke-GoPort "Get-ItemVal" $Rest`) {
		t.Errorf("wrapper does not pass the export and its own argument variable:\n%s", body)
	}
	if strings.Contains(string(body), "RedirectStandardError = $true") {
		t.Error("the PowerShell wrapper redirects stderr and never reads it; a chatty port fills the pipe and holds the call")
	}
}
