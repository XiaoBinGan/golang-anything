package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/androiddevice"
	"github.com/XiaoBinGan/golang-anything/internal/app"
	"github.com/XiaoBinGan/golang-anything/internal/bridge"
	"github.com/XiaoBinGan/golang-anything/internal/delivery"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/effects"
	"github.com/XiaoBinGan/golang-anything/internal/frontdoor"
	"github.com/XiaoBinGan/golang-anything/internal/obligations"
	"github.com/XiaoBinGan/golang-anything/internal/scaffold"
	"github.com/XiaoBinGan/golang-anything/internal/selftest"
	"github.com/XiaoBinGan/golang-anything/internal/shadow"
	"github.com/XiaoBinGan/golang-anything/internal/spec"
	"github.com/XiaoBinGan/golang-anything/internal/toolchain"
)

// stringArray describes an array of strings. The item description is kept short because
// every field already carries its own, more specific description.
func stringArray(description string) map[string]any {
	return arrayOf(description, str(description))
}

// stringArrayMin describes an array of strings with a minimum length.
func stringArrayMin(description string, min int) map[string]any {
	schema := stringArray(description)
	schema["minItems"] = min
	return schema
}

// arrayOf describes an array whose items all follow one schema.
func arrayOf(description string, items map[string]any) map[string]any {
	return map[string]any{"type": "array", "items": items, "description": description}
}

// enum describes a string restricted to one of the listed values.
func enum(description string, values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values, "description": description}
}

// boundedInteger describes a whole number with explicit lower and upper bounds.
func boundedInteger(description string, minimum, maximum int) map[string]any {
	return map[string]any{
		"type": "integer", "minimum": minimum, "maximum": maximum, "description": description,
	}
}

// detailSchema is the delivery selection shared by budgeted tools.
func detailSchema(subject string) map[string]any {
	return map[string]any{
		"type": "string", "enum": []string{"auto", "summary", "complete"},
		"description": "How much of the " + subject + " to give: auto returns the complete result when it fits the delivery budget, otherwise a summary and the id of the retained complete result; summary always summarizes; complete always returns everything",
	}
}

// argString reads a string argument, or an empty string when it is absent.
func argString(args map[string]any, key string) string {
	value, _ := args[key].(string)
	return value
}

// argBool reads a boolean argument with a fallback for an absent value.
func argBool(args map[string]any, key string, fallback bool) bool {
	if value, ok := args[key].(bool); ok {
		return value
	}
	return fallback
}

// argBoolPresent distinguishes an absent boolean from an explicit false.
func argBoolPresent(args map[string]any, key string) (value, present bool) {
	value, present = args[key].(bool)
	return value, present
}

// argStrings reads an array of strings. Schema validation has already rejected other shapes.
func argStrings(args map[string]any, key string) []string {
	raw, _ := args[key].([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// argInt reads an integer argument as JSON numbers arrive (float64).
func argInt(args map[string]any, key string) (int, bool) {
	value, ok := args[key].(float64)
	if !ok {
		return 0, false
	}
	return int(value), true
}

// callRemainingTool handles the whole-app, front-door, obligation and remaining workflow tools.
// The second result says whether this handler owns the name; false lets the CLI-backed dispatch
// answer it.
func callRemainingTool(name string, args map[string]any) (string, bool, error) {
	var (
		text string
		err  error
	)
	switch name {
	case "bridge":
		text, err = bridgeTool(args)
	case "build":
		text, err = buildTool(args)
	case "shadow":
		text, err = shadowTool(args)
	case "selftest":
		text, err = selftestTool(args)
	case "app_record":
		text, err = appRecordTool(args)
	case "app_replay":
		text, err = appReplayTool(args)
	case "app_front_door":
		text, err = appFrontDoorTool(args)
	case "app_wire":
		text, err = appWireTool(args)
	case "obligations_check":
		text, err = obligationsCheckTool(args)
	case "obligations_fallbacks":
		text, err = obligationsFallbacksTool(args)
	case "app_lift":
		text, err = appLiftTool(args)
	case "app_drift":
		text, err = appDriftTool(args)
	case "spec_check":
		text, err = specCheckTool(args)
	default:
		return "", false, nil
	}
	return text, true, err
}

// bridgeTool scaffolds the planned unit and writes the same files as the bridge command.
func bridgeTool(args map[string]any) (string, error) {
	root, unitID := argString(args, "root"), argString(args, "unit")
	plan, err := analyze.Run(root)
	if err != nil {
		return "", err
	}
	var unit analyze.Unit
	found := false
	for _, candidate := range plan.Units {
		if candidate.ID == unitID {
			unit, found = candidate, true
			break
		}
	}
	if !found {
		// Upstream also accepts a source file inside a unit; resolve it to the
		// unit that owns the file so a caller does not have to repeat the id.
		for _, candidate := range plan.Units {
			for _, file := range candidate.Files {
				if file == unitID {
					unit, found = candidate, true
					break
				}
			}
			if found {
				break
			}
		}
	}
	if !found {
		return "", fmt.Errorf("no unit %q in the plan for %s", unitID, root)
	}
	out := argString(args, "out")
	if out == "" {
		out = filepath.Join(root, "go-ports", strings.TrimSuffix(filepath.Base(unitID), filepath.Ext(unitID))+"-go")
	}
	out, err = filepath.Abs(out)
	if err != nil {
		return "", err
	}
	crateName := argString(args, "name")
	if crateName == "" {
		crateName = filepath.Base(out)
	}
	cratePath := "example.com/" + crateName
	files, err := scaffold.Run(scaffold.Options{
		CrateDir: out, Unit: unit, Crate: cratePath,
		Force: argBool(args, "force", false),
	})
	if err != nil {
		return "", err
	}
	// keep names exports that stay in the original: `name` or `name: reason`.
	// The planner already blocks some; an explicit keep removes the rest from
	// the bridge instead of silently generating a stub for them.
	kept := map[string]bool{}
	for _, entry := range argStrings(args, "keep") {
		name, _, _ := strings.Cut(entry, ":")
		if name = strings.TrimSpace(name); name != "" {
			kept[name] = true
		}
	}
	var names []string
	for _, export := range unit.Exports {
		if export.Blocked == "" && !kept[export.Name] {
			names = append(names, export.Name)
		}
	}
	bridgeFiles, err := bridge.Run(bridge.Options{CrateDir: out, Crate: cratePath, Unit: unitID, Exports: names})
	if err != nil {
		return "", err
	}
	all := append(append([]string{}, files...), bridgeFiles...)
	return jsonText(map[string]any{
		"dir": out, "unit": unitID, "crate": cratePath, "exports": names, "files": all,
	})
}

// buildTool builds the host portctl and comparison driver, or the Android libraries.
func buildTool(args map[string]any) (string, error) {
	crate := argString(args, "crate")
	profile := argString(args, "profile")
	if profile == "android" {
		api, _ := argInt(args, "api")
		report, err := androiddevice.BuildAndroid(context.Background(), androiddevice.BuildOptions{
			CrateDir: crate, ABIs: argStrings(args, "abi"), API: api,
			NDK: argString(args, "ndk"), Out: argString(args, "jni_libs"),
		})
		if err != nil {
			return "", fmt.Errorf("build: %w", err)
		}
		return jsonText(report)
	}
	if _, err := os.Stat(filepath.Join(crate, "cmd", "portctl")); err != nil {
		return "", fmt.Errorf("build: %s has no cmd/portctl yet: run the bridge tool once before build", crate)
	}
	artifact, err := filepath.Abs(filepath.Join(crate, "portctl"))
	if err != nil {
		return "", err
	}
	build := exec.Command(toolchain.Go(), "build", "-o", artifact, "./cmd/portctl")
	build.Dir = crate
	if output, err := build.CombinedOutput(); err != nil {
		return "", fmt.Errorf("building the port: %w\n%s", err, strings.TrimSpace(string(output)))
	}
	driver, err := diff.DriverCachePath(crate)
	if err != nil {
		return "", fmt.Errorf("building the comparison driver: %w", err)
	}
	return jsonText(map[string]any{"artifact": artifact, "driver": driver, "built": true})
}

// shadowTool generates the drop-in shadow module for a crate's bridgeable exports.
func shadowTool(args map[string]any) (string, error) {
	crate := argString(args, "crate")
	raw, err := os.ReadFile(filepath.Join(crate, "golang-anything.json"))
	if err != nil {
		return "", err
	}
	var manifest struct {
		Unit    string `json:"unit"`
		Exports []struct {
			Name    string `json:"name"`
			Blocked string `json:"blocked"`
		} `json:"exports"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return "", err
	}
	var names []string
	for _, export := range manifest.Exports {
		if export.Blocked == "" {
			names = append(names, export.Name)
		}
	}
	sample, _ := args["sample"].(float64)
	path, err := shadow.Run(shadow.Options{
		CrateDir: crate, Unit: manifest.Unit, Exports: names, Out: argString(args, "out"),
		Sample: sample, Until: argString(args, "until"), SideEffects: argStrings(args, "side_effects"),
	})
	if err != nil {
		return "", err
	}
	return jsonText(map[string]any{"path": path, "exports": names})
}

// selftestTool runs the built-in evidence checks and summarizes their pass state.
// `only` selects checks by the names the results carry (or a unique prefix);
// `strict` has no extra known-gap rows in the Go suite, so it keeps the same
// verdict. `lang` and `keep` are accepted for upstream schema compatibility.
func selftestTool(args map[string]any) (string, error) {
	results := selftest.Run()
	selected := argStrings(args, "only")
	if len(selected) > 0 {
		filtered := make([]selftest.Result, 0, len(selected))
		matched := map[string]bool{}
		for _, result := range results {
			for _, id := range selected {
				if result.Name == id || (strings.HasPrefix(result.Name, id) && !matched[id]) {
					filtered = append(filtered, result)
					matched[id] = true
					break
				}
			}
		}
		var unknown []string
		for _, id := range selected {
			if !matched[id] {
				unknown = append(unknown, id)
			}
		}
		if len(unknown) > 0 {
			return "", fmt.Errorf("invalid arguments: `only` names unknown selftest check(s): %s", strings.Join(unknown, ", "))
		}
		results = filtered
	}
	passed := true
	for _, result := range results {
		if !result.OK {
			passed = false
		}
	}
	return jsonText(map[string]any{"passed": passed, "results": results})
}

// appRecordTool records a CLI's behaviour with the same backend as `app record`.
func appRecordTool(args map[string]any) (string, error) {
	opts := app.Options{
		Repo: argString(args, "repo"), Inputs: argString(args, "inputs"),
		Name: argString(args, "name"), Normalize: argStrings(args, "normalize"),
		Stderr: argString(args, "stderr"), ErrorBodies: argString(args, "error_bodies"),
	}
	if run := argStrings(args, "run"); len(run) > 0 {
		opts.Command, opts.Args = run[0], append([]string{}, run[1:]...)
	} else if saved, loadErr := app.LoadConfig(opts.Repo); loadErr != nil || saved == nil || len(saved.Run) == 0 {
		if command, ok := recordedRun(opts.Repo); ok {
			opts.Command = command
		}
	}
	// Server args belong to every server start and are saved in the HTTP config,
	// not appended to the command prefix of each CLI case. Only a CLI recording
	// uses `args` as a prefix.
	httpFlags, hasHTTPFlags, err := appRecordHTTPFlags(opts.Repo, args)
	if err != nil {
		return "", err
	}
	if hasHTTPFlags {
		opts.HTTP = httpFlags
	} else {
		opts.Args = append(opts.Args, argStrings(args, "args")...)
		if _, ok := args["fresh"]; ok {
			opts.Fresh = argStrings(args, "fresh")
		}
	}
	if seconds, ok := argInt(args, "timeout"); ok {
		opts.Timeout = time.Duration(seconds) * time.Second
	}
	if _, present := args["float_tolerance"]; present {
		tolerance, err := floatTolerance(args)
		if err != nil {
			return "", err
		}
		opts.FloatTolerance = &tolerance
	}
	opts.FloatFiles = argStrings(args, "float_file")
	opts.Sandbox = argBool(args, "sandbox", false)
	dbReset, hasReset := args["db_reset"].(string)
	dbDump, hasDump := args["db_dump"].(string)
	effectKinds, effectEnv, effectResponses := argStrings(args, "effects"), argStrings(args, "effect_env"), argStrings(args, "effect_response")
	if len(effectKinds)+len(effectEnv)+len(effectResponses) > 0 || hasReset || hasDump {
		var reset, dump *string
		if hasReset {
			reset = &dbReset
		}
		if hasDump {
			dump = &dbDump
		}
		config, err := effects.FromArgsWithResponses(effectKinds, effectEnv, effectResponses, opts.Repo, reset, dump)
		if err != nil {
			return "", err
		}
		opts.Effects = config
	}
	out, err := app.Record(opts)
	if err != nil {
		return "", err
	}
	return jsonText(out)
}

// appRecordHTTPFlags maps app_record's server options onto the same flag shape
// the CLI record command builds. Presence matters: an omitted option keeps the
// saved value, while an explicit 0 or [] clears it in the backend.
func appRecordHTTPFlags(repo string, args map[string]any) (*app.HTTPRecordFlags, bool, error) {
	// http/port/pace/ready-timeout/ready always select or change server mode.
	// args, fresh and traps are shared with CLI recordings: they are server
	// options only when the stored recording is already an HTTP one, or when
	// one of the server-selecting options above is present too.
	present := false
	for _, name := range []string{"http", "port", "pace", "ready_timeout", "ready"} {
		if _, ok := args[name]; ok {
			present = true
			break
		}
	}
	if !present {
		if config, err := app.LoadConfig(repo); err == nil && config != nil && len(bytes.TrimSpace(config.HTTP)) > 0 {
			for _, name := range []string{"args", "fresh", "traps"} {
				if _, ok := args[name]; ok {
					present = true
					break
				}
			}
		}
	}
	if !present {
		return nil, false, nil
	}
	flags := &app.HTTPRecordFlags{}
	if value, ok := args["http"].(bool); ok {
		if value {
			flags.HTTP = true
		} else {
			flags.NoHTTP = true
		}
	}
	if _, ok := args["port"]; ok {
		port, _ := argInt(args, "port")
		if port < 0 || port > 65535 {
			return nil, false, fmt.Errorf("invalid arguments: `port` must be between 0 and 65535")
		}
		flags.Port = &port
	}
	if _, ok := args["args"]; ok {
		flags.Args = argStrings(args, "args")
	}
	if _, ok := args["fresh"]; ok {
		flags.Fresh = argStrings(args, "fresh")
	}
	if _, ok := args["pace"]; ok {
		pace, _ := argInt(args, "pace")
		if pace < 0 {
			return nil, false, fmt.Errorf("invalid arguments: `pace` must not be negative")
		}
		value := uint64(pace)
		flags.PaceMS = &value
	}
	if _, ok := args["ready_timeout"]; ok {
		seconds, _ := argInt(args, "ready_timeout")
		if seconds < 0 {
			return nil, false, fmt.Errorf("invalid arguments: `ready_timeout` must not be negative")
		}
		value := uint64(seconds)
		flags.ReadySecs = &value
	}
	if _, ok := args["ready"]; ok {
		value := argString(args, "ready")
		flags.Ready = &value
	}
	if value, ok := args["traps"].(bool); ok && !value {
		flags.NoTraps = true
	}
	return flags, true, nil
}

// appReplayTool chooses the recorded backend (library, HTTP or CLI) and replays it.
func appReplayTool(args map[string]any) (string, error) {
	repo := argString(args, "repo")
	build := argString(args, "build")
	caseName := argString(args, "case")
	var timeout time.Duration
	if seconds, ok := argInt(args, "timeout"); ok {
		timeout = time.Duration(seconds) * time.Second
	}
	if state, err := frontdoor.LoadState(repo); err == nil && state.Kind == frontdoor.AppLibrary {
		out, err := frontdoor.ReplayLibrary(repo, frontdoor.LibraryReplayOptions{Unit: caseName, Redact: argBool(args, "redact", false)})
		if err != nil {
			return "", err
		}
		return jsonText(out)
	}
	config, configErr := app.LoadConfig(repo)
	if configErr == nil && config != nil && len(bytes.TrimSpace(config.HTTP)) > 0 {
		port, _ := argInt(args, "port")
		out, err := app.ReplayHTTP(repo, app.HTTPReplayOptions{
			Build: build, Timeout: timeout, Port: uint16(port), Case: caseName,
			Redact: argBool(args, "redact", false),
		})
		if err != nil {
			return "", err
		}
		return jsonText(appReplayResult(out))
	}
	opts := app.Options{Repo: repo, Timeout: timeout, Case: caseName, Redact: argBool(args, "redact", false)}
	if build != "" {
		parts := strings.Fields(build)
		if len(parts) == 0 {
			return "", fmt.Errorf("app_replay `build` must name a program")
		}
		opts.Command, opts.Args = parts[0], parts[1:]
	} else if config == nil || len(config.Run) == 0 {
		// New recordings replay through their saved run array. A legacy
		// recording without one stored the whole command line in each case.
		if command, ok := recordedRun(repo); ok {
			opts.Command = command
		}
	}
	out, err := app.Replay(opts)
	if err != nil {
		return "", err
	}
	return jsonText(appReplayResult(out))
}

// recordedRun reads the program a legacy recording ran. Replay and a second record use it
// only when there is no saved run array; those recordings stored the whole command line in
// every case's argv, so only the program is returned.
func recordedRun(repo string) (string, bool) {
	raw, err := os.ReadFile(filepath.Join(app.CasesDir(repo), "meta.json"))
	if err != nil {
		return "", false
	}
	var meta struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(raw, &meta) != nil || meta.Command == "" {
		return "", false
	}
	return meta.Command, true
}

func appReplayResult(out app.Outcome) map[string]any {
	failures := out.Failed
	if failures == nil {
		failures = []string{}
	}
	notes := out.Notes
	if notes == nil {
		notes = []string{}
	}
	return map[string]any{
		"cases": out.Cases, "total": out.Cases, "passed": out.Passed,
		"failures": failures, "failed": failures, "dir": out.Dir,
		"seconds": out.Seconds, "notes": notes,
	}
}

// appFrontDoorTool scaffolds the Go front door, auto-detecting a library like the CLI does.
func appFrontDoorTool(args map[string]any) (string, error) {
	repo := argString(args, "repo")
	library, libraryPresent := argBoolPresent(args, "library")
	if !libraryPresent {
		library = defaultLibraryFrontDoor(repo)
	}
	check := argBool(args, "check", true)
	for _, command := range argStrings(args, "commands") {
		if strings.TrimSpace(command) == "" || len(strings.Fields(command)) != 1 {
			return "", fmt.Errorf("invalid arguments: `commands` must name one subcommand per entry, not %q", command)
		}
	}
	if library && len(argStrings(args, "commands")) > 0 {
		return "", fmt.Errorf("invalid arguments: `commands` does not apply to a library front door")
	}
	out, err := frontdoor.Scaffold(frontdoor.Options{
		Repo: repo, Library: library, Check: check, Commands: argStrings(args, "commands"),
	})
	if err != nil {
		return "", err
	}
	return jsonText(out)
}

// defaultLibraryFrontDoor matches the CLI's automatic library detection.
func defaultLibraryFrontDoor(repo string) bool {
	if config, err := app.LoadConfig(repo); err != nil || config != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(app.CasesDir(repo), "cases.json")); err == nil {
		return false
	}
	report, err := analyze.Run(repo)
	if err != nil {
		return false
	}
	return analyze.PlanWholeApp(repo, report).Shape == analyze.WholeAppLibrary &&
		len(frontdoor.PublicAPI(repo, report)) > 0
}

// appWireTool wires a library unit through the front-door state, or a command/route through
// the command front door. Replay results are returned when the backend produces them.
func appWireTool(args map[string]any) (string, error) {
	repo := argString(args, "repo")
	unit := argString(args, "unit")
	state, err := frontdoor.LoadState(repo)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(repo, frontdoor.Dir)
	check := argBool(args, "check", true)
	if state.Kind == frontdoor.AppLibrary {
		options := frontdoor.LibraryWireOptions{Unit: unit, SkipGate: argBool(args, "skip_gate", false)}
		if check {
			if _, err := os.Stat(filepath.Join(dir, "Cargo.toml")); err == nil {
				out, err := frontdoor.WireLibraryCrate(dir, options, true)
				if err != nil {
					return "", err
				}
				return jsonText(out)
			}
		}
		entry, err := frontdoor.WireLibrary(dir, options)
		if err != nil {
			return "", err
		}
		return jsonText(map[string]any{"wired": entry, "replay": nil})
	}
	routes := argStrings(args, "routes")
	commands := argStrings(args, "commands")
	portModule, portFunc := resolveWireTarget(repo, unit)
	if len(routes) > 0 {
		_, wired, err := frontdoor.WireRoutes(dir, routes, "WiredHandler", unit, portModule, portFunc)
		if err != nil {
			return "", err
		}
		keys := make([]string, 0, len(wired))
		for _, route := range wired {
			keys = append(keys, route.Key())
		}
		var replay any
		if check {
			checked, err := frontdoor.CheckFrontDoor(repo, dir)
			if err != nil {
				return "", err
			}
			replay = checked
		}
		return jsonText(map[string]any{"routes": keys, "unit": unit, "replay": replay})
	}
	if len(commands) > 0 {
		known := make(map[string]bool, len(state.Commands))
		for _, command := range state.Commands {
			known[command] = true
		}
		for _, command := range commands {
			if !known[command] {
				return "", fmt.Errorf("no recorded command %q in %s: run `golang-anything app record` for it first", command, dir)
			}
		}
		path := ""
		for _, command := range commands {
			path, err = frontdoor.Wire(dir, command, "WiredHandler", unit, portModule, portFunc)
			if err != nil {
				return "", err
			}
		}
		var replay any
		if check {
			checked, err := frontdoor.CheckFrontDoor(repo, dir)
			if err != nil {
				return "", err
			}
			replay = checked
		}
		return jsonText(map[string]any{"commands": commands, "unit": unit, "state": path, "replay": replay})
	}
	return "", fmt.Errorf("app_wire: %s has no library kind; pass `commands` or `routes` for a command or HTTP front door", repo)
}

// resolveWireTarget turns app_wire's unit crate folder, crate name or unit id
// into the Go import path the generated hook imports. When the crate manifest
// names an export, that export is the Call name; "Run" remains the fallback
// for a path that names an external package directly.
func resolveWireTarget(repo, unit string) (portModule, portFunc string) {
	portModule, portFunc = unit, "Run"
	crateDir := resolveUnitCrate(repo, unit)
	if crateDir == "" {
		return portModule, portFunc
	}
	if raw, err := os.ReadFile(filepath.Join(crateDir, "go.mod")); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && fields[0] == "module" {
				portModule = strings.Trim(fields[1], "\"")
				break
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json")); err == nil {
		var manifest struct {
			Exports []struct {
				Name    string `json:"name"`
				Blocked string `json:"blocked"`
			} `json:"exports"`
		}
		if json.Unmarshal(raw, &manifest) == nil {
			for _, export := range manifest.Exports {
				if export.Blocked == "" && export.Name != "" {
					portFunc = export.Name
					break
				}
			}
		}
	}
	return portModule, portFunc
}

func resolveUnitCrate(repo, unit string) string {
	if unit == "" {
		return ""
	}
	candidates := []string{unit, filepath.Join(repo, unit), filepath.Join(repo, "go-ports", unit), filepath.Join(repo, "go-ports", unit+"-go")}
	for _, candidate := range candidates {
		absolute, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		if info, err := os.Stat(absolute); err == nil && info.IsDir() {
			return absolute
		}
	}
	entries, err := os.ReadDir(filepath.Join(repo, "go-ports"))
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == unit || strings.TrimSuffix(name, "-go") == unit {
			return filepath.Join(repo, "go-ports", name)
		}
	}
	return ""
}

// obligationsCheckTool reports the standing without treating blockers as a tool failure.
func obligationsCheckTool(args map[string]any) (string, error) {
	repo := argString(args, "repo")
	detail := delivery.DetailAuto
	if raw, present := args["detail"]; present {
		text, _ := raw.(string)
		parsed, err := delivery.ParseDetail(text)
		if err != nil {
			return "", err
		}
		detail = parsed
	}
	standing, err := obligations.CheckFor(repo)
	if err != nil {
		return "", err
	}
	delivered, err := delivery.Deliver("obligations_check", standing, detail, delivery.BudgetFromEnv())
	if err != nil {
		return "", err
	}
	return jsonText(delivered)
}

// obligationsFallbacksTool classifies a front door's fallback journals.
func obligationsFallbacksTool(args map[string]any) (string, error) {
	report, err := obligations.RunFallbacks(
		argString(args, "repo"), argStrings(args, "journals"),
		argBool(args, "write", false), argString(args, "inputs"),
	)
	if err != nil {
		return "", err
	}
	return jsonText(report)
}

// appLiftTool honors obligation blockers before calling the front door's lift implementation.
func appLiftTool(args map[string]any) (string, error) {
	repo := argString(args, "repo")
	if _, err := frontdoor.LoadState(repo); err != nil {
		return "", err
	}
	standing, err := obligations.StandingFor(repo)
	if err != nil {
		return "", err
	}
	if standing.Blocks() {
		return "", fmt.Errorf("obligations_open: %d obligations still block app lift; call obligations_check and settle them first", standing.BlockingCount())
	}
	dir := filepath.Join(repo, frontdoor.Dir)
	path, err := frontdoor.Lift(dir)
	if err != nil {
		return "", err
	}
	return jsonText(map[string]any{"lifted": true, "repo": repo, "dir": dir, "path": path})
}

// appDriftTool reports whether the built front-door binary is older than its generated sources.
func appDriftTool(args map[string]any) (string, error) {
	repo := argString(args, "repo")
	if _, err := frontdoor.LoadState(repo); err != nil {
		return "", err
	}
	dir := filepath.Join(repo, frontdoor.Dir)
	report, err := frontdoor.Drift(dir, argString(args, "build"))
	if err != nil {
		return "", err
	}
	result := map[string]any{
		"drifted": report.Stale, "stale": report.Stale, "dir": report.Dir,
		"binary": report.Binary, "reason": report.Reason,
	}
	if !report.BuiltAt.IsZero() {
		result["built_at"] = report.BuiltAt
	}
	return jsonText(result)
}

// specCheckTool checks approved spec cases and runs them against the app.
func specCheckTool(args map[string]any) (string, error) {
	dir := argString(args, "dir")
	var only []string
	if name := argString(args, "case"); name != "" {
		only = []string{name}
	}
	result, err := spec.CheckWithRun(dir, only, true)
	if err != nil {
		return "", err
	}
	return jsonText(map[string]any{"done": result.OK(), "check": result.Check, "run": result.Run})
}
