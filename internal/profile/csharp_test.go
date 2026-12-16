package profile

import (
	"strings"
	"testing"
)

func TestIsDotnetWorkloadAndFrameParsing(t *testing.T) {
	if !isDotnetWorkload([]string{"dotnet", "out/app.dll"}) {
		t.Error("dotnet out/app.dll not recognised")
	}
	if !isDotnetWorkload([]string{"/usr/local/share/dotnet/dotnet", "app.dll"}) {
		t.Error("full dotnet path not recognised")
	}
	if isDotnetWorkload([]string{"dotnet"}) || isDotnetWorkload([]string{"node", "app.js"}) {
		t.Error("a bare dotnet or node command should not be a dotnet workload")
	}
	if isDotnetWorkload([]string{"dotnet", "run", "-c", "Release"}) || isDotnetWorkload([]string{"dotnet", "--info"}) {
		t.Error("dotnet run and dotnet --info are not compiled-assembly workloads")
	}
	if !isDotnetCommand([]string{"dotnet", "run"}) || isDotnetCommand([]string{"node", "app.js"}) {
		t.Error("isDotnetCommand should accept all dotnet commands and reject node")
	}
	class, method, ok := parseDotnetFrame("Work!Math2.Hot(int32)")
	if !ok || class != "Math2" || method != "Hot" {
		t.Errorf("parseDotnetFrame = %q %q %v", class, method, ok)
	}
	if _, _, ok := parseDotnetFrame("CPU_TIME"); ok {
		t.Error("a synthetic frame should not parse as a managed frame")
	}
}

func TestSummariseDotnetTraceAttributesCPUTimeToParent(t *testing.T) {
	raw := `{"shared":{"frames":[
	  {"name":"Process64 dotnet (1)"},{"name":"Threads"},{"name":"Thread (1)"},
	  {"name":"CPU_TIME"},{"name":"Work!M.Hot(int32)"},{"name":"Work!M.Main()"}
	]},"profiles":[{"type":"evented","events":[
	  {"type":"O","at":0,"frame":1},{"type":"O","at":0,"frame":2},
	  {"type":"O","at":1,"frame":5},{"type":"O","at":1,"frame":4},
	  {"type":"O","at":1,"frame":3},{"type":"C","at":11,"frame":3},
	  {"type":"C","at":11,"frame":4},{"type":"C","at":11,"frame":5},
	  {"type":"C","at":11,"frame":2},{"type":"C","at":11,"frame":1}
	]}]}`
	hot, samples, err := summariseDotnetTrace([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if samples != 1 || len(hot) != 1 {
		t.Fatalf("hot=%+v samples=%d, want one hot frame", hot, samples)
	}
	if hot[0].Function != "Hot" || hot[0].File != "M.cs" || hot[0].Share != 100 {
		t.Errorf("hot[0] = %+v", hot[0])
	}
	if !strings.Contains(hot[0].File, ".cs") {
		t.Errorf("file = %q", hot[0].File)
	}
}
