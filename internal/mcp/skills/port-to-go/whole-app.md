# Whole app to Go

Use this playbook when the goal is a whole CLI, server or library rewritten in Go while the
original stays available as the reference. Port one unit at a time; do not replace the whole
program with an unverified rewrite.

## 1. Map the surface and agree on the outcome

Run `golang-anything analyze <repo> --whole-app --json` and read `whole_app`: entry points, port
pieces and the decisions the report calls out. Show the user the proposed cut-over, the original
runtime and the pieces that stay in the original. Ask before changing an external contract or a
behavior the recording cannot observe.

Record the facts that must survive the move: CLI arguments and exit codes, stdin/stdout/stderr,
environment variables, files, HTTP routes and state. A plan is not evidence that any of them has
been reproduced.

## 2. Record the original

For a command-line program, use `golang-anything app record` with the real command and inputs;
it stores argv/stdin/environment and the observed exit code, stdout and stderr. Inspect the
recording with `golang-anything app inspect` before relying on it.

For an HTTP/1.x service, use `golang-anything app capture` to record loopback traffic and
`golang-anything app inspect` to review it. HTTP replay is not yet wired into `app replay`, and
the front door lifts recorded argv dispatch rather than a complete HTTP server, so state those
limits instead of claiming a full server takeover.

## 3. Put a front door in front of the original

Use the CLI to create and wire a Go entry point while the original is still the fallback:

```sh
golang-anything front-door new  <dir> --command <original-command>
golang-anything front-door wire <dir> --command <original-command> --call <function>
```

Run the wired door and compare it with the original before porting more code. The front door is
CLI-only today; MCP callers can plan the whole app with `analyze` and `whole_app: true`.

## 4. Port every unit

For each portable unit, follow the per-unit loop in [SKILL.md](SKILL.md): scaffold, record, fill
in `port.go`, bridge, then `gate` and `check`. Record a unit's obligations and blockers as they
are found. Run `golang-anything obligations <repo> --json` to list what the source offers; tell
the user which listed behavior has no recorded case. Waiving an obligation, editing evidence or
accepting a known difference is the user's decision, never a silent shortcut.

## 5. Lift and verify

After the Go paths cover the recorded behavior, run `golang-anything front-door lift <dir>` and
verify the result without the original fallback. Run the project's own checks as well as the
recorded `gate`, `check`, `fuzz`, `shadow` and benchmark evidence that applies. Do not call the
app migrated while a unit's gate fails, a recorded case is unaccounted for, or the front door
still depends on the original.
