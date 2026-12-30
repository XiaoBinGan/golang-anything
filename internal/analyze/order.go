package analyze

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

// orderWitness is the nearest unit that reported a check. The source is the index of
// the condensed dependency component, not the original unit index: a dependency cycle
// is ported as one group, as upstream's merge_cycles does.
type orderWitness struct {
	distance int
	source   int
}

type orderStep struct {
	deps      []int
	wave      int
	checks    map[Check]orderWitness
	local     map[Check]string
	collision *orderCollision
}

type orderCollision struct {
	detail string
	at     string
	alsoAt string
}

// Plans computes the runtime plan for every unit, in the same order as r.Units. A
// runtime plan follows InternalDeps, condenses dependency cycles, propagates each
// check to its nearest dependent and turns the resulting checks into an action.
// RuntimeDependencies names the direct dependency groups, sorted by unit id.
//
// The computation is read-only: it does not mutate r or append notes.
func Plans(r *Report) []Plan {
	if r == nil || len(r.Units) == 0 {
		return []Plan{}
	}
	units := r.Units
	deps := orderDependencies(units)
	components := orderComponents(deps)
	compOf := make([]int, len(units))
	for c, members := range components {
		for _, i := range members {
			compOf[i] = c
		}
	}
	keepers := make([]int, len(components))
	for c, members := range components {
		sort.SliceStable(members, func(a, b int) bool {
			ida, idb := units[members[a]].ID, units[members[b]].ID
			if ida != idb {
				return ida < idb
			}
			return members[a] < members[b]
		})
		keepers[c] = members[0]
	}

	groupDeps := make([]map[int]bool, len(components))
	for c := range components {
		groupDeps[c] = map[int]bool{}
	}
	for i, ds := range deps {
		for _, j := range ds {
			if compOf[i] != compOf[j] {
				groupDeps[compOf[i]][compOf[j]] = true
			}
		}
	}

	steps := make([]orderStep, len(components))
	for c, members := range components {
		ds := make([]int, 0, len(groupDeps[c]))
		for d := range groupDeps[c] {
			ds = append(ds, d)
		}
		sort.Slice(ds, func(a, b int) bool {
			ida, idb := units[keepers[ds[a]]].ID, units[keepers[ds[b]]].ID
			if ida != idb {
				return ida < idb
			}
			return ds[a] < ds[b]
		})
		local := map[Check]string{}
		for _, i := range members {
			for kind, at := range orderUnitChecks(units[i]) {
				old, seen := local[kind]
				if !seen || (old == "" && at != "") {
					local[kind] = at
				}
			}
		}
		if len(members) > 1 {
			local[CheckCycle] = ""
		}
		var collision *orderCollision
		if found := orderNameCollision(r, members); found != nil {
			collision = found
			local[CheckNameCollision] = found.at
		}
		checks := map[Check]orderWitness{}
		for kind := range local {
			checks[kind] = orderWitness{distance: 0, source: c}
		}
		steps[c] = orderStep{deps: ds, checks: checks, local: local, collision: collision}
	}

	visited := make([]bool, len(steps))
	var visit func(c int)
	visit = func(c int) {
		if visited[c] {
			return
		}
		visited[c] = true
		for _, d := range steps[c].deps {
			visit(d)
			if next := steps[d].wave + 1; next > steps[c].wave {
				steps[c].wave = next
			}
			for kind, witness := range steps[d].checks {
				candidate := orderWitness{distance: witness.distance + 1, source: witness.source}
				current, seen := steps[c].checks[kind]
				if !seen || orderWitnessBefore(candidate, current, units, keepers) {
					steps[c].checks[kind] = candidate
				}
			}
		}
	}
	for c := range steps {
		visit(c)
	}

	plans := make([]Plan, len(units))
	for i := range units {
		step := &steps[compOf[i]]
		dependencies := make([]string, 0, len(step.deps))
		for _, d := range step.deps {
			dependencies = append(dependencies, units[keepers[d]].ID)
		}
		sort.Strings(dependencies)
		evidence := make([]Evidence, 0, len(step.checks))
		for _, kind := range orderSortedChecks(step.checks) {
			witness := step.checks[kind]
			source := &steps[witness.source]
			item := Evidence{
				Kind: kind,
				Unit: units[keepers[witness.source]].ID,
				At:   source.local[kind],
			}
			if kind == CheckNameCollision && source.collision != nil {
				item.Detail = source.collision.detail
				item.AlsoAt = source.collision.alsoAt
			}
			evidence = append(evidence, item)
		}
		plans[i] = Plan{
			Action:              orderAction(step.checks),
			RuntimeWave:         step.wave,
			RuntimeDependencies: dependencies,
			Checks:              evidence,
		}
	}
	return plans
}

// PlanFor returns the runtime plan for one unit id.
func PlanFor(r *Report, id string) (Plan, bool) {
	if r == nil {
		return Plan{}, false
	}
	for i, unit := range r.Units {
		if unit.ID == id {
			return Plans(r)[i], true
		}
	}
	return Plan{}, false
}

var orderCheckList = []Check{
	CheckParse,
	CheckNameCollision,
	CheckBlocked,
	CheckKeep,
	CheckUnresolved,
	CheckOutsideScope,
	CheckWorkspace,
	CheckUnknownPackage,
	CheckCycle,
	CheckState,
	CheckClockOrRandom,
	CheckConcurrency,
	CheckMutation,
	CheckStdout,
	CheckCaution,
}

var orderCheckRank = sync.OnceValue(func() map[Check]int {
	rank := make(map[Check]int, len(orderCheckList))
	for i, check := range orderCheckList {
		rank[check] = i
	}
	return rank
})

func orderSortedChecks(checks map[Check]orderWitness) []Check {
	out := make([]Check, 0, len(checks))
	for kind := range checks {
		out = append(out, kind)
	}
	sort.Slice(out, func(i, j int) bool {
		ri, iok := orderCheckRank()[out[i]]
		rj, jok := orderCheckRank()[out[j]]
		if !iok {
			ri = len(orderCheckList)
		}
		if !jok {
			rj = len(orderCheckList)
		}
		if ri != rj {
			return ri < rj
		}
		return out[i] < out[j]
	})
	return out
}

func orderAction(checks map[Check]orderWitness) Action {
	if len(checks) == 0 {
		return ActionRecord
	}
	for kind := range checks {
		switch kind {
		case CheckParse, CheckNameCollision, CheckBlocked, CheckKeep:
			return ActionDefer
		}
	}
	return ActionReview
}

func orderWitnessBefore(candidate, current orderWitness, units []Unit, keepers []int) bool {
	if candidate.distance != current.distance {
		return candidate.distance < current.distance
	}
	a, b := units[keepers[candidate.source]].ID, units[keepers[current.source]].ID
	if a != b {
		return a < b
	}
	return keepers[candidate.source] < keepers[current.source]
}

// orderDependencies turns InternalDeps into known, unique unit indices outside the
// unit itself. Self edges are not runtime dependencies.
func orderDependencies(units []Unit) [][]int {
	byID := make(map[string]int, len(units))
	for i, unit := range units {
		if _, exists := byID[unit.ID]; !exists {
			byID[unit.ID] = i
		}
	}
	deps := make([][]int, len(units))
	for i, unit := range units {
		seen := map[int]bool{}
		for _, id := range unit.InternalDeps {
			j, ok := byID[id]
			if !ok || j == i || seen[j] {
				continue
			}
			seen[j] = true
			deps[i] = append(deps[i], j)
		}
		sort.Slice(deps[i], func(a, b int) bool {
			ida, idb := units[deps[i][a]].ID, units[deps[i][b]].ID
			if ida != idb {
				return ida < idb
			}
			return deps[i][a] < deps[i][b]
		})
	}
	return deps
}

// orderComponents returns the strongly connected components of the dependency
// graph. Kahn's algorithm leaves cycle members with unresolved dependencies; Tarjan
// also gives the grouping a runtime cycle needs.
func orderComponents(deps [][]int) [][]int {
	n := len(deps)
	index := make([]int, n)
	low := make([]int, n)
	onStack := make([]bool, n)
	for i := range index {
		index[i] = -1
	}
	var stack []int
	var components [][]int
	next := 0
	var visit func(v int)
	visit = func(v int) {
		index[v] = next
		low[v] = next
		next++
		stack = append(stack, v)
		onStack[v] = true
		for _, w := range deps[v] {
			if index[w] == -1 {
				visit(w)
				if low[w] < low[v] {
					low[v] = low[w]
				}
			} else if onStack[w] && index[w] < low[v] {
				low[v] = index[w]
			}
		}
		if low[v] != index[v] {
			return
		}
		var members []int
		for {
			w := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[w] = false
			members = append(members, w)
			if w == v {
				break
			}
		}
		components = append(components, members)
	}
	for v := 0; v < n; v++ {
		if index[v] == -1 {
			visit(v)
		}
	}
	return components
}

func orderUnitChecks(unit Unit) map[Check]string {
	checks := map[Check]string{}
	if unit.ParseErrors {
		at := ""
		if len(unit.Files) == 1 {
			at = unit.Files[0]
		}
		checks[CheckParse] = at
	}
	switch unit.Status {
	case "blocked":
		checks[CheckBlocked] = ""
	case "keep":
		checks[CheckKeep] = ""
	case "caution":
		if !unit.ParseErrors {
			checks[CheckCaution] = ""
		}
	}
	for _, risk := range unit.Risks {
		kind, ok := orderRiskCheck(risk.Kind)
		if !ok {
			continue
		}
		if _, exists := checks[kind]; exists {
			continue
		}
		checks[kind] = orderRiskAt(risk.Lines)
	}
	return checks
}

func orderRiskCheck(kind string) (Check, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "state", "app state", "shared state", "app-state", "shared-state",
		"global and app state", "state outside the arguments",
		"state outside the arguments (globals, environment)":
		return CheckState, true
	case "clock-or-random", "clock-and-random", "clock and random numbers":
		return CheckClockOrRandom, true
	case "concurrency":
		return CheckConcurrency, true
	}
	return "", false
}

var orderRiskLocation = lazyRE(`^(.+?:\d+)(?:\s|$)`)

func orderRiskAt(lines []string) string {
	for _, line := range lines {
		if match := orderRiskLocation().FindStringSubmatch(strings.TrimSpace(line)); match != nil {
			return match[1]
		}
	}
	return ""
}

func orderNameCollision(r *Report, members []int) *orderCollision {
	type named struct {
		name string
		at   string
	}
	var names []named
	for _, i := range members {
		unit := r.Units[i]
		file := ""
		if len(unit.Files) == 1 {
			file = unit.Files[0]
		}
		for _, export := range unit.Exports {
			if export.Name == "" {
				continue
			}
			at := ""
			if file != "" && export.Line > 0 {
				at = fmt.Sprintf("%s:%d", file, export.Line)
			}
			names = append(names, named{name: export.Name, at: at})
		}
	}
	sort.SliceStable(names, func(i, j int) bool {
		if names[i].name != names[j].name {
			return names[i].name < names[j].name
		}
		return names[i].at < names[j].at
	})
	ts := orderIsTypeScript(r.Language)
	for i := 1; i < len(names); i++ {
		if names[i-1].name != names[i].name {
			continue
		}
		if ts && names[i].name == "default" {
			continue
		}
		return &orderCollision{
			detail: fmt.Sprintf("`%s` is defined twice.", names[i].name),
			at:     names[i-1].at,
			alsoAt: names[i].at,
		}
	}
	return nil
}

func orderIsTypeScript(language string) bool {
	language = strings.ToLower(language)
	return strings.Contains(language, "typescript") ||
		strings.Contains(language, "javascript") ||
		strings.Contains(language, "tsx") ||
		strings.Contains(language, "jsx")
}
