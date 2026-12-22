package bench

import (
	"reflect"
	"testing"
)

func floatPtr(v float64) *float64 { return &v }
func boolPtr(v bool) *bool        { return &v }

func TestMachineLinesWithoutNodeOrLoad(t *testing.T) {
	got := MachineLines(Machine{Cores: 4})
	want := []string{"Machine: 4 cores, load average unknown."}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MachineLines = %q, want %q", got, want)
	}
	// A busy flag without a load average has no number to warn about.
	got = MachineLines(Machine{Cores: 4, Busy: true})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("busy without load = %q, want %q", got, want)
	}
}

func TestMachineLinesNameNodeVersionAndEngineRange(t *testing.T) {
	got := MachineLines(Machine{Cores: 8, Node: "v22.0.0", EnginesNode: ">=20"})
	want := []string{"Machine: 8 cores, load average unknown; Node v22.0.0 (the project's engines.node: >=20)."}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MachineLines = %q, want %q", got, want)
	}
	got = MachineLines(Machine{Cores: 8, Node: "v22.0.0"})
	want = []string{"Machine: 8 cores, load average unknown; Node v22.0.0 (the project sets no engines.node)."}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MachineLines no range = %q, want %q", got, want)
	}
}

func TestMachineLinesWarnBusyAndMismatchedNode(t *testing.T) {
	got := MachineLines(Machine{
		Cores: 8, Load: floatPtr(5.25), Busy: true,
		Node: "v22.0.0", EnginesNode: ">=20", NodeMatches: boolPtr(false),
	})
	want := []string{
		"Machine: load 5.25 on 8 cores; Node v22.0.0 (the project's engines.node: >=20).",
		"Warning: the machine is busy (load 5.25 on 8 cores): other work shares the CPU, so these timings are noisy and slower than on a quiet machine. Run `bench` again when the load is below 4.0.",
		"Warning: Node v22.0.0 is not what the project asks for (engines.node: >=20): the original is timed on a Node it does not run on. Switch Node and run `bench` again.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MachineLines =\n%q\nwant\n%q", got, want)
	}
	// A matching or unknown Node does not warn.
	for _, matches := range []*bool{boolPtr(true), nil} {
		got = MachineLines(Machine{Cores: 2, Busy: true, Load: floatPtr(3), Node: "v22.0.0", EnginesNode: ">=20", NodeMatches: matches})
		if len(got) != 2 || got[1] != "Warning: the machine is busy (load 3.00 on 2 cores): other work shares the CPU, so these timings are noisy and slower than on a quiet machine. Run `bench` again when the load is below 1.5." {
			t.Fatalf("matches=%v lines = %q", matches, got)
		}
	}
}
