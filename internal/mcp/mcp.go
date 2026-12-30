// Package mcp is the Model Context Protocol server: JSON-RPC over stdio, the same shape every coding
// agent speaks.
//
// The tools are the commands that answer a question or change a crate — analyze, map, diff, gate,
// record, profile — with JSON in and JSON out, so an agent can plan a port without shelling out and
// parsing a person-facing table. Every tool also writes something a person can open: the plan is
// `PORT-MAP.md`, the verdict is the gate's own output.
package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/analyze"
	"github.com/XiaoBinGan/golang-anything/internal/delivery"
	"github.com/XiaoBinGan/golang-anything/internal/diff"
	"github.com/XiaoBinGan/golang-anything/internal/fuzz"
	"github.com/XiaoBinGan/golang-anything/internal/mapdoc"
	"github.com/XiaoBinGan/golang-anything/internal/obligations"
	"github.com/XiaoBinGan/golang-anything/internal/profile"
	"github.com/XiaoBinGan/golang-anything/internal/record"
)

// Version is what the server reports at initialize.
const Version = "0.5.0"

// The MCP revisions this server speaks. A client's initialize may ask for any of them; one this
// server does not speak is answered with protocolVersion, as the spec says. The stateless revision
// has no initialize: every request carries its version in params._meta.
const (
	protocolVersion          = "2025-06-18"
	statelessProtocolVersion = "2026-07-28"
	versionMetaKey           = "io.modelcontextprotocol/protocolVersion"
	capabilitiesMetaKey      = "io.modelcontextprotocol/clientCapabilities"
	serverInfoMetaKey        = "io.modelcontextprotocol/serverInfo"
)

// supportedProtocolVersions lists the initialize revisions, newest first.
var supportedProtocolVersions = [...]string{protocolVersion, "2025-03-26", "2024-11-05"}

// supportedVersions is every revision the server speaks, the stateless one first.
func supportedVersions() []string {
	return append([]string{statelessProtocolVersion}, supportedProtocolVersions[:]...)
}

func serverInfo() map[string]any {
	return map[string]any{"name": "golang-anything", "version": Version}
}

// fresh is a result with the cache fields the stateless revision lets a client cache.
func fresh(result map[string]any) map[string]any {
	result["resultType"] = "complete"
	result["ttlMs"] = 300000
	result["cacheScope"] = "public"
	return result
}

// request is one JSON-RPC call.
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// response is the reply; Result and Error are mutually exclusive.
type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// tool is one exposed command. The title and annotations let a client present the tool and
// decide whether it may run without asking; they do not change the input schema or answer.
type tool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations toolAnnotations `json:"annotations"`
}

// toolAnnotations mirrors the MCP ToolAnnotations hints. openWorldNote is this server's
// addition: when openWorldHint is true it says what program the tool starts.
type toolAnnotations struct {
	Title           string `json:"title"`
	ReadOnlyHint    bool   `json:"readOnlyHint"`
	DestructiveHint bool   `json:"destructiveHint"`
	IdempotentHint  bool   `json:"idempotentHint"`
	OpenWorldHint   bool   `json:"openWorldHint"`
	OpenWorldNote   string `json:"openWorldNote,omitempty"`
}

type toolMeta struct {
	title         string
	readOnly      bool
	destructive   bool
	idempotent    bool
	openWorld     bool
	openWorldNote string
}

// toolMetas describes what each exposed tool does to files and programs. Hints describe this
// Go implementation, not upstream: clean removes generated build output, map writes
// PORT-MAP.md, and enable only edits the original source without building it.
var toolMetasOnce sync.Once
var toolMetasValue map[string]toolMeta

func toolMetas() map[string]toolMeta {
	toolMetasOnce.Do(func() {
		toolMetasValue = map[string]toolMeta{
			"analyze":               {title: "Analyze repository", readOnly: true, idempotent: true},
			"obligations":           {title: "List obligations of the original", readOnly: true, idempotent: true},
			"map":                   {title: "Map the port", idempotent: true},
			"diff":                  {title: "Diff port against recording", idempotent: true, openWorld: true, openWorldNote: "Runs the built port against recorded cases"},
			"gate":                  {title: "Check definition of done", idempotent: true, openWorld: true, openWorldNote: "Runs the built port against recorded cases"},
			"record":                {title: "Record original behavior", openWorld: true},
			"fuzz":                  {title: "Fuzz port against original", openWorld: true},
			"doctor":                {title: "Check installed toolchains", readOnly: true, idempotent: true, openWorld: true, openWorldNote: "Runs installed toolchains to check them"},
			"check":                 {title: "Check through the real wrapper", idempotent: true, openWorld: true, openWorldNote: "Runs the built port through its wrapper"},
			"bench":                 {title: "Benchmark port", idempotent: true, openWorld: true, openWorldNote: "Times the original and the built port"},
			"shadow-report":         {title: "Read the shadow report", readOnly: true, idempotent: true},
			"enable":                {title: "Switch a unit on", destructive: true, idempotent: true},
			"disable":               {title: "Switch a unit off", destructive: true, idempotent: true},
			"clean":                 {title: "Clean generated build output", destructive: true, idempotent: true},
			"refresh":               {title: "Regenerate bindings", idempotent: true},
			"profile":               {title: "Profile workload", idempotent: true, openWorld: true, openWorldNote: "Runs the workload command"},
			"result":                {title: "Read a kept result", readOnly: true, idempotent: true},
			"cases":                 {title: "Summarize the recording", readOnly: true, idempotent: true},
			"coverage":              {title: "Find recorded input gaps", idempotent: true},
			"confidence":            {title: "Inspect migration evidence", idempotent: true},
			"next":                  {title: "Diagnose the next migration step", idempotent: true},
			"rules":                 {title: "Port rules", idempotent: true},
			"log":                   {title: "Read the audit log", readOnly: true, idempotent: true},
			"report":                {title: "Write a report card", idempotent: true, openWorld: true, openWorldNote: "Runs the built port and benchmark"},
			"package":               {title: "Lay out packages", idempotent: true},
			"mutate":                {title: "Test mutations in private builds", openWorld: true, openWorldNote: "Builds and runs the port against private mutations"},
			"new":                   {title: "Start a new Go app"},
			"explore":               {title: "Explore a class's states", idempotent: true, openWorld: true, openWorldNote: "Runs the original's code or commands"},
			"bridge":                {title: "Scaffold unit crate", openWorld: true, openWorldNote: "Runs gofmt on the generated code"},
			"build":                 {title: "Build crate", idempotent: true, openWorld: true, openWorldNote: "Runs go build"},
			"go":                    {title: "Port the hot path end to end", destructive: true, openWorld: true},
			"shadow":                {title: "Generate shadow module", openWorld: true, openWorldNote: "Runs gofmt for generated Go modules"},
			"selftest":              {title: "Check that diff and gate catch planted bugs", idempotent: true, openWorld: true},
			"app_record":            {title: "Record whole app", openWorld: true},
			"app_replay":            {title: "Replay app cases", idempotent: true, openWorld: true},
			"app_front_door":        {title: "Scaffold Go front door", openWorld: true},
			"app_wire":              {title: "Wire unit into app", idempotent: true, openWorld: true},
			"obligations_check":     {title: "Check what blocks the lift", readOnly: true, idempotent: true},
			"obligations_fallbacks": {title: "Sort the front door's fallbacks"},
			"app_lift":              {title: "Lift to pure Go app", destructive: true, openWorld: true},
			"app_drift":             {title: "Check app drift", idempotent: true, openWorld: true},
			"spec_check":            {title: "Check app against spec", idempotent: true, openWorld: true, openWorldNote: "Runs go build and the app against spec cases"},
		}
	})
	return toolMetasValue
}

// annotateTools adds the title and behavior hints to the tool list in place. A tool missing
// from toolMetas stays unannotated so catalog tests catch a forgotten entry instead of a
// client silently receiving the spec defaults for destructive and open-world tools.
func annotateTools(list []tool) []tool {
	for i := range list {
		meta, ok := toolMetas()[list[i].Name]
		if !ok {
			continue
		}
		note := meta.openWorldNote
		if meta.openWorld && note == "" {
			note = "Runs the original's code or commands"
		}
		list[i].Title = meta.title
		list[i].Annotations = toolAnnotations{
			Title:           meta.title,
			ReadOnlyHint:    meta.readOnly,
			DestructiveHint: meta.destructive,
			IdempotentHint:  meta.idempotent,
			OpenWorldHint:   meta.openWorld,
			OpenWorldNote:   note,
		}
	}
	return list
}

// tools is the list an agent reads at startup. Descriptions say what the tool does and what it needs,
// because an agent picks by the description.
func tools() []tool {
	return completeUpstreamSchemas(annotateTools([]tool{
		{
			Name: "analyze",
			Description: "Map a repository into units a Go port could take: waves, readiness, priority, " +
				"risks with file:line, and the exports a bridge can carry. Answers JSON; the plan is the " +
				"same one the CLI prints. Two fields say what is not here: `unsupported` counts files by " +
				"extension this build reads nothing for, and `planned` names the languages on the roadmap " +
				"whose grammar already ships in the parser; see ROADMAP §6.",
			InputSchema: obj(map[string]any{
				"repo":      str("repository root (alias of root)"),
				"root":      str("repository root"),
				"whole_app": boolean("also plan entry points, shape, port pieces and decisions for the whole app"),
				"detail": map[string]any{
					"type": "string", "enum": []string{"auto", "summary", "complete"},
					"description": "How much to give: auto returns the complete result when compact JSON fits the delivery budget, otherwise its summary and the id of the retained complete result; summary always summarizes; complete always returns everything",
				},
			}),
		},
		{
			Name: "obligations",
			Description: "List what the original's source offers and a port must carry over or set aside: " +
				"exports, commands, flags, routes and environment variables, grouped by family with " +
				"completeness and unresolved sites. Answers JSON with `detail` selecting the complete " +
				"ledger, a summary with the id of the retained complete ledger, or auto.",
			InputSchema: obj(map[string]any{
				"repo": str("repository root (alias of root)"),
				"root": str("repository root"),
				"detail": map[string]any{
					"type": "string", "enum": []string{"auto", "summary", "complete"},
					"description": "How much to give: auto returns the complete ledger when compact JSON fits the delivery budget, otherwise its summary and the id of the retained complete ledger; summary always summarizes; complete always returns everything",
				},
			}),
		},
		{
			Name: "map",
			Description: "Write PORT-MAP.md for a repository: every unit, the crate that ports it, its " +
				"case count, its last diff and whether it is built. Answers the markdown it wrote.",
			InputSchema: obj(map[string]any{
				"repo": str("repository root (alias of root)"),
				"root": str("repository root"),
			}),
		},
		{
			Name: "diff",
			Description: "Replay the recorded cases against the port and answer matched/total, the " +
				"mismatches and the exports still missing. A failed verdict sets isError and " +
				"verdict: \"fail\".",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
				"shown": integer("mismatches to return (default 10)"),
				"show":  integer("upstream alias for shown"),
			}, "crate"),
		},
		{
			Name: "gate",
			Description: "The definition of done: every case matches, every export is in the port, and " +
				"every `throw` has a recorded failing case. Answers a verdict with the reasons that failed; " +
				"a failed verdict sets isError and verdict: \"fail\".",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
			}, "crate"),
		},
		{
			Name: "record",
			Description: "Run the original on generated inputs and store what it answered as cases.jsonl. " +
				"Types come from the parse, so a string parameter only gets strings.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
				"unit":  str("unit id from analyze; defaults to the crate's manifest unit"),
				"count": integer("cases per function (default 200)"),
			}, "crate"),
		},
		{
			Name: "fuzz",
			Description: "Throw fresh inputs from a seed at the original and the port and answer where " +
				"they differ. `keep` appends what failed to cases.jsonl so gate checks it from then on. " +
				"A failed verdict sets isError and verdict: \"fail\".",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
				"count": integer("fresh calls per function (default 50)"),
				"seed":  integer("seed to replay a run; random when left out"),
				"keep":  boolean("append the failing calls to cases.jsonl"),
			}, "crate"),
		},
		{
			Name: "doctor",
			Description: "Check the machine: the toolchain, the parser, node, and whether a Go program " +
				"builds. Answers every check with what it found, not a verdict.",
			InputSchema: obj(map[string]any{}),
		},
		{
			Name: "check",
			Description: "Replay the recorded cases through the wrapper a caller actually uses (the " +
				"in-process addon, or the pipe). The driver answering is `gate`; this is the other path.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
			}, "crate"),
		},
		{
			Name: "bench",
			Description: "Time the port against the original on the recorded cases, per function and as " +
				"a geometric mean.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
			}, "crate"),
		},
		{
			Name:        "shadow-report",
			Description: "Read the differences shadow.cjs logged while the original ran in production.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
			}, "crate"),
		},
		{
			Name: "enable",
			Description: "Point the original at the port: writes the block that makes the unit call the " +
				"Go port instead of itself. `disable` puts the file back byte for byte.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
			}, "crate"),
		},
		{
			Name:        "disable",
			Description: "Remove the block enable wrote, restoring the original file exactly.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
			}, "crate"),
		},
		{
			Name:        "clean",
			Description: "Remove what the tool generated in a crate folder, leaving port.go and cases.jsonl.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
			}, "crate"),
		},
		{
			Name: "refresh",
			Description: "Regenerate the binding for a crate whose port.go was edited: the driver, the " +
				"wrapper and the answers are rewritten, the work is kept.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
			}, "crate"),
		},
		{
			Name: "profile",
			Description: "Run a workload under node --cpu-prof and answer the hottest functions by self " +
				"time, each mapped to the unit it belongs to. Says what is worth porting first.",
			InputSchema: obj(map[string]any{
				"repo": str("repository root (alias of root)"),
				"root": str("repository root"),
				"command": map[string]any{
					"type":        []string{"string", "array"},
					"items":       str("one workload argument"),
					"description": "the workload as a command line string, or as an argv array",
				},
				"top": integer("rows to return (default 12)"),
			}),
		},
		{
			Name: "result",
			Description: "Read a part of a complete result retained by a budgeted answer. Select it with a " +
				"JSON pointer, filter a list by field values, and page with offset/limit. Answers JSON; " +
				"large objects and oversized list items come back as an outline with pointers to their parts.",
			InputSchema: obj(map[string]any{
				"id":      str("result_id from delivery facts (64 lowercase hexadecimal digits)"),
				"pointer": str("RFC 6901 JSON pointer into the retained result; empty for the whole result"),
				"match": map[string]any{
					"type":                 "object",
					"additionalProperties": map[string]any{"type": []string{"string", "number", "boolean", "null"}},
					"description":          "field values a list item must equal; values are strings, numbers, booleans or null",
				},
				"offset": integer("first matching list item or object outline key to return (default 0)"),
				"limit":  map[string]any{"type": "integer", "minimum": 1, "description": "most list items or outline keys to return (default all that fit)"},
			}, "id"),
		},
		{
			Name: "cases",
			Description: "Summarize what a recording holds, per function: cases, throws and the errors thrown most. " +
				"With `stats`, count argument and result kinds; with `minimize`, list the duplicates a smaller " +
				"recording would drop without changing the file. Answers JSON.",
			InputSchema: obj(map[string]any{
				"crate":    str("crate folder made by scaffold"),
				"stats":    boolean("count argument, result and marker kinds"),
				"minimize": boolean("list duplicate cases that minimization would drop"),
			}, "crate"),
		},
		{
			Name: "coverage",
			Description: "Inspect recorded input variety and original line coverage without running the port. " +
				"Each interval is FUNCTION:INDEX:LOWER:UPPER with a zero-based input index. Answers JSON.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
				"intervals": map[string]any{
					"type": "array", "items": str("FUNCTION:INDEX:LOWER:UPPER"),
					"description": "numeric input domains to count against the recording",
				},
			}, "crate"),
		},
		{
			Name: "confidence",
			Description: "Summarize the evidence currently recorded for a crate: exports with cases, error count, " +
				"line coverage and the limits of that evidence. Read-only; answers JSON.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
			}, "crate"),
		},
		{
			Name: "next",
			Description: "Diagnose the next migration step for a crate from its manifest, recording and coverage " +
				"without running the port. Answers JSON with the suggested command and reasons.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
			}, "crate"),
		},
		{
			Name: "rules",
			Description: "Read the repository's port rules or append corrections from the user. An exact duplicate " +
				"is skipped. Answers JSON with the file, rules, added and skipped entries.",
			InputSchema: obj(map[string]any{
				"root": str("repository root; defaults to the current folder"),
				"add":  map[string]any{"type": "array", "items": str("rule text"), "description": "rules to append"},
			}),
		},
		{
			Name: "log",
			Description: "Read the append-only audit log of a repository or crate, oldest first: enables, " +
				"disables, gate results and other recorded changes. Answers JSON.",
			InputSchema: obj(map[string]any{
				"repo": str("repository root or crate folder; defaults to the current folder"),
			}),
		},
		{
			Name: "report",
			Description: "Write REPORT.md and card.svg for a crate: matched cases, speedup, fallback state and " +
				"build information. Builds first; answers the report card as JSON.",
			InputSchema: obj(map[string]any{
				"crate":  str("crate folder made by scaffold"),
				"out":    str("output folder; defaults to the crate folder"),
				"min_ms": integer("minimum measured time per function and side in milliseconds (default 200)"),
			}, "crate"),
		},
		{
			Name: "package",
			Description: "Lay out installable packages for a crate and write the package files. Never publishes. " +
				"Answers JSON describing what was written or, with dry_run, what would be written.",
			InputSchema: obj(map[string]any{
				"crate":    str("crate folder made by scaffold"),
				"name":     str("package name; defaults to the crate folder"),
				"version":  str("package version; defaults to 0.1.0 with a note"),
				"out":      str("output folder; defaults to <crate>/package"),
				"original": str("for a CLI, the original npm package to fall back to, as name@version"),
				"dry_run":  boolean("list the files without writing them"),
			}, "crate"),
		},
		{
			Name: "mutate",
			Description: "Mutate integer literals in a private copy of a crate's port and check whether the " +
				"recorded cases catch each change. Runs local builds; answers JSON.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
				"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 64, "default": 8, "description": "maximum mutations"},
			}, "crate"),
		},
		{
			Name:        "new",
			Description: "Start a new Go app in an empty or missing folder with a spec, rules, example cases and a main that fails until the app is written. Answers JSON with the created files.",
			InputSchema: obj(map[string]any{
				"dir":  str("folder for the app: empty or not there yet"),
				"name": str("package and binary name; defaults to the folder's name"),
			}, "dir"),
		},
		{
			Name: "explore",
			Description: "Explore the distinct states a recorded class reaches from its constructor, or the states " +
				"already discovered in the crate. Optional `dot` writes the state graph to a new Graphviz file. Answers JSON.",
			InputSchema: obj(map[string]any{
				"crate":  str("crate folder made by scaffold"),
				"states": integer("maximum distinct states per class (default 100)"),
				"dot":    str("write the state graph to this new Graphviz DOT file"),
			}, "crate"),
		},
		{
			Name: "bridge",
			Description: "Scaffold a Go crate from a planned unit and write its bridge: the port stubs, the " +
				"registry, the stdio driver and the host wrappers. Never overwrites an existing port without " +
				"`force`. Answers JSON with the crate folder, unit and files written.",
			InputSchema: obj(map[string]any{
				"root":      str("repository root"),
				"unit":      str("unit id from analyze, or a source file inside a unit"),
				"kind":      enum("bridge kind (Go writes its own stdio bridge; accepted for upstream schema compatibility)", "napi", "wasm"),
				"out":       str("crate folder; defaults to <root>/go-ports/<unit>-go"),
				"name":      str("crate name; defaults to the unit name"),
				"force":     boolean("overwrite port.go when the crate already exists"),
				"keep":      stringArray("exports to keep in the original: name or name: reason (accepted; the Go planner already marks blocked exports)"),
				"batch":     stringArray("batch classes to generate (accepted for upstream schema compatibility)"),
				"as_json":   stringArray("type parameters bridged as JSON (accepted for upstream schema compatibility)"),
				"allocator": enum("global allocator (accepted for upstream schema compatibility)", "mimalloc", "rusty_alloc"),
				"end_state": enum("what the bindings are for after cut-over", "replace", "bindings", "scaffold"),
			}, "root", "unit"),
		},
		{
			Name: "build",
			Description: "Build the crate's portctl driver and the reusable comparison driver. Host builds run " +
				"`go build`; the android profile builds the JNI libraries. Answers JSON with the artifacts.",
			InputSchema: obj(map[string]any{
				"crate":    str("crate folder made by scaffold"),
				"profile":  enum("build for this machine or for Android", "host", "android"),
				"abi":      arrayOf("Android ABIs; defaults to arm64-v8a, armeabi-v7a and x86_64", enum("Android ABI", "arm64-v8a", "armeabi-v7a", "x86_64", "x86")),
				"api":      integer("Android API level (at least 26; default 26)"),
				"ndk":      str("Android NDK root; found from ANDROID_NDK_HOME or the SDK when omitted"),
				"jni_libs": str("where to install the Android libraries; defaults to <crate>/jniLibs"),
			}, "crate"),
		},
		{
			Name: "go",
			Description: "The hot-path loop in one call: profile the workload (or use `unit`), scaffold, record, " +
				"bridge, gate, build and report the selected unit. Stops when gate fails. Answers the CLI's output.",
			InputSchema: obj(map[string]any{
				"root":           str("repository root"),
				"command":        stringArray("the workload, run in root: [\"node\", \"bench.mjs\"]"),
				"agent":          str("accepted for upstream schema compatibility; the Go pipeline ports the selected unit itself"),
				"function":       str("port this hot function instead of the profile's pick"),
				"lang":           enum("source language; detected when omitted", "ts", "python", "go", "java", "ruby"),
				"count":          integer("generated cases per function (default 200)"),
				"stop_on_repeat": boolean("stop on two identical replay failures"),
				"rounds":         integer("agent turns (default 3)"),
				"min_cases":      integer("minimum non-throwing cases before switching on (default 20)"),
			}, "root", "command"),
		},
		{
			Name: "shadow",
			Description: "Generate a drop-in shadow module in a crate that runs the original and the Go port " +
				"side by side, always returns the original's answer and logs mismatches. Answers JSON with the file written.",
			InputSchema: obj(map[string]any{
				"crate":        str("crate folder made by scaffold"),
				"out":          str("output module path (the Go generator chooses the crate's shadow path)"),
				"sample":       map[string]any{"type": "number", "description": "share of calls to compare (accepted for upstream schema compatibility)"},
				"until":        str("UTC day after which comparisons stop (accepted for upstream schema compatibility)"),
				"side_effects": stringArray("exports or classes whose calls always run the original alone"),
			}, "crate"),
		},
		{
			Name: "selftest",
			Description: "Run the built-in evidence self-checks: planted wrong ports and tampered recordings must " +
				"make diff or gate refuse them. Answers JSON with one row per check and whether all passed.",
			InputSchema: obj(map[string]any{
				"lang":   stringArray("languages to test (accepted for upstream schema compatibility)"),
				"keep":   boolean("leave the scratch folder in place (accepted for upstream schema compatibility)"),
				"strict": boolean("fail on a documented known gap too"),
				"only":   stringArray("run only the planted bugs with these ids"),
			}),
		},
		{
			Name: "app_record",
			Description: "Record a whole CLI's behaviour: run the original twice on generated inputs and an " +
				"inputs file, and store exit code, stdout, stderr and outbound effects as cases. Answers JSON with " +
				"the recording folder and counts.",
			InputSchema: obj(map[string]any{
				"repo":                  str("repository root"),
				"run":                   stringArray("command that runs the original, paths relative to repo: [\"python3\", \"cli.py\"]"),
				"inputs":                str("JSONL of extra cases: {name, argv, stdin, env}"),
				"normalize":             stringArray("normalizers: timestamps, uuids, key-order (or json), or name=regex"),
				"stderr":                enum("how stderr is compared", "exact", "status-only"),
				"error_bodies":          enum("how HTTP error bodies are compared", "exact", "status-only"),
				"name":                  str("name the app is invoked by in its docs"),
				"timeout":               integer("seconds before a run is killed"),
				"traps":                 boolean("add semantic-trap cases (default true)"),
				"http":                  boolean("the app is an HTTP server"),
				"port":                  boundedInteger("a port the server always listens on", 0, 65535),
				"effects":               stringArray("outbound effects to record: http, smtp or smtp-raw"),
				"effect_env":            stringArray("point app settings at a sink: VAR=http-url, VAR=smtp-host, VAR=smtp-port or VAR=smtp-url"),
				"effect_response":       stringArray("canned HTTP sink responses: METHOD /path=STATUS [BODY|@FILE]"),
				"db_reset":              str("shell command that resets the database before each case"),
				"db_dump":               str("shell command that prints the database state after each case"),
				"args":                  stringArray("arguments every run gets after its command (implies http)"),
				"fresh":                 stringArray("repository files or folders copied into a fresh working directory for every case"),
				"pace":                  integer("milliseconds to wait after each response"),
				"ready_timeout":         integer("seconds to wait for the server port (default 60)"),
				"ready":                 str("request that says the server is ready once it answers 2xx, e.g. \"GET /health\""),
				"float_tolerance":       map[string]any{"type": "number", "description": "numeric output tolerance; 0 removes it"},
				"allow_large_tolerance": boolean("allow a float_tolerance above 1e-6"),
				"float_file":            stringArray("written files of raw floats: PATH=f32le or PATH=f64le"),
				"sandbox":               boolean("run the original with no network and a read-only repository"),
			}, "repo"),
		},
		{
			Name: "app_replay",
			Description: "Replay recorded app cases against a build (the original when `build` is omitted): " +
				"passed/total and the failures. Handles CLI cases, captured HTTP fixtures and library front-door units. " +
				"Answers JSON.",
			InputSchema: obj(map[string]any{
				"repo":    str("repository root"),
				"build":   str("command line of the build to test; the original when omitted"),
				"port":    boundedInteger("the port the build listens on; 0 picks a free one", 0, 65535),
				"timeout": integer("seconds before a run is killed"),
				"case":    str("replay only this case by name (a library: only this unit)"),
				"redact":  boolean("write the report and return failures as shapes only"),
			}, "repo"),
		},
		{
			Name: "app_front_door",
			Description: "Scaffold the Go entry point for a CLI, HTTP server or library under the repository: " +
				"recorded commands and routes answered by wired units, everything else falling back to the original. " +
				"Never overwrites an existing front door. Answers JSON with the written files.",
			InputSchema: obj(map[string]any{
				"repo":     str("repository root"),
				"check":    boolean("build and replay a generated library front door (default true)"),
				"library":  boolean("treat the repository as a library even if it has a main"),
				"commands": stringArray("explicit CLI subcommands (skips command inference from recorded cases)"),
			}, "repo"),
		},
		{
			Name: "app_wire",
			Description: "After a unit passes gate, hand its commands, routes or library API to the front door, " +
				"write the glue stub, then optionally build and replay. Answers JSON with the wiring and replay result.",
			InputSchema: obj(map[string]any{
				"repo":      str("repository root"),
				"unit":      str("unit crate folder, its name, or the unit id it was bridged from"),
				"commands":  stringArray("CLI commands the unit answers"),
				"routes":    stringArray("HTTP routes the unit answers, e.g. \"GET /users/{id}\" or \"*\""),
				"skip_gate": boolean("do not run gate on the unit first"),
				"check":     boolean("build and replay after wiring (default true)"),
			}, "repo", "unit"),
		},
		{
			Name: "obligations_check",
			Description: "Say what blocks app_lift in a repository: obligations no recorded case exercises, " +
				"families not attested, expected-output wildcards and unexplained fallbacks. Read-only; answers " +
				"the standing JSON, budgeted by `detail`.",
			InputSchema: obj(map[string]any{
				"repo":   str("repository root"),
				"detail": detailSchema("standing result"),
			}, "repo"),
		},
		{
			Name: "obligations_fallbacks",
			Description: "Read the fallback journals a generated front door wrote and sort each distinct command " +
				"line or request as refused, recorded, explained or outside the registry. With `write` or `inputs` it " +
				"stores the outside entries or creates a new app_record inputs file. Answers JSON.",
			InputSchema: obj(map[string]any{
				"repo":     str("repository root"),
				"journals": stringArrayMin("journal files (JSON lines), absolute or relative to the server's working directory", 1),
				"write":    boolean("store the outside entries in rust/obligations-fallbacks.jsonl"),
				"inputs":   str("file to create with the app_record inputs lines; the folder must exist and the file must not"),
			}, "repo", "journals"),
		},
		{
			Name: "app_lift",
			Description: "Make the front door a pure Go app. Refuses while a fallback remains, a wired unit " +
				"does not pass, or obligations are open. On success removes the fallback and kill switches and " +
				"returns the lifted path. Answers JSON.",
			InputSchema: obj(map[string]any{
				"repo": str("repository root"),
			}, "repo"),
		},
		{
			Name: "app_drift",
			Description: "Check whether the built front door is older than its generated sources. Answers JSON " +
				"with the drift report and `drifted`; an absent binary is drifted.",
			InputSchema: obj(map[string]any{
				"repo":    str("repository root"),
				"build":   str("build binary to check; defaults to <repo>/go-app/go-app"),
				"timeout": integer("seconds before a run is killed"),
			}, "repo"),
		},
		{
			Name: "spec_check",
			Description: "The verdict for an app made by `new`: checks the spec cases are approved and runs them " +
				"against the built binary, and says whether it is done. A failing approved case means the code is wrong. " +
				"Answers JSON with `done`.",
			InputSchema: obj(map[string]any{
				"dir":  str("the app's folder"),
				"case": str("run only this case"),
			}, "dir"),
		},
	}))
}

func obj(props map[string]any, required ...string) map[string]any {
	// A nil slice marshals to null, and a client that validates the schema rejects "required": null — the
	// official SDK did, for the one tool that takes no arguments.
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required}
}

func str(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

// integer describes a count, index or seed. Keeping these as JSON integers, rather than the
// broader number type, lets an MCP client reject fractional and negative values before the call.
func integer(description string) map[string]any {
	return map[string]any{"type": "integer", "minimum": 0, "description": description}
}

func boolean(description string) map[string]any {
	return map[string]any{"type": "boolean", "description": description}
}

// Serve answers JSON-RPC on in and out until in ends. It never writes anything but protocol frames on
// out: a log line there would break the client. Tools run on a worker so ping, progress and
// notifications/cancelled remain responsive while a call is in flight.
func Serve(in io.Reader, out io.Writer, log io.Writer) error {
	return serve(in, out, log)
}

// errorString keeps errTooLong a static value, so the mcp package needs no init task.
type errorString string

func (e errorString) Error() string { return string(e) }

var errTooLong error = errorString("line too long")

// readLine reads up to a newline, and reports errTooLong after dropping the rest of an oversized line so
// the next request still arrives.
func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(buf)+len(chunk) > limit {
			for err == bufio.ErrBufferFull {
				if _, err = r.ReadSlice('\n'); err != nil && err != bufio.ErrBufferFull {
					break
				}
			}
			return nil, errTooLong
		}
		buf = append(buf, chunk...)
		if err == bufio.ErrBufferFull {
			continue
		}
		return bytes.TrimRight(buf, "\r\n"), err
	}
}

// paramsObject is params as an object, or nil when it is missing or not an object.
func paramsObject(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var params map[string]any
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil
	}
	return params
}

// metaOf returns params._meta when it is an object.
func metaOf(params map[string]any) map[string]any {
	meta, _ := params["_meta"].(map[string]any)
	return meta
}

// statelessRefusal checks the fields a stateless request's _meta must carry: its version string
// (-32602 when missing) and the clientCapabilities object (-32602), and answers -32022 with the
// versions this server speaks when the version is not one of them.
func statelessRefusal(meta map[string]any) *rpcError {
	version, ok := meta[versionMetaKey].(string)
	if !ok {
		return &rpcError{Code: -32602, Message: fmt.Sprintf("`params._meta` has no `%s` string", versionMetaKey)}
	}
	if _, ok := meta[capabilitiesMetaKey].(map[string]any); !ok {
		return &rpcError{Code: -32602, Message: fmt.Sprintf("`params._meta` has no `%s` object", capabilitiesMetaKey)}
	}
	versions := supportedVersions()
	for _, supported := range versions {
		if supported == version {
			return nil
		}
	}
	return &rpcError{
		Code:    -32022,
		Message: "Unsupported protocol version",
		Data:    map[string]any{"supported": versions, "requested": version},
	}
}

// statelessResult wraps a result for the stateless revision: every result says it is complete and
// names the server, and the list results carry the cache fields a client may honour.
func statelessResult(method string, result map[string]any) {
	switch method {
	case "server/discover", "tools/list", "prompts/list", "resources/list", "resources/read":
		fresh(result)
	}
	result["resultType"] = "complete"
	meta, _ := result["_meta"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
	}
	meta[serverInfoMetaKey] = serverInfo()
	result["_meta"] = meta
}

// handle answers one request; ok is false for notifications. JSON-RPC notifications carry no id,
// whatever their method, and must never receive a response.
func handle(req request, log io.Writer) (response, bool) {
	if len(req.ID) == 0 {
		return response{}, false
	}
	reply := response{JSONRPC: "2.0", ID: req.ID}
	params := paramsObject(req.Params)
	meta := metaOf(params)
	// A client that speaks the stateless revision sends no initialize: server/discover, or any
	// request carrying the version in _meta, is answered without a handshake and refuses _meta
	// that is missing a required field or names a version this server does not speak.
	stateless := req.Method != "initialize" && (req.Method == "server/discover" || hasVersionMeta(meta))
	if stateless && len(req.ID) > 0 {
		if refused := statelessRefusal(meta); refused != nil {
			reply.Error = refused
			return reply, true
		}
	}
	switch req.Method {
	case "initialize":
		version := protocolVersion
		if asked, ok := params["protocolVersion"].(string); ok && hasString(supportedProtocolVersions[:], asked) {
			version = asked
		}
		reply.Result = map[string]any{
			"protocolVersion": version,
			"serverInfo":      serverInfo(),
			"capabilities":    capabilities(),
			"instructions":    instructions,
		}
	case "notifications/initialized", "initialized":
		return response{}, false
	case "server/discover":
		reply.Result = map[string]any{
			"supportedVersions": supportedVersions(),
			"capabilities":      capabilities(),
			"instructions":      instructions,
		}
	case "ping":
		reply.Result = map[string]any{}
	case "tools/list":
		reply.Result = map[string]any{"tools": tools()}
	case "tools/call":
		var call struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &call); err != nil {
			reply.Error = &rpcError{Code: -32602, Message: "tools/call needs name and arguments"}
			break
		}
		result, err := callTool(call.Name, call.Arguments, log)
		if err != nil {
			// A tool that fails answers with content and structured failure metadata, not a protocol
			// error: the agent can read why and what to try next.
			reply.Result = failedToolResult(err.Error(), callArguments(call.Arguments))
			break
		}
		reply.Result = toolResult(call.Name, result)
	case "prompts/list":
		reply.Result = promptList()
	case "prompts/get":
		name, _ := params["name"].(string)
		arguments, _ := params["arguments"].(map[string]any)
		prompt, err := promptGet(name, arguments)
		if err != nil {
			reply.Error = &rpcError{Code: -32602, Message: err.Error()}
			break
		}
		reply.Result = prompt
	case "skills/list":
		reply.Result = fresh(map[string]any{"skills": []map[string]any{skillEntry()}})
	case "skills/get":
		uri, _ := params["uri"].(string)
		skill, ok := skillByURI(uri)
		if !ok {
			reply.Error = &rpcError{Code: -32602, Message: fmt.Sprintf("no skill at `%s`", uri)}
			break
		}
		reply.Result = fresh(map[string]any{"skill": skill})
	case "resources/list":
		reply.Result = map[string]any{"resources": resourceList()}
	case "resources/read":
		uri, _ := params["uri"].(string)
		text, ok := resourceText(uri)
		if !ok {
			code := -32002
			if stateless {
				code = -32602
			}
			reply.Error = &rpcError{Code: code, Message: fmt.Sprintf("resource not found: `%s`", uri)}
			break
		}
		reply.Result = fresh(map[string]any{"contents": []map[string]any{
			{"uri": uri, "mimeType": "text/markdown", "text": text},
		}})
	default:
		if len(req.ID) == 0 {
			return response{}, false
		}
		reply.Error = &rpcError{Code: -32601, Message: fmt.Sprintf("unknown method `%s`", req.Method)}
	}
	if stateless && reply.Error == nil {
		if result, ok := reply.Result.(map[string]any); ok {
			statelessResult(req.Method, result)
		}
	}
	return reply, true
}

// hasVersionMeta reports whether _meta names a protocol version at all, whatever its type: its
// presence marks the request as stateless, and statelessRefusal says what is wrong with it.
func hasVersionMeta(meta map[string]any) bool {
	_, ok := meta[versionMetaKey]
	return ok
}

func hasString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// toolResult is the tools/call result for a tool that ran. JSON output becomes structuredContent as
// well as text. A tool with a verdict says pass or fail in the structured result; a failed verdict
// sets isError, as upstream does, so a client that only checks isError still sees a failed gate.
func toolResult(name, text string) map[string]any {
	result := map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
	var value any
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return result
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return result
	}
	object, isObject := value.(map[string]any)
	if isObject {
		if failed, hasVerdict := verdictFailed(name, object); hasVerdict {
			verdict := "pass"
			if failed {
				verdict = "fail"
			} else if name == "go" && object["stage"] == "waiting_for_port" {
				verdict = "pending"
			}
			object["verdict"] = verdict
			object["ok"] = !failed
			if raw, err := json.MarshalIndent(object, "", "  "); err == nil {
				text = string(raw)
				result["content"] = []map[string]any{{"type": "text", "text": text}}
			}
			result["isError"] = failed
		}
	}
	// A tool held to the delivery budget sends the compact JSON the budget measured, so pretty
	// printing cannot push an accepted result over the model's context limit.
	if delivery.HasSummary(name) || name == "result" {
		if raw, err := json.Marshal(value); err == nil {
			text = string(raw)
			result["content"] = []map[string]any{{"type": "text", "text": text}}
		}
	}
	result["structuredContent"] = value
	return result
}

// numberValue reads a JSON number decoded with UseNumber (or a plain float64).
func numberValue(value any) (float64, bool) {
	switch number := value.(type) {
	case json.Number:
		parsed, err := number.Float64()
		return parsed, err == nil
	case float64:
		return number, true
	case int:
		return float64(number), true
	default:
		return 0, false
	}
}

// verdictFailed reports whether a tool with a verdict said no. A missing verdict field leaves the
// tool without one: only the tools whose answers carry these fields are judged.
func verdictFailed(name string, object map[string]any) (failed, hasVerdict bool) {
	switch name {
	case "gate", "mutate":
		passed, ok := object["passed"].(bool)
		if !ok {
			return false, false
		}
		return !passed, true
	case "diff":
		failed := false
		if count, ok := numberValue(object["failed"]); ok && count > 0 {
			failed = true
		}
		if batches, ok := object["batches"].([]any); ok {
			for _, raw := range batches {
				batch, _ := raw.(map[string]any)
				if _, errText := batch["error"].(string); errText {
					failed = true
				}
				for _, key := range []string{"failed", "rank_failed"} {
					if count, ok := numberValue(batch[key]); ok && count > 0 {
						failed = true
					}
				}
			}
		}
		if recording, ok := object["recording"].(map[string]any); ok {
			if problems, ok := recording["problems"].([]any); ok && len(problems) > 0 {
				failed = true
			}
		}
		if passed, ok := object["passed"].(bool); ok && !passed {
			failed = true
		}
		return failed, true
	case "fuzz":
		if count, ok := numberValue(object["failed"]); ok {
			return count > 0, true
		}
		// Older results carried only the mismatch list; keep that shape working.
		if raw, ok := object["mismatches"]; ok {
			mismatches, _ := raw.([]any)
			return len(mismatches) > 0, true
		}
		return false, true
	case "selftest":
		return object["passed"] == false, true
	case "spec_check":
		return object["done"] == false, true
	case "app_front_door", "app_wire":
		// Replay outcomes use `failures` (library) or `failed` (CLI/HTTP check);
		// the generated scaffold puts its replay under `check`. Any nonempty
		// failure list, or a pass count below its total, is a failed verdict.
		for _, key := range []string{"replay", "check"} {
			result, _ := object[key].(map[string]any)
			for _, list := range []string{"failures", "failed"} {
				if failures, ok := result[list].([]any); ok && len(failures) > 0 {
					return true, true
				}
			}
			if passed, ok := numberValue(result["passed"]); ok {
				for _, total := range []string{"cases", "total"} {
					if count, ok := numberValue(result[total]); ok && passed < count {
						return true, true
					}
				}
			}
		}
		return false, true
	case "app_replay":
		failures, _ := object["failures"].([]any)
		return len(failures) > 0, true
	case "app_lift":
		return object["lifted"] == false, true
	case "app_drift":
		return object["drifted"] == true, true
	case "go":
		stage, _ := object["stage"].(string)
		return stage == "mismatch" || stage == "gate_failed" || stage == "slower" || stage == "thin", true
	}
	return false, false
}

// callArguments recovers the argument object for failure metadata. Malformed arguments are already
// reported as an error by callTool, so no further error is needed here.
func callArguments(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil
	}
	return args
}

// failedToolResult is the tools/call result for a tool that could not run. The content keeps the
// original diagnostic; structuredContent classifies it with a stable code and, when known, the
// next command to run.
func failedToolResult(text string, args map[string]any) map[string]any {
	result := map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": true,
	}
	structured := map[string]any{"message": text}
	code, retryable, next := classifyToolFailure(text)
	structured["code"] = code
	structured["retryable"] = retryable
	structured["next"] = nil
	if next != "" {
		path := "<crate>"
		for _, key := range []string{"crate", "repo", "root"} {
			if value, ok := args[key].(string); ok && value != "" {
				path = value
				break
			}
		}
		structured["next"] = strings.ReplaceAll(next, "{path}", path)
	}
	result["structuredContent"] = structured
	return result
}

// classifyToolFailure maps the diagnostics this Go implementation emits to the stable failure
// vocabulary upstream exposes. Specific rules come first; anything unrecognised stays "failed".
func classifyToolFailure(text string) (code string, retryable bool, next string) {
	switch {
	case isInvalidArguments(text):
		return "invalid_arguments", false, ""
	case strings.HasPrefix(text, "obligations_open:"):
		return "obligations_open", false, "call obligations_check and settle the blockers"
	case strings.HasPrefix(text, "unknown tool"):
		return "unknown_tool", false, "call tools/list for the tool names"
	case strings.Contains(text, "no recorded cases") ||
		strings.Contains(text, "no cases.jsonl") ||
		strings.Contains(text, "no cases to compare") ||
		strings.Contains(text, "no cases to time"):
		return "no_recording", false, "golang-anything record {path}"
	case strings.HasPrefix(text, "no kept result") || strings.HasPrefix(text, "the kept result"):
		return "result_not_kept", false, "Run the tool that gave the result id again, or call it with `detail: \"complete\"` for everything at once."
	case strings.Contains(text, "cases.jsonl changed since record") ||
		strings.Contains(text, "stale recording") ||
		strings.Contains(text, "stale cases") ||
		strings.Contains(text, "stale coverage") ||
		strings.Contains(text, "fingerprint mismatch"):
		return "stale_recording", false, "golang-anything record {path}"
	case strings.Contains(text, "has no cmd/portctl yet") ||
		strings.Contains(text, "has no answer.go yet") ||
		strings.Contains(text, "has no index.cjs yet") ||
		strings.Contains(text, "run `golang-anything bridge"):
		return "not_bridged", false, "golang-anything bridge {path}"
	case strings.Contains(text, "building the port:") ||
		(strings.Contains(text, "go build") && strings.Contains(text, "failed")):
		return "build_failed", false, "fix the compiler errors in the message, then golang-anything build {path}"
	case strings.Contains(text, "check the workload command ("):
		return "program_not_found", false, ""
	case strings.Contains(text, "` not found") && strings.Contains(text, "golang-anything doctor"):
		return "missing_tool", false, "golang-anything doctor"
	case strings.Contains(text, "still running after"):
		return "timed_out", true, "retry; if it times out again, check the workload timeout"
	case strings.Contains(text, "recorded cases match") && strings.Contains(text, "switch it on once they all do"):
		return "cases_mismatch", false, "golang-anything diff {path}"
	case strings.HasPrefix(text, "no folder") || strings.Contains(text, "No such file or directory"):
		return "not_found", false, ""
	default:
		return "failed", false, ""
	}
}

func isInvalidArguments(text string) bool {
	if strings.HasPrefix(text, "invalid arguments:") || strings.HasPrefix(text, "arguments must be an object") {
		return true
	}
	for _, prefix := range []string{"`detail` must be", "`match`", "`pointer` must be", "`offset` must", "`limit` must", "`id` must be"} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	for _, name := range []string{"analyze", "obligations", "map", "diff", "gate", "record", "fuzz", "doctor", "check", "bench", "enable", "disable", "clean", "refresh", "profile", "result"} {
		if strings.HasPrefix(text, name+" needs `") {
			return true
		}
	}
	return false
}

// manifestUnitOf reads the unit a crate was bridged from, the way the record CLI does
// when no unit is given.
func manifestUnitOf(crateDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return "", err
	}
	var manifest struct {
		Unit string `json:"unit"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return "", err
	}
	if manifest.Unit == "" {
		return "", fmt.Errorf("golang-anything.json names no unit")
	}
	return manifest.Unit, nil
}

// validateToolCombinations refuses the argument combinations upstream refuses, so a caller
// gets invalid_arguments before any work starts instead of a silently ignored option.
func validateToolCombinations(name string, args map[string]any) error {
	present := func(key string) bool {
		_, ok := args[key]
		return ok
	}
	switch name {
	case "refresh":
		if present("batch") && len(argStrings(args, "no_batch")) > 0 {
			return fmt.Errorf("invalid arguments: `batch` and `no_batch` cannot be given together")
		}
	case "enable":
		if argBool(args, "partial", false) && (argBool(args, "force", false) || len(argStrings(args, "only")) > 0) {
			return fmt.Errorf("invalid arguments: `partial` cannot be combined with `only` or `force`")
		}
	case "record":
		if argString(args, "device") != "" && argString(args, "profile") != "android" {
			return fmt.Errorf("invalid arguments: `device` needs profile `android`")
		}
		if argBool(args, "sandbox", false) && len(argStrings(args, "test_command")) > 0 {
			return fmt.Errorf("invalid arguments: `sandbox` does not combine with `test_command`")
		}
		if count, ok := argInt(args, "count"); ok && count == 0 && argString(args, "inputs") == "" && len(argStrings(args, "test_command")) == 0 {
			return fmt.Errorf("invalid arguments: `count` must be at least 1 unless `inputs` or `test_command` gives the cases, not 0")
		}
		if allowed, ok := argInt(args, "allow_dropped"); ok && allowed < 0 {
			return fmt.Errorf("invalid arguments: `allow_dropped` must be 0 or more")
		}
	case "diff":
		if argBool(args, "write_known_failures", false) && argBool(args, "prune_known_failures", false) {
			return fmt.Errorf("invalid arguments: `write_known_failures` and `prune_known_failures`: pick one")
		}
		if present("show") && argString(args, "group") == "" {
			return fmt.Errorf("invalid arguments: `show` needs `group`")
		}
		if (argString(args, "device") != "" || argString(args, "jni_libs") != "") && argString(args, "profile") != "android" {
			return fmt.Errorf("invalid arguments: `device` and `jni_libs` need profile `android`")
		}
		if argString(args, "profile") == "android" && (len(argStrings(args, "fn")) > 0 || argString(args, "group") != "") {
			return fmt.Errorf("invalid arguments: `fn` and `group` need profile `host`")
		}
	case "build":
		if argString(args, "profile") != "android" && (present("abi") || present("api") || argString(args, "ndk") != "" || argString(args, "jni_libs") != "") {
			return fmt.Errorf("invalid arguments: `abi`, `api`, `ndk` and `jni_libs` need profile `android`")
		}
	case "profile":
		pprof := argString(args, "pprof")
		command := argStrings(args, "command")
		if pprof != "" && len(command) > 0 {
			return fmt.Errorf("invalid arguments: `pprof` cannot be combined with `command`. Give one or the other.")
		}
		if pprof == "" && argString(args, "strip_prefix") != "" {
			return fmt.Errorf("invalid arguments: `strip_prefix` needs `pprof`")
		}
		if pprof == "-" {
			return fmt.Errorf("invalid arguments: `pprof` must be a file path. MCP uses stdin for JSON-RPC. Use the CLI to import from stdin.")
		}
	case "fuzz":
		if cases, ok := argInt(args, "cases"); ok && cases == 0 {
			return fmt.Errorf("invalid arguments: `cases` must be at least 1, not 0")
		}
	case "bench":
		if argString(args, "batch_sweep") != "" && (argBool(args, "explain", false) || argBool(args, "counts", false) || argBool(args, "instructions", false) || argBool(args, "baseline", false)) {
			return fmt.Errorf("invalid arguments: batch_sweep cannot be combined with explain, counts, instructions or baseline")
		}
		if argString(args, "batch_sizes") != "" && argString(args, "batch_sweep") == "" {
			return fmt.Errorf("invalid arguments: `batch_sizes` requires `batch_sweep`")
		}
	case "go":
		if rounds, ok := argInt(args, "rounds"); ok && rounds < 1 {
			return fmt.Errorf("invalid arguments: `rounds` must be at least 1, not %d", rounds)
		}
		if present("rounds") && argString(args, "agent") == "" {
			return fmt.Errorf("invalid arguments: `rounds` needs `agent`")
		}
	case "report":
		if minMS, ok := argInt(args, "min_ms"); ok && minMS < 1 {
			return fmt.Errorf("invalid arguments: `min_ms` must be at least 1, not %d", minMS)
		}
	}
	return nil
}

// toolNamed finds a tool in the catalog. Unknown names are rejected before arguments are parsed,
// matching upstream: the name is the first thing wrong with the call.
func toolNamed(name string) (tool, bool) {
	for _, entry := range tools() {
		if entry.Name == name {
			return entry, true
		}
	}
	return tool{}, false
}

// validateToolArguments enforces the inputSchema the server advertises. Required strings may
// not be blank, and declared scalar, array and object shapes (including a schema-valued
// additionalProperties such as result.match) are checked recursively. Extra top-level fields
// stay allowed unless the schema says additionalProperties: false.
func validateToolArguments(name string, args map[string]any, spec tool) error {
	return validateSchemaValue(name, "", args, spec.InputSchema, true)
}

func validateSchemaValue(name, path string, value any, schema map[string]any, top bool) error {
	switch {
	case schema["type"] != nil:
		if !jsonValueHasType(value, schema["type"]) {
			return invalidSchemaType(name, path, schema["type"], value)
		}
	case len(schema) > 0 && value != nil:
		// A schema without an explicit type (for example an enum-only or object-only
		// fragment) still gets the structural checks below.
	}
	if enum, ok := schema["enum"]; ok && !jsonValueInEnum(value, enum) {
		return fmt.Errorf("invalid arguments: %s: `%s` is not one of the allowed values", name, displayPath(path))
	}
	if minimum, ok := schemaNumber(schema["minimum"]); ok {
		if number, numeric := valueNumber(value); numeric && number < minimum {
			return fmt.Errorf("invalid arguments: %s: `%s` must be at least %v", name, displayPath(path), minimum)
		}
	}
	if maximum, ok := schemaNumber(schema["maximum"]); ok {
		if number, numeric := valueNumber(value); numeric && number > maximum {
			return fmt.Errorf("invalid arguments: %s: `%s` must be at most %v", name, displayPath(path), maximum)
		}
	}
	object, isObject := value.(map[string]any)
	if typeName, _ := schema["type"].(string); typeName == "object" || schema["properties"] != nil || schema["additionalProperties"] != nil || isObject {
		if value == nil {
			return nil
		}
		if !isObject {
			return invalidSchemaType(name, path, "object", value)
		}
		properties, _ := schema["properties"].(map[string]any)
		for _, key := range schemaRequired(schema) {
			raw, present := object[key]
			if !present || raw == nil {
				if top {
					return fmt.Errorf("invalid arguments: %s needs `%s`", name, key)
				}
				return fmt.Errorf("invalid arguments: %s: `%s` needs `%s`", name, displayPath(path), key)
			}
			if text, blank := raw.(string); blank && strings.TrimSpace(text) == "" {
				return fmt.Errorf("invalid arguments: %s: `%s` needs a nonempty string", name, joinPointer(path, key))
			}
			if property, ok := properties[key].(map[string]any); ok {
				// Required properties were checked above; null in an optional declared property
				// means the caller left it out. Array items and additional properties stay strict.
				if raw == nil {
					continue
				}
				if err := validateSchemaValue(name, joinPointer(path, key), raw, property, false); err != nil {
					return err
				}
			}
		}
		keys := make([]string, 0, len(object))
		for key := range object {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			raw := object[key]
			if raw == nil {
				continue
			}
			if property, ok := properties[key].(map[string]any); ok {
				if err := validateSchemaValue(name, joinPointer(path, key), raw, property, false); err != nil {
					return err
				}
				continue
			}
			switch additional := schema["additionalProperties"].(type) {
			case bool:
				if !additional {
					return fmt.Errorf("invalid arguments: %s: `%s` is not allowed", name, joinPointer(path, key))
				}
			case map[string]any:
				if err := validateSchemaValue(name, joinPointer(path, key), raw, additional, false); err != nil {
					return err
				}
			}
		}
	}
	if items, ok := schema["items"].(map[string]any); ok {
		if list, isList := value.([]any); isList {
			if min, ok := schemaInt(schema["minItems"]); ok && len(list) < min {
				return fmt.Errorf("invalid arguments: %s: `%s` needs at least %d item(s)", name, displayPath(path), min)
			}
			for i, item := range list {
				if err := validateSchemaValue(name, joinPointer(path, fmt.Sprintf("%d", i)), item, items, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func invalidSchemaType(name, path string, want any, got any) error {
	label := jsonTypeName(got)
	if top := path == ""; top {
		return fmt.Errorf("invalid arguments: %s needs %s", name, schemaTypeDescription(want))
	}
	return fmt.Errorf("invalid arguments: %s: `%s` needs %s, not %s", name, displayPath(path), schemaTypeDescription(want), label)
}

func schemaTypeDescription(want any) string {
	switch value := want.(type) {
	case string:
		switch value {
		case "string":
			return "a string"
		case "boolean":
			return "a boolean"
		case "integer":
			return "a non-negative integer"
		case "number":
			return "a number"
		case "array":
			return "an array"
		case "object":
			return "an object"
		default:
			return value
		}
	case []string:
		return strings.Join(value, " or ")
	case []any:
		parts := make([]string, 0, len(value))
		for _, item := range value {
			parts = append(parts, fmt.Sprint(item))
		}
		return strings.Join(parts, " or ")
	default:
		return fmt.Sprint(value)
	}
}

func jsonTypeName(value any) string {
	switch value.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64, float32, int, int64, uint, uint64, json.Number:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return fmt.Sprintf("%T", value)
	}
}

func jsonValueHasType(value any, want any) bool {
	types := schemaTypeList(want)
	if len(types) == 0 {
		return true
	}
	for _, typ := range types {
		switch typ {
		case "null":
			if value == nil {
				return true
			}
		case "string":
			if _, ok := value.(string); ok {
				return true
			}
		case "boolean":
			if _, ok := value.(bool); ok {
				return true
			}
		case "integer":
			if number, ok := valueNumber(value); ok && math.Trunc(number) == number &&
				math.Abs(number) <= maxExactInteger {
				return true
			}
		case "number":
			if _, ok := valueNumber(value); ok {
				return true
			}
		case "array":
			if _, ok := value.([]any); ok {
				return true
			}
		case "object":
			if _, ok := value.(map[string]any); ok {
				return true
			}
		}
	}
	return false
}

func schemaTypeList(want any) []string {
	switch value := want.(type) {
	case string:
		return []string{value}
	case []string:
		return value
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

func schemaRequired(schema map[string]any) []string {
	switch value := schema["required"].(type) {
	case []string:
		return value
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

func schemaNumber(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, !math.IsNaN(number)
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int64:
		return float64(number), true
	case json.Number:
		parsed, err := number.Float64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

func schemaInt(value any) (int, bool) {
	number, ok := schemaNumber(value)
	if !ok || math.Trunc(number) != number {
		return 0, false
	}
	return int(number), true
}

func valueNumber(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, !math.IsNaN(number)
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int64:
		return float64(number), true
	case json.Number:
		parsed, err := number.Float64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

func jsonValueInEnum(value any, enum any) bool {
	switch allowed := enum.(type) {
	case []string:
		text, ok := value.(string)
		return ok && hasString(allowed, text)
	case []any:
		for _, candidate := range allowed {
			if fmt.Sprint(candidate) == fmt.Sprint(value) && jsonTypeName(candidate) == jsonTypeName(value) {
				return true
			}
		}
	}
	return true
}

func joinPointer(path, key string) string {
	if path == "" {
		return "/" + key
	}
	return path + "/" + key
}

func displayPath(path string) string {
	if path == "" {
		return "arguments"
	}
	return strings.TrimPrefix(path, "/")
}

// maxExactInteger is the largest integer every IEEE-754 double represents exactly.
const maxExactInteger = float64(1<<53 - 1)

// callTool runs one tool and answers text: JSON for a plan, a verdict sentence for the gate.
// commands holds the tools the CLI implements. main fills it, so the tool and the command are the same
// code: `golang-anything check` and tools/call "check" cannot drift apart.
var commands map[string]func(map[string]any) (string, error)

// SetCommands installs the delegated tools.
func SetCommands(m map[string]func(map[string]any) (string, error)) { commands = m }

func callTool(name string, raw json.RawMessage, log io.Writer) (string, error) {
	spec, ok := toolNamed(name)
	if !ok {
		return "", fmt.Errorf("unknown tool `%s`", name)
	}
	var args map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", fmt.Errorf("arguments must be an object: %w", err)
		}
	}
	if err := validateToolArguments(name, args, spec); err != nil {
		return "", err
	}
	// An optional argument sent as null means "not given", as it does upstream.
	for key, value := range args {
		if value == nil {
			delete(args, key)
		}
	}
	if err := validateToolCombinations(name, args); err != nil {
		return "", err
	}
	get := func(key string) string {
		if v, ok := args[key].(string); ok {
			return v
		}
		return ""
	}
	getNum := func(key string, fallback int) int {
		if v, ok := args[key].(float64); ok {
			return int(v)
		}
		return fallback
	}
	getBool := func(key string) bool {
		v, _ := args[key].(bool)
		return v
	}
	repoArg := func() string {
		if value := get("repo"); value != "" {
			return value
		}
		return get("root")
	}
	switch name {
	case "analyze":
		repo := repoArg()
		if repo == "" {
			return "", fmt.Errorf("analyze needs `repo` or `root`")
		}
		detail := delivery.DetailAuto
		if rawDetail, present := args["detail"]; present {
			text, _ := rawDetail.(string)
			parsed, err := delivery.ParseDetail(text)
			if err != nil {
				return "", err
			}
			detail = parsed
		}
		rep, err := analyze.Run(repo)
		if err != nil {
			return "", err
		}
		if err := analyze.FilterScope(rep, get("lang"), argStrings(args, "package"), argStrings(args, "include"), argStrings(args, "exclude")); err != nil {
			return "", fmt.Errorf("invalid arguments: %w", err)
		}
		if getBool("whole_app") {
			rep.WholeApp = analyze.PlanWholeApp(repo, rep)
		}
		delivered, err := delivery.Deliver("analyze", rep, detail, delivery.BudgetFromEnv())
		if err != nil {
			return "", err
		}
		return jsonText(delivered)
	case "obligations":
		repo := repoArg()
		if repo == "" {
			return "", fmt.Errorf("obligations needs `repo` or `root`")
		}
		detail := delivery.DetailAuto
		if rawDetail, present := args["detail"]; present {
			text, _ := rawDetail.(string)
			parsed, err := delivery.ParseDetail(text)
			if err != nil {
				return "", err
			}
			detail = parsed
		}
		var lang *obligations.Language
		if text := get("lang"); text != "" {
			parsed := obligations.Language(text)
			lang = &parsed
		}
		ledger, err := obligations.BuildFor(repo, lang)
		if err != nil {
			return "", err
		}
		var answer any = ledger
		if getBool("evidence") {
			evidence, err := obligations.EvidenceFor(repo, ledger)
			if err != nil {
				return "", err
			}
			answer = evidence
		}
		delivered, err := delivery.Deliver("obligations", answer, detail, delivery.BudgetFromEnv())
		if err != nil {
			return "", err
		}
		return jsonText(delivered)
	case "map":
		repo := repoArg()
		if repo == "" {
			return "", fmt.Errorf("map needs `repo` or `root`")
		}
		text, err := mapdoc.Run(repo)
		if err != nil {
			return "", err
		}
		return text, nil
	case "diff":
		crate := get("crate")
		if crate == "" {
			return "", fmt.Errorf("diff needs `crate`")
		}
		shown := getNum("shown", 10)
		if value, present := args["show"]; present {
			if number, ok := value.(float64); ok {
				shown = int(number)
			}
		}
		if argBool(args, "all", false) {
			shown = 1 << 20
		}
		tolerance, err := floatTolerance(args)
		if err != nil {
			return "", err
		}
		out, err := diff.Run(diff.Options{
			CrateDir: crate, Shown: shown, Tolerance: tolerance,
			Messages: getBool("messages"), Functions: argStrings(args, "fn"),
		})
		if err != nil {
			return "", err
		}
		return jsonText(map[string]any{
			"cases": out.Cases, "matched": out.Matched, "passed": out.Passed(),
			"failed":  out.Cases - out.Matched,
			"missing": out.Missing, "mismatches": out.Mismatch,
		})
	case "gate":
		crate := get("crate")
		if crate == "" {
			return "", fmt.Errorf("gate needs `crate`")
		}
		out, err := diff.Run(diff.Options{CrateDir: crate, Shown: 5})
		if err != nil {
			return "", err
		}
		throws, blocked, err := manifestChecks(crate)
		if err != nil {
			return "", err
		}
		checks := diff.Check(out, throws, blocked)
		reasons := checks.Failed(out.Matched, out.Cases)
		return jsonText(map[string]any{
			"cases": out.Cases, "matched": out.Matched, "passed": len(reasons) == 0 && out.Cases > 0,
			"reasons": reasons, "blocked": blocked,
		})
	case "record":
		crate, unit := get("crate"), get("unit")
		if crate == "" {
			return "", fmt.Errorf("record needs `crate`")
		}
		if unit == "" {
			manifestUnit, err := manifestUnitOf(crate)
			if err != nil {
				return "", fmt.Errorf("record needs `unit` or a crate with golang-anything.json: %w", err)
			}
			unit = manifestUnit
		}
		u, err := unitOf(crate, unit)
		if err != nil {
			return "", err
		}
		count := getNum("count", 200)
		opts := recordOptions(args, crate, u)
		sum, err := recordCases(crate, u, count, opts)
		if err != nil {
			return "", err
		}
		return jsonText(sum)
	case "fuzz":
		crate := get("crate")
		if crate == "" {
			return "", fmt.Errorf("fuzz needs `crate`")
		}
		options := fuzzOptions(args)
		res, err := fuzz.Run(options)
		if err != nil {
			return "", err
		}
		result := map[string]any{
			"seed": res.Seed, "rounds": res.Rounds, "calls": res.Calls, "matched": res.Matched,
			"failed": len(res.Mismatch), "mismatches": res.Mismatch, "kept": res.Kept,
		}
		if res.Journal != nil {
			result["journal"] = res.Journal
		}
		if res.Skipped > 0 {
			result["skipped"] = res.Skipped
		}
		if res.Nondeterministic > 0 {
			result["nondeterministic"] = res.Nondeterministic
		}
		if res.Dropped > 0 {
			result["dropped"] = res.Dropped
		}
		return jsonText(result)
	case "profile":
		repo := repoArg()
		if repo == "" {
			return "", fmt.Errorf("profile needs `repo` or `root` and `command`")
		}
		var command []string
		switch value := args["command"].(type) {
		case string:
			command = strings.Fields(value)
		case []any:
			for _, item := range value {
				text, ok := item.(string)
				if !ok {
					return "", fmt.Errorf("profile command arguments must be strings")
				}
				command = append(command, text)
			}
		}
		if pprof := get("pprof"); pprof != "" {
			rep, err := profile.Import(profile.ImportOptions{
				Repo: repo, Path: pprof, Language: get("lang"), StripPrefix: get("strip_prefix"), Top: getNum("top", 12),
			})
			if err != nil {
				return "", err
			}
			return jsonText(rep)
		}
		if len(command) == 0 {
			return "", fmt.Errorf("invalid arguments: `command` must be a nonempty array when `pprof` is absent")
		}
		rep, err := profile.Run(profile.Options{
			Repo: repo, Command: command, Top: getNum("top", 12),
		})
		if err != nil {
			return "", err
		}
		return jsonText(rep)
	case "result":
		var matches []delivery.Match
		if rawMatch, present := args["match"]; present {
			fields, ok := rawMatch.(map[string]any)
			if !ok {
				return "", fmt.Errorf("`match` must be an object of field values, not %T", rawMatch)
			}
			keys := make([]string, 0, len(fields))
			for key := range fields {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				value, err := delivery.MatchValue(fields[key])
				if err != nil {
					return "", fmt.Errorf("`match` value for `%s`: %w", key, err)
				}
				matches = append(matches, delivery.Match{Field: key, Value: value})
			}
		}
		var limit *int
		if _, present := args["limit"]; present {
			value := getNum("limit", 0)
			if value < 1 {
				return "", fmt.Errorf("`limit` must be at least 1, not %d", value)
			}
			limit = &value
		}
		selected, err := delivery.SelectCached(delivery.Select{
			ID: get("id"), Pointer: get("pointer"), Matches: matches, Offset: getNum("offset", 0), Limit: limit,
		}, delivery.BudgetFromEnv())
		if err != nil {
			return "", err
		}
		return jsonText(selected)
	}
	// Whole-app, front-door and remaining workflow tools have their own handlers here; the
	// command-backed tools below stay delegated to the CLI implementation.
	if text, handled, err := callRemainingTool(name, args); handled {
		return text, err
	}
	// A tool the CLI already implements runs through it: the two front ends share one implementation, so a
	// fix in `check` cannot land in the command and miss the tool.
	if run, ok := commands[name]; ok {
		out, err := run(args)
		if err != nil {
			return "", err
		}
		return out, nil
	}
	return "", fmt.Errorf("unknown tool `%s`", name)
}

// unitOf finds the unit a crate ports, by id, through the plan of the repository above it.
func unitOf(crateDir, id string) (analyze.Unit, error) {
	rep, err := analyze.Run(planRoot(crateDir, id))
	if err != nil {
		return analyze.Unit{}, err
	}
	for _, u := range rep.Units {
		if u.ID == id {
			return u, nil
		}
	}
	return analyze.Unit{}, fmt.Errorf("no unit %q in the plan", id)
}

// recordCases is the record step, kept here so the tool and the CLI cannot drift apart.
// The count argument remains the tool's documented knob; the recorder's generated
// input set is fixed, while inputs, test_command, timeout and pin_clock are passed
// through to the recorder options upstream exposes.
func recordCases(crateDir string, u analyze.Unit, count int, opts record.Options) (map[string]any, error) {
	opts.CrateDir, opts.Unit, opts.Count = crateDir, u, count
	sum, err := record.Run(opts)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"cases": sum.Cases, "functions": sum.Functions, "throw_paths": sum.Throws}
	if sum.Fingerprint != "" {
		result["fingerprint"] = sum.Fingerprint
	}
	if len(sum.Untested) > 0 {
		result["untested"] = sum.Untested
	}
	if sum.Generated > 0 || sum.Dropped > 0 {
		result["generated"] = sum.Generated
		result["dropped"] = sum.Dropped
	}
	if sum.Inapplicable > 0 {
		result["inapplicable"] = sum.Inapplicable
	}
	return result, nil
}

// recordOptions wires the record options the Go recorder supports. The
// remaining upstream options stay accepted by the schema and are left to the
// recorder's saved settings.
func recordOptions(args map[string]any, crate string, u analyze.Unit) record.Options {
	opts := record.Options{
		CrateDir: crate, Unit: u, Inputs: argString(args, "inputs"),
		TestCommand: argStrings(args, "test_command"), PinClock: argBool(args, "pin_clock", false),
		Sandbox: argBool(args, "sandbox", false),
		Module:  argString(args, "module"), ResolveFrom: argString(args, "resolve_from"),
		NodeArgs: argStrings(args, "node_args"),
	}
	if count, ok := argInt(args, "count"); ok {
		opts.Count = count
	}
	if allowed, ok := argInt(args, "allow_dropped"); ok {
		opts.AllowDropped = allowed
	}
	if seconds, present := argInt(args, "timeout"); present && seconds > 0 {
		opts.Timeout = time.Duration(seconds) * time.Second
	}
	return opts
}

// fuzzOptions reads both this server's count/seed options and upstream's
// cases/time/keep/generator/journal names. `keep` accepts the old boolean and
// the upstream enum string; "all" and "mismatches" both turn keeping on.
func fuzzOptions(args map[string]any) fuzz.Options {
	count := 50
	if value, ok := argInt(args, "count"); ok {
		count = value
	}
	if value, ok := argInt(args, "cases"); ok {
		count = value
	}
	keep, keepAll := false, false
	switch value := args["keep"].(type) {
	case bool:
		keep = value
	case string:
		keep = value == "mismatches" || value == "all"
		keepAll = value == "all"
	}
	seed, _ := argInt(args, "seed")
	options := fuzz.Options{
		CrateDir: argString(args, "crate"), Count: count, Seed: int64(seed), Keep: keep,
		KeepAll: keepAll, ResolveFrom: argString(args, "resolve_from"), NodeArgs: argStrings(args, "node_args"),
		Journal: argString(args, "journal"), Sandbox: argBool(args, "sandbox", false),
	}
	if states, ok := argInt(args, "explore_states"); ok {
		options.ExploreStates = states
	}
	if depth, ok := argInt(args, "explore_depth"); ok {
		options.ExploreDepth = depth
	}
	if seconds, ok := args["time"].(float64); ok && seconds > 0 {
		options.TimeBudget = time.Duration(seconds * float64(time.Second))
	}
	if generator := argString(args, "generator"); generator != "" {
		options.Generator = strings.Fields(generator)
	}
	return options
}

// floatTolerance reads diff's float_tolerance and the allow_large_tolerance gate.
func floatTolerance(args map[string]any) (float64, error) {
	value, present := args["float_tolerance"]
	if !present {
		return 0, nil
	}
	number, ok := value.(float64)
	if !ok {
		return 0, fmt.Errorf("invalid arguments: `float_tolerance` must be a number")
	}
	if number < 0 {
		return 0, fmt.Errorf("invalid arguments: `float_tolerance` must be at least 0")
	}
	allowed, _ := args["allow_large_tolerance"].(bool)
	if number > 1e-6 && !allowed {
		return 0, fmt.Errorf("invalid arguments: `float_tolerance` above 1e-6 needs `allow_large_tolerance`")
	}
	return number, nil
}

// planRoot walks up from the crate until the unit's file is under a parent.
func planRoot(crateDir, rel string) string {
	dir, err := filepath.Abs(crateDir)
	if err != nil {
		return crateDir
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Dir(crateDir)
		}
		dir = parent
	}
}

// manifestChecks reads the throw counts and the blocked exports the gate needs.
func manifestChecks(crateDir string) (map[string]int, map[string]string, error) {
	raw, err := os.ReadFile(filepath.Join(crateDir, "golang-anything.json"))
	if err != nil {
		return nil, nil, err
	}
	var m struct {
		Exports []struct {
			Name       string `json:"name"`
			ThrowLines []int  `json:"throw_lines"`
			Blocked    string `json:"blocked"`
		} `json:"exports"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, err
	}
	throws := map[string]int{}
	blocked := map[string]string{}
	for _, e := range m.Exports {
		throws[e.Name] = len(e.ThrowLines)
		if e.Blocked != "" {
			blocked[e.Name] = e.Blocked
		}
	}
	return throws, blocked, nil
}

func jsonText(v any) (string, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b), nil
}
