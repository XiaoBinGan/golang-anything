package analyze

// Action is the recommended next step for an analysis unit.
type Action string

const (
	ActionRecord Action = "record"
	ActionReview Action = "review"
	ActionDefer  Action = "defer"
)

// Check is one ordering/risk check from rust-anything's analyze/order.rs.
type Check string

const (
	CheckParse          Check = "parse"
	CheckNameCollision  Check = "name-collision"
	CheckBlocked        Check = "blocked"
	CheckKeep           Check = "keep"
	CheckUnresolved     Check = "unresolved"
	CheckOutsideScope   Check = "outside-scope"
	CheckWorkspace      Check = "workspace"
	CheckUnknownPackage Check = "unknown-package"
	CheckCycle          Check = "cycle"
	CheckState          Check = "state"
	CheckClockOrRandom  Check = "clock-or-random"
	CheckConcurrency    Check = "concurrency"
	CheckMutation       Check = "mutation"
	CheckStdout         Check = "stdout"
	CheckCaution        Check = "caution"
)

// Evidence points at the nearest unit that triggered a check.
type Evidence struct {
	Kind   Check  `json:"kind"`
	Unit   string `json:"unit"`
	At     string `json:"at,omitempty"`
	AlsoAt string `json:"also_at,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Plan is the ordered runtime plan for one unit.
type Plan struct {
	Action              Action     `json:"action"`
	RuntimeWave         int        `json:"runtime_wave"`
	RuntimeDependencies []string   `json:"runtime_dependencies"`
	Checks              []Evidence `json:"checks"`
}
