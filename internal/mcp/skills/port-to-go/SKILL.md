---
name: golang-anything
description: Port existing code to Go with the golang-anything CLI or MCP tools, one verified unit at a time. Use when asked to rewrite, port or migrate code to Go, or to prove that a Go port keeps the original's behavior.
---

# Porting to Go with golang-anything

golang-anything records what the original returns, throws, prints and changes; you write the Go.
`gate` decides when one unit is done. Keep the original as the oracle and switch callers only
after the evidence is green.

## Start from evidence

1. Run `golang-anything analyze <repo>` (MCP `analyze`). Present the first useful unit from
   `start_here`, its dependencies, and any unit that is blocked or has no portable fit. Do not
   hand-wave a blocked unit into the port.
2. Read `RULES.md` in the repository and follow every project rule. A correction from the user
   belongs in that file through `golang-anything rules <root> --add <rule>`, not in a private
   assumption.
3. Pick one unit of work. A hot function called once per item is often too small to cross a
   language boundary alone; batch it with its caller or port the caller too.

## Port one unit

```sh
golang-anything scaffold --unit U <crate>
golang-anything record --unit U <crate>
# edit <crate>/port.go
golang-anything bridge <crate>
golang-anything gate <crate>
golang-anything check <crate>
```

`scaffold` writes the Go signatures, manifest and driver. `record` asks the original for answers
and writes `cases.jsonl`; it is the ground truth, not a test suite to rewrite. Implement the Go in
`port.go`, then run `gate`. `gate` is the definition of done for one unit. `check` replays the
same cases through the real wrapper and catches drift between the driver and the callers.

If a signature changes, keep the original API's observable behavior and regenerate the binding
with `refresh`, then run `gate` and `check` again. Do not edit `cases.jsonl`,
`recorded-from.json`, `golang-anything.json` or generated drivers to turn a failure green; fix
the port or report the concrete blocker.

## Strengthen the evidence

- `golang-anything fuzz --count 50 <crate>` looks for inputs the recording missed. `--keep`
  appends reproducible failures to `cases.jsonl`; fix the port and run `gate` again.
- `golang-anything shadow <crate>` runs the original and the port side by side and returns the
  original's answer. Review `shadow-report` before switching real callers.
- `golang-anything bench <crate>` measures speed only after behavior matches. A fast port that
  fails `gate` or `check` is not a port.
- `golang-anything report <crate>` writes the measured summary. Cite the actual gate and check
  results; do not turn a partial result into a completion claim.

## Switch callers

Run `golang-anything enable <crate>` only after `gate` and `check` pass. `disable` restores the
original byte for byte. Keep the rollback path until the user accepts the change.

Most of these steps have MCP tools with the same names. `scaffold`, `bridge`, `build`, `synth`
and `shadow` currently require the CLI; if an MCP tool is absent, use the CLI. Read
[whole-app.md](whole-app.md) when the request covers a whole application rather than one unit.
Before writing language-specific Go, read the matching guide under `languages/`: typescript,
python, ruby, java, kotlin, csharp, php, powershell, c, cpp, rust, swift, lua, bash, scala,
elixir and go. Read [new-app.md](new-app.md) when there is no original and the user is writing a
new Go app against approved spec cases.
