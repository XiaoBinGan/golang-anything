package harness

import (
	"fmt"
	"math"
	"strings"
)

// Machine is the machine a measurement ran on, as saved in a result and
// quoted in its report. It mirrors upstream bench::Machine.
type Machine struct {
	Cores       int      `json:"cores"`
	Load        *float64 `json:"load,omitempty"`
	Busy        bool     `json:"busy"`
	Node        string   `json:"node,omitempty"`
	EnginesNode string   `json:"engines_node,omitempty"`
	NodeMatches *bool    `json:"node_matches,omitempty"`
}

// MachineLines describes the machine and warns when the measurement is noisy
// or the original ran on a Node version the project does not ask for. It is
// the Go form of upstream bench::machine_lines.
func MachineLines(m Machine) []string {
	var parts []string
	if m.Load != nil {
		parts = append(parts, fmt.Sprintf("load %.2f on %d cores", *m.Load, m.Cores))
	} else {
		parts = append(parts, fmt.Sprintf("%d cores, load average unknown", m.Cores))
	}
	if m.Node != "" {
		if m.EnginesNode != "" {
			parts = append(parts, fmt.Sprintf("Node %s (the project's engines.node: %s)", m.Node, m.EnginesNode))
		} else {
			parts = append(parts, fmt.Sprintf("Node %s (the project sets no engines.node)", m.Node))
		}
	}
	lines := []string{fmt.Sprintf("Machine: %s.", strings.Join(parts, "; "))}
	if m.Busy && m.Load != nil {
		threshold := math.Max(float64(m.Cores)/2.0, 1.5)
		lines = append(lines, fmt.Sprintf(
			"Warning: the machine is busy (load %.2f on %d cores): other work shares the CPU, so these timings are noisy and slower than on a quiet machine. Run `bench` again when the load is below %.1f.",
			*m.Load, m.Cores, threshold))
	}
	if m.Node != "" && m.EnginesNode != "" && m.NodeMatches != nil && !*m.NodeMatches {
		lines = append(lines, fmt.Sprintf(
			"Warning: Node %s is not what the project asks for (engines.node: %s): the original is timed on a Node it does not run on. Switch Node and run `bench` again.",
			m.Node, m.EnginesNode))
	}
	return lines
}
