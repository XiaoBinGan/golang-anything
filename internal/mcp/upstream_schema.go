package mcp

import "sync"

// This file completes the tool input schemas with the properties upstream
// v6.3.0 accepts. The Go implementation has its own aliases and extensions
// (for example `root`/`repo` and the extra diagnostic tools), so the completion
// is additive: no property or required key already advertised by this server
// is removed. Handlers wire the options their backend can honour and keep
// accepting the rest for client compatibility.

func upstreamLanguage() map[string]any {
	return enum("source language; detected from the repository when omitted",
		"ts", "python", "c", "go", "ruby", "java", "kotlin", "php", "csharp", "powershell", "swift")
}

func positiveInteger(description string) map[string]any {
	return map[string]any{"type": "integer", "minimum": 1, "description": description}
}

func number(description string) map[string]any {
	return map[string]any{"type": "number", "description": description}
}

// upstreamSchemaGaps lists the upstream properties this server did not yet
// advertise for each tool. Keys present here and already in a tool schema are
// kept as this server wrote them.
var upstreamSchemaGapsOnce sync.Once
var upstreamSchemaGapsValue map[string]map[string]any

func upstreamSchemaGaps() map[string]map[string]any {
	upstreamSchemaGapsOnce.Do(func() {
		upstreamSchemaGapsValue = map[string]map[string]any{
			"analyze": {
				"lang":    upstreamLanguage(),
				"package": stringArray("plan only these packages (name or folder)"),
				"include": stringArray("plan only files matching these gitignore-style patterns"),
				"exclude": stringArray("leave out files matching these gitignore-style patterns"),
			},
			"refresh": {
				"batch":    stringArray("batch classes to add, function:param"),
				"no_batch": stringArray("batch classes to drop, function or function:param"),
			},
			"record": {
				"inputs":                str("JSONL file of extra cases: {\"fn\": name, \"args\": [...]}"),
				"module":                str("JS only: import the original from this module"),
				"resolve_from":          str("resolve npm packages from this folder's node_modules"),
				"float_tolerance":       number("numeric output tolerance; 0 removes it"),
				"allow_large_tolerance": boolean("allow a float_tolerance above 1e-6"),
				"ignore_key_order":      boolean("compare objects regardless of key order"),
				"messages":              boolean("compare error messages as well as error classes"),
				"node_args":             stringArray("extra arguments for node"),
				"test_command":          stringArray("also record the calls the original's test suite makes"),
				"profile":               enum("record on this machine or on an Android device", "host", "android"),
				"device":                str("Android device serial"),
				"pin_clock":             boolean("pin the clock and random numbers while recording"),
				"sandbox":               boolean("run the original with no network and a read-only repository"),
				"allow_dropped":         integer("generated inputs record may leave out"),
				"explore_states":        integer("maximum distinct states explored per class"),
				"explore_depth":         integer("longest call sequence state exploration follows"),
			},
			"explore": {
				"class":        str("only this class"),
				"depth":        integer("longest call sequence to follow"),
				"resolve_from": str("resolve npm packages from this folder's node_modules"),
				"sandbox":      boolean("run the original sandboxed"),
				"node_args":    stringArray("extra arguments for node"),
			},
			"diff": {
				"profile":               enum("diff on this machine or on an Android device", "host", "android"),
				"device":                str("Android device serial"),
				"jni_libs":              str("Android libraries folder to diff"),
				"ignore_key_order":      boolean("compare objects regardless of key order"),
				"module":                str("test this JS module instead of the crate's index.cjs"),
				"node_args":             stringArray("extra arguments for node"),
				"float_tolerance":       number("floats match within this tolerance for this run"),
				"allow_large_tolerance": boolean("allow a float_tolerance above 1e-6"),
				"redact":                boolean("return mismatches as shapes only"),
				"fn":                    stringArray("compare only the recorded cases of these functions or classes"),
				"group":                 str("return the mismatches of one distinct difference"),
				"all":                   boolean("return every mismatch, not only the first 20"),
				"write_known_failures":  boolean("write the cases that fail now to known-failures.txt"),
				"prune_known_failures":  boolean("delete known-failures.txt entries that no longer fail"),
			},
			"profile": {
				"lang":         upstreamLanguage(),
				"pprof":        str("path to a symbolized pprof CPU profile instead of a workload"),
				"strip_prefix": str("map this profile source directory to the repository root"),
			},
			"enable": {
				"only":    stringArray("switch on only these exported functions"),
				"partial": boolean("switch on only the functions whose recorded cases all match"),
				"force":   boolean("switch it on even when recorded cases differ"),
			},
			"report": {
				"node_args":    stringArray("extra arguments for node"),
				"resolve_from": str("resolve npm packages from this folder's node_modules"),
			},
			"bench": {
				"resolve_from": str("resolve npm packages from this folder's node_modules"),
				"min_ms":       positiveInteger("minimum measured time per function and side in milliseconds"),
				"node_args":    stringArray("extra arguments for node"),
				"explain":      boolean("say per function which dominates and what to do about it"),
				"counts":       boolean("count the port's heap allocations per call"),
				"instructions": boolean("count the port's instructions per call"),
				"batch_sweep":  str("one JS/TS N-API export to sweep across batch sizes"),
				"batch_sizes":  str("comma-separated batch sizes for batch_sweep"),
				"baseline":     boolean("time the original alone, before there is a port"),
			},
			"fuzz": {
				"cases":          positiveInteger("fresh cases per function in each round"),
				"time":           number("keep running new rounds until this many seconds have passed"),
				"resolve_from":   str("resolve npm packages from this folder's node_modules"),
				"sandbox":        boolean("run the original sandboxed in every round"),
				"generator":      str("command that prints each round's inputs in record's inputs format"),
				"explore_states": integer("maximum distinct states explored per class in each round"),
				"explore_depth":  integer("longest call sequence state exploration follows"),
				"journal":        str("a shadow module's mismatch journal to replay"),
				"node_args":      stringArray("extra arguments for node"),
			},
			"map": {
				"crates": stringArray("folders with crates kept outside the repository"),
			},
			"confidence": {
				"intervals": intervalsSchema(),
			},
			"next": {
				"intervals": intervalsSchema(),
			},
			"package": {
				"fallback": str("napi: module to load where no binary fits"),
				"bin":      stringArray("CLI front door: commands the package installs"),
			},
			"gate": {
				"node_args":                stringArray("extra arguments for node"),
				"accept_known_diffs":       integer("known-diffs entries accepted since the last passing gate"),
				"accept_smaller_recording": boolean("the recording has fewer cases than at the last passing gate"),
				"accept_dropped":           integer("generated cases record could not record"),
				"held_out_cases":           integer("fresh inputs per function the held-out check runs"),
				"held_out_seed":            integer("seed for the held-out inputs"),
				"accept_known_failures":    integer("known-failures entries accepted since the last passing gate"),
				"accept_missing_baseline":  str("reason the tests baseline is gone"),
				"history":                  boolean("return the counts of the last gate runs instead of running the gate"),
			},
			"obligations": {
				"lang":     upstreamLanguage(),
				"evidence": boolean("return the evidence instead of the ledger"),
			},
		}
	})
	return upstreamSchemaGapsValue
}

func intervalsSchema() map[string]any {
	return map[string]any{
		"type": "array", "items": str("FUNCTION:INDEX:LOWER:UPPER"),
		"description": "numeric input domains to count against the recording",
	}
}

// upstreamSchemaUpdates replaces scalar schemas whose upstream shape is wider
// than the one this server first advertised. fuzz.keep takes either the
// upstream enum string or the boolean this server accepted before it.
var upstreamSchemaUpdatesOnce sync.Once
var upstreamSchemaUpdatesValue map[string]map[string]map[string]any

func upstreamSchemaUpdates() map[string]map[string]map[string]any {
	upstreamSchemaUpdatesOnce.Do(func() {
		upstreamSchemaUpdatesValue = map[string]map[string]map[string]any{
			"fuzz": {
				"keep": {
					"type":        []string{"boolean", "string"},
					"description": "append failing calls (boolean, or \"mismatches\") or all fresh calls (\"all\") to cases.jsonl",
				},
			},
		}
	})
	return upstreamSchemaUpdatesValue
}

// completeUpstreamSchemas adds upstream v6.3.0 input properties to the tool
// list without changing the tools, their required keys or their annotations.
func completeUpstreamSchemas(list []tool) []tool {
	for i := range list {
		name := list[i].Name
		schema := list[i].InputSchema
		if schema == nil {
			continue
		}
		properties, _ := schema["properties"].(map[string]any)
		if properties == nil {
			properties = map[string]any{}
			schema["properties"] = properties
		}
		for key, property := range upstreamSchemaGaps()[name] {
			if _, exists := properties[key]; !exists {
				properties[key] = property
			}
		}
		for key, property := range upstreamSchemaUpdates()[name] {
			if _, exists := properties[key]; exists {
				properties[key] = property
			}
		}
	}
	return list
}
