// Package usage holds the help text and nothing else.
//
// It lives apart from the rest of the tool so the front binary — the one that answers --help before
// anything else is loaded — can link it without linking the tool. The text is one constant; a second copy
// would be the drift this project keeps paying for.
package usage

const Text = `golang-anything: port a codebase into Go, one unit at a time.

  golang-anything analyze  [--json] [--detail complete|summary|auto] [--whole-app] [root]  what would have to be ported, and in what order
  golang-anything record   [--unit <id>] [crate]     run the original, store the answers as cases.jsonl
  golang-anything scaffold --unit <id> <crate>       write port.go stubs, the driver and the manifest
  golang-anything synth    <crate>                   write port.go from the recorded cases: a decision table
  golang-anything diff     [--json] [--all] [crate]    compare the port against the recorded cases
  golang-anything gate     [--json] [--junit-out FILE] [--json-events] [--accept-known-diffs N] [--accept-known-failures N] [--accept-dropped N] [--held-out-cases N] [--accept-smaller-recording] [crate]
                                                     diff, plus the checks that stop a half-done port
  golang-anything gate     --junit-from FILE         convert saved diff/gate JSON to JUnit XML on stdout
  golang-anything build    [crate]                   build the port and the stdio bridge into one binary
  golang-anything fast     <crate>                   build only the in-process bridge (the same as build --fast)
  golang-anything bridge   <crate>                   write the host wrappers (index.cjs, port.py)
  golang-anything bench    [--json] [crate]           time the cases on the original and on the port
  golang-anything bench    --compare BEFORE --compare AFTER [--json]  compare two saved bench JSON files
  golang-anything cases    [crate]                   summarize cases, errors and argument/result kinds
  golang-anything projects <folder>... [--depth N] [--json]  list discovered projects and unit counts
  golang-anything coverage [crate] [--json]            show recorded line coverage and per-function cases
  golang-anything log [repo] [--json]                  show audit entries from enable/disable/gate
  golang-anything rules [root] [--add TEXT] [--json]  list or append port rules
  golang-anything contract [--check SHA] [--json] [crate]  verify recording integrity and print its digest
  golang-anything docs brief <crate>                    one-screen brief: exports, recording, last diff
  golang-anything docs explain [topic] [language]      docs topic; types/status take a language
  golang-anything docs explain rust [code-or-topic] [--domain D]  offline Rust migration and caller checks
  golang-anything next [--json] [--interval SPEC] [crate] suggest the next migration step
  golang-anything confidence [--json] [crate]           summarize recorded evidence and replay/gate/mutation chains
  golang-anything new <dir> [--name NAME] [--json]      create a Go app skeleton with spec/
  golang-anything worth-it <repo> [--target N] -- <workload>  profile and recommend a portable hot unit
  golang-anything obligations [--json] [--write FILE] [repo]  list source exports as obligations
  golang-anything spec approve|check [dir] [--case NAME]      approve/check spec cases
  golang-anything selftest [--json]                      run built-in evidence self checks
  golang-anything result <id> [--pointer P] [--offset N] [--limit N] [--dir DIR]  read a saved JSON result
  golang-anything explore [--states N] [--depth N] [--class CLASS] [--dot FILE] [--json] [crate]  explore class states (live TS/JS; recorded fallback)
  golang-anything equiv [crate] --reference FILE [--json]  compare current and reference ports on cases
  golang-anything mutate [crate] [--limit N] [--variant FILE] [--json]  mutate port.go and check cases kill it
  golang-anything map      [root] [--dry-run]        write PORT-MAP.md: every unit, its crate, its last diff
  golang-anything clean    [crate]                   remove what this tool and go build left behind
  golang-anything doctor                             check the runtimes a port needs
  golang-anything build --fast <crate>               also build the in-process bridge (c-shared + N-API)
  golang-anything wasm     <crate>                   build the port as WebAssembly and call it in-process
  golang-anything check    <crate>                   replay the cases through the host wrapper (addon or stdio)
  golang-anything enable   [crate] [--only a,b] [--async]   make the original call the port
  golang-anything disable  [crate]                   take that block out again, byte for byte
  golang-anything promote  <crate> [--unit f] [--revert]   a state-free instance method as a callable entry point (5 languages)
  golang-anything shadow   [crate]                   write shadow.cjs: original and port side by side
  golang-anything shadow-report [crate]              summarize what shadow.cjs has seen
  golang-anything fuzz     [crate] [--count N] [--seed S] [--keep]   fresh inputs from a new seed, both sides
  golang-anything refresh  [crate]                   regenerate the binding files from port.go
  golang-anything report   [crate] [--out DIR]       write REPORT.md and card.svg for a PR or a README
  golang-anything package  [crate] [--shape library|cli|service]   lay out what users install + CI
  golang-anything front-door drift <dir> [--binary FILE] check whether built front door is stale
  golang-anything app record [repo] --command CMD    run a whole program on its cases and keep them
  golang-anything app replay [repo] --build CMD      replay CLI cases or captured HTTP fixtures
  golang-anything app capture --upstream ADDR --out DIR [--listen PORT] [--requests N] [--timeout D] [--save-cases] [--json]
                                                     capture HTTP traffic through a loopback proxy
  golang-anything app capture [record flags] <repo> --command CMD  legacy CLI recording, same flags as app record
  golang-anything app inspect [--json] [--name S] [--exit N] [--method M] [--status N] [--min-ms N] [--limit N] [--show-case N] <root>
                                                     inspect capture trace.jsonl or recorded CLI cases
  golang-anything app shadow-replay --build CMD [--inputs FILE] [--expected N] [--timeout D]  replay recorded traces
  golang-anything app client-check <suite> [--original FILE --candidate FILE]  client plan or evidence check
  golang-anything app client-check --local          run the local HTTP transport checks
  golang-anything app shadow [--build CMD] [--upstream ADDR] [--keep] [--json]  live HTTP shadow compare
  golang-anything app front-door [--original CMD] [--name NAME] [--out DIR] <repo>  build the takeover binary (same as front-door new)
  golang-anything app wire <dir> --command CMD --call FN [--port MODULE]  send one recorded command to a function in the port
  golang-anything app wire <dir> --route ROUTE --call FN [--port MODULE]  register an HTTP route for a function (http state)
  golang-anything app lift <dir>                     drop the fallback once every command is taken over
  golang-anything app drift <dir> [--binary FILE]    check whether the built front door is stale
  golang-anything front-door new <repo> [--library] [--check]  scaffold a CLI, server, or public-API library front door
  golang-anything front-door wire <repo> --command CMD --call FN   send one recorded command to a function in the port
  golang-anything front-door wire <repo> --route ROUTE --call FN   register an HTTP route for a function (http state)
  golang-anything front-door wire <repo> --unit UNIT --crate CRATE --port PATH [--check]  wire a library unit and regenerate its crate
  golang-anything front-door build <repo> [--target-dir DIR]  cargo build a generated library front door
  golang-anything front-door replay <repo> [--case UNIT]  replay wired library bindings and report API fallback
  golang-anything front-door lift <repo>             drop the fallback once every command is taken over
  golang-anything front-door serve <dir> --command CMD [--listen 127.0.0.1:0]  proxy HTTP to a loopback original (no wired units)
  golang-anything profile  <repo> --command CMD       run a workload under the profiler and rank hot functions
  golang-anything profile  <repo> --pprof FILE [--lang L] [--strip-prefix DIR]  import an offline Go pprof CPU profile
  golang-anything go       <repo> --command CMD       profile, pick the hottest unit, and hand it over
  golang-anything mcp                                serve the Model Context Protocol on stdin/stdout
  golang-anything setup    [--agent A]... [--print] [--remove] [--dry-run] [--no-backup] [--json]  register this tool with coding agents

A crate is a folder this tool made. It holds golang-anything.json, cases.jsonl, port.go and cmd/godriver.
A crate, repository, app or front-door folder may be left out where the command allows it: the current
folder is used, as in upstream rust-anything. Run 'golang-anything <command> --help' or
'golang-anything help <command>' for that command's usage; 'app record --help' names an app subcommand.
`
