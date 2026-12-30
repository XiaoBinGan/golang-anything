package record

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/switched"
	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

func requirePowerShell(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("pwsh"); err != nil {
		t.Skip("pwsh is not installed")
	}
}

func powerShellCase(t *testing.T, cases, fn, argsJSON string) map[string]any {
	t.Helper()
	fnJSON, err := json.Marshal(fn)
	if err != nil {
		t.Fatal(err)
	}
	prefix := `{"fn":` + string(fnJSON) + `,"args":` + argsJSON + `,`
	for _, line := range strings.Split(cases, "\n") {
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		var c map[string]any
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			t.Fatalf("bad case line %q: %v", line, err)
		}
		c["raw"] = line
		return c
	}
	t.Fatalf("no case %s with args %s in:\n%s", fn, argsJSON, cases)
	return nil
}

// TestPowerShellRecordsObjectsUndefinedAndTypedInputs covers the portable half of upstream
// tests/powershell.rs: ordered dictionaries and PSCustomObjects are JSON objects, an undefined
// argument keeps the parameter's default, JSON objects bind to [hashtable], and a thrown
// exception carries its full .NET type name.
func TestPowerShellRecordsObjectsUndefinedAndTypedInputs(t *testing.T) {
	requirePowerShell(t)
	root := t.TempDir()
	source := `function Get-WordCount {
    param([string]$Text)
    $counts = [ordered]@{}
    foreach ($word in $Text -split '\s+') {
        if ($word -eq '') { continue }
        $key = $word.ToLowerInvariant()
        if ($counts.Contains($key)) { $counts[$key] += 1 } else { $counts[$key] = 1 }
    }
    $counts
}

function Measure-Mean {
    param([double[]]$Values)
    if ($Values.Count -eq 0) { throw [System.ArgumentException]::new('mean of nothing') }
    $sum = 0.0
    foreach ($v in $Values) { $sum += $v }
    $sum / $Values.Count
}

function Get-Setting {
    param([hashtable]$Settings, [string]$Name, $Default = $null)
    if ($Settings.ContainsKey($Name)) { $Settings[$Name] } else { $Default }
}

function ConvertTo-Slug {
    param([string]$Text, [string]$Separator = '-', [int]$MaxLength = 0)
    $slug = ($Text.ToLowerInvariant() -replace '[^a-z0-9]+', $Separator).Trim($Separator)
    if ($MaxLength -gt 0 -and $slug.Length -gt $MaxLength) { $slug = $slug.Substring(0, $MaxLength) }
    return $slug
}

function Get-Initials {
    param([string[]]$Names, [switch]$Upper)
    $out = foreach ($n in $Names) { if ($n) { $n.Substring(0, 1) } }
    if ($Upper) { $out = $out | ForEach-Object { $_.ToUpperInvariant() } }
    $out
}

function Get-Decimal { [decimal]2.5 }

Export-ModuleMember -Function Get-WordCount, Measure-Mean, Get-Setting, ConvertTo-Slug, Get-Initials, Get-Decimal
`
	if err := os.WriteFile(filepath.Join(root, "TextTools.psm1"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "texttools-go")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{
		ID: "TextTools.psm1", Files: []string{"TextTools.psm1"},
		Exports: []analyze.Export{
			{Name: "Get-WordCount", Params: []ts.Param{{Name: "Text", Type: "String"}}, Returns: "any"},
			{Name: "Measure-Mean", Params: []ts.Param{{Name: "Values", Type: "any"}}, Returns: "float"},
			{Name: "Get-Setting", Params: []ts.Param{{Name: "Settings", Type: "any"}, {Name: "Name", Type: "String"}, {Name: "Default", Type: "any"}}, Returns: "any"},
			{Name: "ConvertTo-Slug", Params: []ts.Param{{Name: "Text", Type: "String"}, {Name: "Separator", Type: "String"}, {Name: "MaxLength", Type: "int"}}, Returns: "String"},
			{Name: "Get-Initials", Params: []ts.Param{{Name: "Names", Type: "any"}, {Name: "Upper", Type: "boolean"}}, Returns: "any"},
			{Name: "Get-Decimal", Returns: "float"},
		},
	}
	inputs := filepath.Join(root, "inputs.jsonl")
	if err := os.WriteFile(inputs, []byte(`{"fn":"Get-WordCount","args":["to be or TO be"]}
{"fn":"Measure-Mean","args":[[]]}
{"fn":"Get-Initials","args":[["ann","bob"],true]}
{"fn":"Get-Initials","args":[["ann"],false]}
{"fn":"ConvertTo-Slug","args":["Hello, World",{"$undefined":true},8]}
{"fn":"Get-Setting","args":[{"a":1},"a",0]}
{"fn":"Get-Decimal","args":[]}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs}); err != nil {
		t.Fatalf("record: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(crate, "cases.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	cases := string(raw)

	if c := powerShellCase(t, cases, "Get-WordCount", `["to be or TO be"]`); !strings.Contains(c["raw"].(string), `{"to":2,"be":2,"or":1}`) {
		t.Errorf("ordered dictionary encoded as %v, want the object with to/be/or counts", c)
	}
	if c := powerShellCase(t, cases, "Measure-Mean", `[[]]`); !strings.Contains(c["error"].(string), "System.ArgumentException: mean of nothing") {
		t.Errorf("empty mean recorded %v, want the full exception type", c)
	}
	if c := powerShellCase(t, cases, "Get-Initials", `[["ann","bob"],true]`); !reflect.DeepEqual(c["ok"], []any{"A", "B"}) {
		t.Errorf("two initials recorded %v, want [A B]", c)
	}
	if c := powerShellCase(t, cases, "Get-Initials", `[["ann"],false]`); c["ok"] != "a" {
		t.Errorf("one initial recorded %v, want the scalar a", c)
	}
	if c := powerShellCase(t, cases, "ConvertTo-Slug", `["Hello, World",{"$undefined":true},8]`); c["ok"] != "hello-wo" {
		t.Errorf("undefined separator recorded %v, want the default separator and hello-wo", c)
	}
	if c := powerShellCase(t, cases, "Get-Setting", `[{"a":1},"a",0]`); c["ok"] != float64(1) {
		t.Errorf("JSON object argument recorded %v, want hashtable lookup 1", c)
	}
	if c := powerShellCase(t, cases, "Get-Decimal", `[]`); c["ok"] != float64(2.5) {
		t.Errorf("decimal answer recorded %v, want the JSON number 2.5", c)
	}

}

// Keep the remaining assertions in a separate function so the fixture above stays readable.
func TestPowerShellRecordErrorAndEnableCases(t *testing.T) {
	requirePowerShell(t)
	root := t.TempDir()
	source := `function Add([int]$A, [int]$B) { $A + $B }

Export-ModuleMember -Function Add
`
	unitFile := filepath.Join(root, "Tools.psm1")
	if err := os.WriteFile(unitFile, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "tools-go")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "Tools.psm1", Files: []string{"Tools.psm1"}, Exports: []analyze.Export{
		{Name: "Add", Params: []ts.Param{{Name: "A", Type: "int"}, {Name: "B", Type: "int"}}, Returns: "int"},
	}}
	inputs := filepath.Join(root, "inputs.jsonl")
	if err := os.WriteFile(inputs, []byte("{\"fn\":\"Add\",\"args\":[2,3]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	record := func() error {
		_, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
		return err
	}
	if err := record(); err != nil {
		t.Fatalf("record: %v", err)
	}
	casesPath := filepath.Join(crate, "cases.jsonl")
	before, err := os.ReadFile(casesPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(before), `"ok":5`) {
		t.Fatalf("Add(2,3) was not recorded:\n%s", before)
	}

	// Enabling a module defines wrappers before Export-ModuleMember; recording again must still
	// see the original definitions, not the port wrappers.
	for _, name := range []string{"port.ps1", "portctl"} {
		if err := os.WriteFile(filepath.Join(crate, name), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := switched.Enable(switched.Options{CrateDir: crate, Unit: "Tools.psm1", Exports: []string{"Add"}}); err != nil {
		t.Fatalf("enable module: %v", err)
	}
	enabled, err := os.ReadFile(unitFile)
	if err != nil {
		t.Fatal(err)
	}
	block := strings.Index(string(enabled), "# >>> golang-anything:")
	export := strings.Index(string(enabled), "Export-ModuleMember")
	if block < 0 || export < 0 || block > export {
		t.Fatalf("enable put the wrapper after Export-ModuleMember:\n%s", enabled)
	}
	if err := record(); err != nil {
		t.Fatalf("record while enabled: %v", err)
	}
	after, err := os.ReadFile(casesPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("an enabled unit recorded the wrapper instead of the original:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if _, _, err := switched.Disable(crate, "Tools.psm1", ""); err != nil {
		t.Fatalf("disable: %v", err)
	}
	restored, err := os.ReadFile(unitFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != source {
		t.Fatalf("disable changed the module:\n%s", restored)
	}
}

// TestPowerShellMissingCommandFailsWithoutLosingCases separates a helper the recording never loaded
// (a harness gap, fatal) from a CommandNotFoundException the unit throws itself (behavior, recorded).
// The previous cases.jsonl survives the failed run.
func TestPowerShellMissingCommandFailsWithoutLosingCases(t *testing.T) {
	requirePowerShell(t)
	root := t.TempDir()
	unitFile := filepath.Join(root, "Tools.psm1")
	alone := "function Get-Base([int]$Value) {\n    $Value + 10\n}\n\n" +
		"function Get-Total([int]$Value) {\n    (Get-Base -Value $Value) + 5\n}\n\n" +
		"Export-ModuleMember -Function Get-Total\n"
	if err := os.WriteFile(unitFile, []byte(alone), 0o644); err != nil {
		t.Fatal(err)
	}
	crate := filepath.Join(root, "tools-go")
	if err := os.MkdirAll(crate, 0o755); err != nil {
		t.Fatal(err)
	}
	unit := analyze.Unit{ID: "Tools.psm1", Files: []string{"Tools.psm1"}, Exports: []analyze.Export{
		{Name: "Get-Total", Params: []ts.Param{{Name: "Value", Type: "int"}}, Returns: "int"},
	}}
	inputs := filepath.Join(root, "inputs.jsonl")
	if err := os.WriteFile(inputs, []byte("{\"fn\":\"Get-Total\",\"args\":[3]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	record := func() error {
		_, err := Run(Options{CrateDir: crate, Unit: unit, Inputs: inputs})
		return err
	}
	if err := record(); err != nil {
		t.Fatalf("record: %v", err)
	}
	casesPath := filepath.Join(crate, "cases.jsonl")
	before, err := os.ReadFile(casesPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(before), `"args":[3],"ok":18`) {
		t.Fatalf("Get-Total(3) was not recorded:\n%s", before)
	}

	unloaded := "function Get-Total([int]$Value) {\n    (Get-Base -Value $Value) + 5\n}\n\n" +
		"Export-ModuleMember -Function Get-Total\n"
	if err := os.WriteFile(unitFile, []byte(unloaded), 0o644); err != nil {
		t.Fatal(err)
	}
	oldStderr := os.Stderr
	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatal(pipeErr)
	}
	os.Stderr = w
	err = record()
	w.Close()
	os.Stderr = oldStderr
	reported, _ := io.ReadAll(r)
	message := string(reported)
	if err != nil {
		message += "\n" + err.Error()
	}
	if err == nil || !strings.Contains(message, "the unit called `Get-Base`, which the recording did not load") {
		t.Fatalf("missing helper was not reported with its function name: %s", message)
	}
	after, err := os.ReadFile(casesPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("a failed recording replaced the previous cases:\n%s", after)
	}

	thrown := "function Get-Total([int]$Value) {\n    throw [System.Management.Automation.CommandNotFoundException]::new('Get-Base')\n}\n\n" +
		"Export-ModuleMember -Function Get-Total\n"
	if err := os.WriteFile(unitFile, []byte(thrown), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := record(); err != nil {
		t.Fatalf("record a thrown CommandNotFoundException: %v", err)
	}
	after, err = os.ReadFile(casesPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), `"error":"System.Management.Automation.CommandNotFoundException: Get-Base"`) {
		t.Fatalf("thrown exception was not recorded as behavior:\n%s", after)
	}
}
