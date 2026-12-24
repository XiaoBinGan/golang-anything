// Package setup registers golang-anything with the coding agents on this machine. It writes the
// MCP server entry into each agent's own configuration and, where the agent reads skills,
// installs the workflow skill embedded in the binary. Existing settings are kept: only the
// golang-anything entries and skill files are added, replaced, or removed.
package setup

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/mcp"
)

// Name is the MCP server and skill name used in every agent.
const Name = "golang-anything"

// Agent is one coding agent setup knows how to configure.
type Agent string

const (
	Claude   Agent = "claude"
	Codex    Agent = "codex"
	Cursor   Agent = "cursor"
	Gemini   Agent = "gemini"
	OpenCode Agent = "opencode"
)

// AllAgents is the order setup considers agents in.
var AllAgents = []Agent{Claude, Codex, Cursor, Gemini, OpenCode}

// ErrNoAgents is returned when setup is asked to detect agents and finds none.
var ErrNoAgents = errors.New("no coding agent found (looked for ~/.claude, ~/.codex, ~/.cursor, ~/.gemini, ~/.config/opencode and their commands); name one with --agent claude|codex|cursor|gemini|opencode")

// ParseAgent parses one agent name accepted on the command line.
func ParseAgent(name string) (Agent, bool) {
	for _, agent := range AllAgents {
		if string(agent) == strings.ToLower(strings.TrimSpace(name)) {
			return agent, true
		}
	}
	return "", false
}

// DisplayName is the name printed in reports.
func (a Agent) DisplayName() string {
	switch a {
	case Claude:
		return "Claude Code"
	case Codex:
		return "Codex"
	case Cursor:
		return "Cursor"
	case Gemini:
		return "Gemini CLI"
	case OpenCode:
		return "OpenCode"
	default:
		return string(a)
	}
}

func (a Agent) markers() (dir, command string) {
	switch a {
	case Claude:
		return ".claude", "claude"
	case Codex:
		return ".codex", "codex"
	case Cursor:
		return ".cursor", "cursor"
	case Gemini:
		return ".gemini", "gemini"
	case OpenCode:
		return ".config/opencode", "opencode"
	default:
		return "", ""
	}
}

// ConfigPath is the settings file that holds the agent's MCP servers.
func (a Agent) ConfigPath(home string) string {
	switch a {
	case Claude:
		return filepath.Join(home, ".claude.json")
	case Codex:
		return filepath.Join(home, ".codex", "config.toml")
	case Cursor:
		return filepath.Join(home, ".cursor", "mcp.json")
	case Gemini:
		return filepath.Join(home, ".gemini", "settings.json")
	case OpenCode:
		return filepath.Join(home, ".config", "opencode", "opencode.json")
	default:
		return ""
	}
}

// SkillDir is where the workflow skill goes, for agents that read skills. Gemini has no skill
// directory.
func (a Agent) SkillDir(home string) (string, bool) {
	switch a {
	case Claude:
		return filepath.Join(home, ".claude", "skills", Name), true
	case Codex:
		return filepath.Join(home, ".codex", "skills", Name), true
	case Cursor:
		return filepath.Join(home, ".cursor", "skills", Name), true
	case OpenCode:
		return filepath.Join(home, ".config", "opencode", "skills", Name), true
	default:
		return "", false
	}
}

// Present reports whether the agent looks installed: its home folder exists, or its command is
// on PATH. The same PATH lookup as process spawning keeps detection and execution in agreement.
func (a Agent) Present(home string) bool {
	dir, command := a.markers()
	if dir == "" {
		return false
	}
	if info, err := os.Stat(filepath.Join(home, dir)); err == nil && info.IsDir() {
		return true
	}
	_, err := exec.LookPath(command)
	return err == nil
}

// DetectAgents returns the agents that look installed, in AllAgents order.
func DetectAgents(home string) []Agent {
	out := make([]Agent, 0, len(AllAgents))
	for _, agent := range AllAgents {
		if agent.Present(home) {
			out = append(out, agent)
		}
	}
	return out
}

// Options controls one setup or removal run.
type Options struct {
	Home string
	// Agents to change; empty means every agent found on the machine.
	Agents []Agent
	// Command is the executable agents run. The current executable is used when empty.
	Command string
	Remove  bool
	DryRun  bool
	// Backup saves <file>.golang-anything.bak before changing an existing settings file.
	Backup bool
}

// Change is one file setup changed, or would have changed. Action is added, updated, unchanged,
// removed, or absent.
type Change struct {
	Agent  Agent  `json:"agent"`
	File   string `json:"file"`
	Action string `json:"action"`
	Backup string `json:"backup,omitempty"`
}

// Failure is one agent file setup could not change, and why. Other agents are still set up.
type Failure struct {
	Agent Agent  `json:"agent"`
	File  string `json:"file"`
	Error string `json:"error"`
}

// Report is the result of a setup run.
type Report struct {
	Command string    `json:"command"`
	Args    []string  `json:"args"`
	Agents  []Agent   `json:"agents"`
	Changes []Change  `json:"changes"`
	Failed  []Failure `json:"failed,omitempty"`
	Remove  bool      `json:"remove"`
	DryRun  bool      `json:"dry_run"`
}

type launcher struct {
	command string
	args    []string
}

func failureFor(agent Agent, file string, err error) Failure {
	return Failure{Agent: agent, File: file, Error: err.Error()}
}

// Run sets up or removes golang-anything for the requested agents.
func Run(opts Options) (Report, error) {
	home := opts.Home
	if home == "" {
		var err error
		home, err = Home()
		if err != nil {
			return Report{}, err
		}
	}
	agents := dedupeAgents(opts.Agents)
	if len(agents) == 0 {
		agents = DetectAgents(home)
	}
	if len(agents) == 0 {
		return Report{}, ErrNoAgents
	}
	command := opts.Command
	if command == "" {
		var err error
		command, err = os.Executable()
		if err != nil {
			return Report{}, err
		}
	}
	// Keep an upgrade-stable link on PATH when it runs this executable, and turn an npx cache
	// path into an npx launch.
	run := launcherFor(commandPath(command))
	report := Report{
		Command: run.command,
		Args:    append([]string(nil), run.args...),
		Agents:  append([]Agent(nil), agents...),
		Changes: []Change{},
		Failed:  []Failure{},
		Remove:  opts.Remove,
		DryRun:  opts.DryRun,
	}
	skillFiles := mcp.SkillFiles()
	for _, agent := range agents {
		configPath := agent.ConfigPath(home)
		change, err := setupConfig(agent, configPath, run, opts)
		if err != nil {
			report.Failed = append(report.Failed, failureFor(agent, configPath, err))
		} else {
			report.Changes = append(report.Changes, change)
		}
		if dir, ok := agent.SkillDir(home); ok {
			change, err := setupSkill(agent, dir, opts, skillFiles)
			if err != nil {
				report.Failed = append(report.Failed, failureFor(agent, dir, err))
			} else {
				report.Changes = append(report.Changes, change)
			}
		}
	}
	return report, nil
}

func dedupeAgents(agents []Agent) []Agent {
	seen := make(map[Agent]bool, len(agents))
	out := make([]Agent, 0, len(agents))
	for _, agent := range agents {
		if !seen[agent] {
			seen[agent] = true
			out = append(out, agent)
		}
	}
	return out
}

func setupConfig(agent Agent, path string, run launcher, opts Options) (Change, error) {
	switch agent {
	case Codex:
		return setupCodex(path, run, opts)
	case OpenCode:
		return setupOpenCode(agent, path, run, opts)
	case Claude, Cursor, Gemini:
		return setupJSON(agent, path, run, opts, agent == Claude)
	default:
		return Change{}, fmt.Errorf("unknown agent %q", agent)
	}
}

func setupSkill(agent Agent, dir string, opts Options, files []mcp.SkillFile) (Change, error) {
	present := make([]bool, len(files))
	match := make([]bool, len(files))
	anyPresent := false
	allMatch := true
	for i, file := range files {
		raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file.Name)))
		if err == nil {
			present[i] = true
			anyPresent = true
			match[i] = string(raw) == file.Text
		} else if !os.IsNotExist(err) {
			return Change{}, fmt.Errorf("reading %s: %w", filepath.Join(dir, filepath.FromSlash(file.Name)), err)
		}
		if !present[i] || !match[i] {
			allMatch = false
		}
	}
	action := ""
	if opts.Remove {
		if anyPresent {
			action = "removed"
		} else {
			action = "absent"
		}
	} else if !anyPresent {
		action = "added"
	} else if allMatch {
		action = "unchanged"
	} else {
		action = "updated"
	}
	if !opts.DryRun {
		for _, file := range files {
			path := filepath.Join(dir, filepath.FromSlash(file.Name))
			switch action {
			case "added", "updated":
				if err := writeFileAtomically(path, []byte(file.Text)); err != nil {
					return Change{}, err
				}
			case "removed":
				if _, err := os.Lstat(path); err == nil {
					if err := os.Remove(path); err != nil {
						return Change{}, fmt.Errorf("removing %s: %w", path, err)
					}
				}
			}
		}
		if action == "removed" {
			_ = os.Remove(filepath.Join(dir, "languages"))
			_ = os.Remove(dir)
		}
	}
	return Change{Agent: agent, File: filepath.Join(dir, "SKILL.md"), Action: action}, nil
}

// Text renders a report for people, with one row per changed file and a separate failure section.
func Text(r Report) string {
	var out strings.Builder
	verb, prep := "Set up", "for"
	switch {
	case r.Remove && r.DryRun:
		verb, prep = "Would remove", "from"
	case r.Remove:
		verb, prep = "Removed", "from"
	case r.DryRun:
		verb, prep = "Would set up", "for"
	}
	failedAgent := func(agent Agent) bool {
		for _, failure := range r.Failed {
			if failure.Agent == agent {
				return true
			}
		}
		return false
	}
	names := make([]string, 0, len(r.Agents))
	for _, agent := range r.Agents {
		if !failedAgent(agent) {
			names = append(names, agent.DisplayName())
		}
	}
	done := make([]Change, 0, len(r.Changes))
	actions := make([]string, 0, len(r.Changes))
	allActions := make([]string, len(r.Changes))
	for i, change := range r.Changes {
		action := change.Action
		if r.DryRun {
			switch action {
			case "added":
				action = "would add"
			case "updated":
				action = "would update"
			case "removed":
				action = "would remove"
			}
		}
		allActions[i] = action
		if failedAgent(change.Agent) {
			continue
		}
		done = append(done, change)
		actions = append(actions, action)
	}
	already := !r.Remove && len(done) > 0
	notSetup := r.Remove && len(done) > 0
	for _, action := range actions {
		if action != "unchanged" {
			already = false
		}
		if action != "absent" {
			notSetup = false
		}
	}
	if len(names) > 0 {
		switch {
		case already:
			fmt.Fprintf(&out, "golang-anything is already set up for %s\n", strings.Join(names, ", "))
		case notSetup:
			fmt.Fprintf(&out, "golang-anything is not set up for %s\n", strings.Join(names, ", "))
		default:
			fmt.Fprintf(&out, "%s golang-anything %s %s\n", verb, prep, strings.Join(names, ", "))
		}
	}
	width := 0
	for _, agent := range r.Agents {
		if n := len(agent.DisplayName()); n > width {
			width = n
		}
	}
	for _, change := range r.Changes {
		if n := len(change.Agent.DisplayName()); n > width {
			width = n
		}
	}
	actionWidth := 9
	for _, action := range allActions {
		if len(action) > actionWidth {
			actionWidth = len(action)
		}
	}
	for i, change := range done {
		fmt.Fprintf(&out, "  %-*s %-*s %s\n", width, change.Agent.DisplayName(), actionWidth, actions[i], change.File)
		if change.Backup != "" {
			fmt.Fprintf(&out, "  %-*s %-*s %s\n", width, "", actionWidth, "backup", change.Backup)
		}
	}
	if len(r.Failed) > 0 {
		failureVerb := "Could not set up"
		switch {
		case r.Remove && r.DryRun:
			failureVerb = "Would not remove"
		case r.Remove:
			failureVerb = "Could not remove"
		case r.DryRun:
			failureVerb = "Would not set up"
		}
		failedNames := make([]string, 0, len(r.Failed))
		seen := map[Agent]bool{}
		for _, failure := range r.Failed {
			if !seen[failure.Agent] {
				seen[failure.Agent] = true
				failedNames = append(failedNames, failure.Agent.DisplayName())
			}
		}
		if len(names) > 0 {
			out.WriteByte('\n')
		}
		fmt.Fprintf(&out, "%s golang-anything %s %s:\n", failureVerb, prep, strings.Join(failedNames, ", "))
		for _, failure := range r.Failed {
			fmt.Fprintf(&out, "  %-*s %s\n    %s\n", width, failure.Agent.DisplayName(), failure.File, strings.ReplaceAll(failure.Error, "\n", "\n    "))
		}
	}
	wrote := false
	for _, action := range actions {
		if action == "added" || action == "updated" {
			wrote = true
		}
	}
	if !r.DryRun && wrote {
		fmt.Fprintf(&out, "\nThe agents run `%s %s`. Restart them, then ask, for example:\n  \"Profile this repo's slowest workflow with golang-anything and move the hot loop to Go.\"\n", r.Command, strings.Join(r.Args, " "))
	}
	return out.String()
}
