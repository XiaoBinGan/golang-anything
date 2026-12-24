# A new Go app, spec first

When there is no original to record, the user's approved examples are the ground truth. You write
the cases and the code; `spec check` says whether the app matches the approved cases, and only the
user approves cases.

## 1. Start it

```sh
golang-anything new <dir> [--name NAME]
```

`new` refuses a non-empty folder and writes:

```
go.mod, main.go          main prints "hello" until you write the app
spec/SPEC.md             what the app does, what it does not, open questions
spec/cases/hello.json    an example CLI case: {"name","args","stdin","stdout","stderr","exit"}
spec/cases/golang-anything.json  the app config
```

## 2. Write the spec with the user

Ask one question at a time until `spec/SPEC.md` says what goes in (arguments, stdin, files), what
comes out (stdout, stderr, exit code), what happens on bad input and what is out of scope. Keep a
short plan in plain words and update it as you go.

## 3. Write the cases, then stop for approval

A case is one run of the app. Start from the user's examples, then the edges: no arguments, empty
input, non-ASCII text, large numbers, a missing file, a bad flag. One behavior per case. Show the
user every case and ask them to approve in their terminal:

```sh
golang-anything spec approve <dir>              # all cases
golang-anything spec approve <dir> --case NAME  # one
```

There is no MCP tool for this step, and you do not run it: the approval is the user's. A case
nobody approved never makes the app done, even when it passes. Wait for the approval before writing
the app.

## 4. Write the app until `spec check` says done

```sh
golang-anything spec check <dir>              # --case NAME for one; --run to execute go run .
```

`check` verifies the approved hashes and, with `--run`, compares the program's stdout. A failing
approved case means the code is wrong: fix the code, never the case. When the user corrects a
behavior, record it as a rule with `golang-anything rules <dir> --add "..."` and add a case; only
they approve it.

The spec check in this port covers case approval and optional stdout comparison; it does not yet
run `go vet`, the Go tests or a SPEC.md completeness check, so report those as unverified unless
you ran them yourself.
