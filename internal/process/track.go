package process

import "sync"

// runningGroups holds process groups started by capture and not yet released. MCP uses
// KillRunningProcessGroups when a tools/call is cancelled, as upstream's cancellation kills
// the groups a call started. The map is package-wide because callers of RunOutput do not
// carry an MCP call context through the core process API.
var runningGroups sync.Map

func trackProcessGroup(pid int) func() {
	if pid <= 0 {
		return func() {}
	}
	runningGroups.Store(pid, struct{}{})
	return func() { runningGroups.Delete(pid) }
}

// KillRunningProcessGroups stops every process group currently running through
// RunOutput, RunOutputWithInput, RunOutputWithCap or their forwarding variants. A cancelled
// MCP tool call uses it to stop the original and any descendants it started.
func KillRunningProcessGroups() {
	runningGroups.Range(func(key, _ any) bool {
		if pid, ok := key.(int); ok {
			killProcessGroup(pid)
		}
		return true
	})
}
