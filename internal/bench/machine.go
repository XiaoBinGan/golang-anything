package bench

import "github.com/XiaoBinGan/golang-anything/internal/harness"

// Machine is the machine a measurement ran on, as saved in a result and
// quoted in its report. The shape and its formatting live in internal/harness
// as Machine and MachineLines because the sweep report embeds the same type;
// upstream keeps both in bench, and these aliases keep that API here.
type Machine = harness.Machine

// MachineLines describes the machine and warns when the measurement is noisy
// or the original ran on a Node version the project does not ask for. It is
// the Go form of upstream bench::machine_lines.
func MachineLines(m Machine) []string { return harness.MachineLines(m) }
