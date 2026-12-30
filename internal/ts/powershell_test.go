package ts

import "testing"

// TestScanPowerShellReadsUntypedParameters covers the shape Pester uses everywhere: `function F ($Expected, $Actual)`. A scanner that only looked for `[type]$name` read **no** parameters, so `record`
// asked the function one zero-argument question and a port could ignore its arguments and still pass the gate. Found by analysing a real repository, not by reading the scanner.
func TestScanPowerShellReadsUntypedParameters(t *testing.T) {
	src := []byte("function Is-Sub ($Expected, $Actual) {\n    return $true\n}\n\nfunction Get-Thing { param([string]$Name, [int]$Limit) return 1 }\n")
	f := ScanPowerShell(src, "x.ps1")
	if len(f.Fns) != 2 {
		t.Fatalf("read %d functions, want 2", len(f.Fns))
	}
	got := f.Fns[0].Params
	if len(got) != 2 || got[0].Name != "Expected" || got[1].Name != "Actual" {
		t.Fatalf("untyped parameters = %+v, want Expected and Actual", got)
	}
	for _, p := range got {
		if p.Type != "any" {
			t.Errorf("%s has type %q, want any", p.Name, p.Type)
		}
	}
	typed := f.Fns[1].Params
	if len(typed) != 2 || typed[0].Type != "String" || typed[1].Type != "int" {
		t.Errorf("typed parameters = %+v, want string and int", typed)
	}
}

// Functions whose inputs cannot cross the bridge (pipeline, a .NET object, a script block) are kept
// in PowerShell with a reason, matching the manifest's js_only list, instead of being recorded as if
// the recorder could call them.
func TestScanPowerShellBlocksNonBridgeableInputs(t *testing.T) {
	src := []byte(`function Get-Lines {
    param([Parameter(ValueFromPipeline)][string]$Line)
    process { $Line.Trim() }
}
function Format-Stamp {
    param([datetime]$At)
    $At.ToString('o')
}
function Invoke-Twice {
    param([scriptblock]$Action)
    & $Action
}
`)
	f := ScanPowerShell(src, "x.psm1")
	want := map[string]string{
		"Get-Lines":    "takes pipeline input `$Line`",
		"Format-Stamp": "takes a .NET object `$At` (`[datetime]`)",
		"Invoke-Twice": "takes a script block `$Action`",
	}
	if len(f.Fns) != len(want) {
		t.Fatalf("read %d functions, want %d", len(f.Fns), len(want))
	}
	for _, fn := range f.Fns {
		if fn.Blocked != want[fn.Name] {
			t.Errorf("%s blocked = %q, want %q", fn.Name, fn.Blocked, want[fn.Name])
		}
	}
}
