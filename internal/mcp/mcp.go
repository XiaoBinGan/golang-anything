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
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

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
var supportedProtocolVersions = []string{protocolVersion, "2025-03-26", "2024-11-05"}

// supportedVersions is every revision the server speaks, the stateless one first.
func supportedVersions() []string {
	return append([]string{statelessProtocolVersion}, supportedProtocolVersions...)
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
var toolMetas = map[string]toolMeta{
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
	"bridge":                {title: "Generate Go bridge"},
	"build":                 {title: "Build Go port", idempotent: true, openWorld: true, openWorldNote: "Runs go build and builds the generated driver"},
	"go":                    {title: "Port the hot path end to end", destructive: true, openWorld: true, openWorldNote: "Profiles the workload and builds the generated port"},
	"shadow":                {title: "Generate shadow module"},
	"selftest":              {title: "Run internal selftests", idempotent: true},
	"spec_check":            {title: "Check app against spec", idempotent: true, openWorld: true, openWorldNote: "Runs the app against approved spec cases"},
	"obligations_check":     {title: "Check what blocks the lift", readOnly: true, idempotent: true},
	"obligations_fallbacks": {title: "Sort the front door's fallbacks"},
}

// annotateTools adds the title and behavior hints to the tool list in place. A tool missing
// from toolMetas stays unannotated so catalog tests catch a forgotten entry instead of a
// client silently receiving the spec defaults for destructive and open-world tools.
func annotateTools(list []tool) []tool {
	for i := range list {
		meta, ok := toolMetas[list[i].Name]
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
	return annotateTools([]tool{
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
				"unit":  str("unit id from analyze"),
				"count": integer("cases per function (default 200)"),
			}, "crate", "unit"),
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
			Description: "Generate the Go bridge for a crate made by scaffold: the stdio driver that calls " +
				"the port, the host wrappers callers use, and answer.go. Reads the crate manifest; does not " +
				"build. Answers the command's report of the files it wrote.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold, holding golang-anything.json"),
			}, "crate"),
		},
		{
			Name: "build",
			Description: "Build a scaffolded crate with go build: portctl for host use and the driver `diff` runs. " +
				"`profile: \"android\"` builds the c-shared JNI libraries for the requested ABIs instead; `fast` " +
				"also builds the c-shared bridge and N-API addon. Answers the command's build report.",
			InputSchema: obj(map[string]any{
				"crate":        str("crate folder made by scaffold"),
				"fast":         boolean("also build the in-process bridge (c-shared library and N-API addon)"),
				"node_include": str("folder holding node_api.h (found automatically when omitted)"),
				"profile":      map[string]any{"type": "string", "enum": []string{"host", "android"}, "description": "build profile: this machine or Android JNI libraries"},
				"abi": map[string]any{
					"type": "array", "items": map[string]any{"type": "string", "enum": []string{"arm64-v8a", "armeabi-v7a", "x86_64", "x86"}},
					"description": "Android ABIs to build; defaults to arm64-v8a, armeabi-v7a and x86_64",
				},
				"api":      integer("Android API level; 0 uses the default 26, which is the minimum"),
				"ndk":      str("Android NDK root; found from ANDROID_NDK_HOME or the SDK when omitted"),
				"jni_libs": str("Android JNI library output folder; defaults to <crate>/jniLibs"),
			}, "crate"),
		},
		{
			Name: "go",
			Description: "Run the Go end-to-end migration path: profile the workload, pick a portable unit (or " +
				"use `unit`), scaffold, record, synthesize, bridge, gate, build, check and report. Stops when a " +
				"step fails and answers the command's text. The profile command is required unless `unit` names " +
				"the unit to port directly.",
			InputSchema: obj(map[string]any{
				"root":    str("repository root"),
				"command": map[string]any{"type": "array", "items": str("one workload argv element"), "description": "workload command run in root, e.g. [\"go\", \"test\", \"./...\"]"},
				"unit":    str("unit id to port instead of the hottest portable unit"),
				"crate":   str("crate folder to create; defaults to <root>/go-ports/<unit>-go"),
			}, "root"),
		},
		{
			Name: "shadow",
			Description: "Generate shadow.cjs for a crate: the drop-in module runs the original and the Go port " +
				"on the same calls, returns the original's value and appends mismatches to shadow.jsonl. " +
				"Answers the command's report. The generated driver covers TS/JS crates; Python units stop with a diagnostic.",
			InputSchema: obj(map[string]any{
				"crate": str("crate folder made by scaffold"),
			}, "crate"),
		},
		{
			Name: "selftest",
			Description: "Run the built-in deterministic selftests of the migration evidence and fixture helpers. " +
				"Answers JSON with one row per check and whether all of them passed; a failed check sets isError " +
				"and verdict: \"fail\".",
			InputSchema: obj(map[string]any{}),
		},
		{
			Name: "spec_check",
			Description: "Check an app made by new against its approved spec cases: verify every case is approved " +
				"and unchanged, then run `go run .` for the selected approved cases and compare stdout. Answers JSON " +
				"with done, check and run; not done sets isError and verdict: \"fail\".",
			InputSchema: obj(map[string]any{
				"dir":  str("the app's folder"),
				"case": str("run only this approved case"),
			}, "dir"),
		},
		{
			Name: "obligations_check",
			Description: "Check what currently blocks app lift from the repository's obligations: obligations no " +
				"recorded case exercises, incomplete or unattested families, wildcards and fallbacks no case or " +
				"registry entry explains. Read-only; answers the standing as JSON, with the id of a retained " +
				"complete result when the answer is over the delivery budget.",
			InputSchema: obj(map[string]any{
				"repo": str("repository root"),
				"detail": map[string]any{
					"type": "string", "enum": []string{"auto", "summary", "complete"},
					"description": "auto returns the complete standing when compact JSON fits the delivery budget, otherwise a summary and the id of the retained complete result; summary always summarizes; complete always returns everything",
				},
			}, "repo"),
		},
		{
			Name: "obligations_fallbacks",
			Description: "Read front-door fallback journals and sort each distinct command line or request into " +
				"refused, already recorded, explained by the registry or outside the registry. With write, store " +
				"the unexplained entries in rust/obligations-fallbacks.jsonl; with inputs, create a new app_record " +
				"inputs file. Without either it only reads. Answers JSON.",
			InputSchema: obj(map[string]any{
				"repo": str("repository root"),
				"journals": map[string]any{
					"type": "array", "minItems": 1, "items": str("journal file (JSON lines)"),
					"description": "journal files to read: absolute, or relative to the server's working directory",
				},
				"write":  boolean("store the entries outside the registry in rust/obligations-fallbacks.jsonl"),
				"inputs": str("new file to fill with app_record inputs lines for the entries a case would cover; must not exist"),
			}, "repo", "journals"),
		},
	})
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

var errTooLong = errors.New("line too long")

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
		if asked, ok := params["protocolVersion"].(string); ok && hasString(supportedProtocolVersions, asked) {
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

// verdictFailed reports whether a tool with a verdict said no. A missing verdict field leaves the
// tool without one: only the tools whose answers carry these fields are judged.
func verdictFailed(name string, object map[string]any) (failed, hasVerdict bool) {
	switch name {
	case "gate", "diff":
		passed, ok := object["passed"].(bool)
		if !ok {
			return false, false
		}
		return !passed, true
	case "fuzz":
		raw, ok := object["mismatches"]
		if !ok {
			return false, false
		}
		mismatches, _ := raw.([]any)
		return len(mismatches) > 0, true
	case "selftest":
		passed, ok := object["passed"].(bool)
		if !ok {
			return false, false
		}
		return !passed, true
	case "spec_check":
		done, ok := object["done"].(bool)
		if !ok {
			return false, false
		}
		return !done, true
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
	for _, name := range []string{"analyze", "obligations", "map", "diff", "gate", "record", "fuzz", "doctor", "check", "bench", "enable", "disable", "clean", "refresh", "profile", "result", "go"} {
		if strings.HasPrefix(text, name+" needs `") {
			return true
		}
	}
	return false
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
			if property, ok := properties[key].(map[string]any); ok {
				// Required properties were checked above; null in an optional declared property
				// means the caller left it out. Array items and additional properties stay strict.
				if raw == nil {
					continue
				}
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

// maxExactInteger is the largest integer every IEEE-754 double represents exactly. MCP decodes
// JSON numbers into float64, so a larger integer has already lost its value before an adapter
// could convert it to Go's int; refusing it is safer than silently running with a different count.
const maxExactInteger = float64(1<<53 - 1)

// callTool runs one tool and answers text: JSON for a plan, a verdict sentence for the gate.
// commands holds the tools the CLI implements. main fills it, so the tool and the command are the same
// code: `golang-anything check` and tools/call "check" cannot drift apart.
var commands = map[string]func(map[string]any) (string, error){}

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
	// An optional argument sent as null means "not given", as it does upstream. Required
	// arguments were already refused above, so dropping nil fields here cannot hide one.
	for key, value := range args {
		if value == nil {
			delete(args, key)
		}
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
		ledger, err := obligations.Build(repo)
		if err != nil {
			return "", err
		}
		delivered, err := delivery.Deliver("obligations", ledger, detail, delivery.BudgetFromEnv())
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
		out, err := diff.Run(diff.Options{CrateDir: crate, Shown: shown})
		if err != nil {
			return "", err
		}
		return jsonText(map[string]any{
			"cases": out.Cases, "matched": out.Matched, "passed": out.Passed(),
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
		if crate == "" || unit == "" {
			return "", fmt.Errorf("record needs `crate` and `unit`")
		}
		u, err := unitOf(crate, unit)
		if err != nil {
			return "", err
		}
		count := getNum("count", 200)
		sum, err := recordCases(crate, u, count)
		if err != nil {
			return "", err
		}
		return jsonText(sum)
	case "fuzz":
		crate := get("crate")
		if crate == "" {
			return "", fmt.Errorf("fuzz needs `crate`")
		}
		keep, _ := args["keep"].(bool)
		res, err := fuzz.Run(fuzz.Options{
			CrateDir: crate, Count: getNum("count", 50), Seed: int64(getNum("seed", 0)), Keep: keep,
		})
		if err != nil {
			return "", err
		}
		return jsonText(map[string]any{
			"seed": res.Seed, "calls": res.Calls, "matched": res.Matched,
			"mismatches": res.Mismatch, "kept": res.Kept,
		})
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
		if len(command) == 0 {
			return "", fmt.Errorf("profile needs `repo` or `root` and `command`")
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
func recordCases(crateDir string, u analyze.Unit, count int) (map[string]any, error) {
	sum, err := record.Run(record.Options{CrateDir: crateDir, Unit: u})
	if err != nil {
		return nil, err
	}
	return map[string]any{"cases": sum.Cases, "functions": sum.Functions, "throw_paths": sum.Throws}, nil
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
