# Ruby to Go

Ruby values are dynamic and mutable. Start from the recorded answers and inspect the source for a
trap before choosing Go types.

- **Runtime:** `ruby`. `record` generates the recorder, `diff`/`gate` compare cases, `bench` and
  `fuzz` are available. Coverage uses `TracePoint(:line)`; `profile` uses
  `TracePoint(:call/:return)`.
- **Types:** unannotated parameters are recorded as `any`; they cross as JSON. Do not invent a Go
  type that narrows the recorded domain.
- **Numbers and strings:** integers and floats are separate, division and modulo differ from Go,
  and Ruby strings are mutable and may carry any encoding. Preserve the observed result and
  spelling.
- **Truthiness and nil:** only `nil` and `false` are false; `0`, `""` and empty containers are
  truthy. `nil`, missing and `false` are distinct values.
- **Failures:** Ruby raises classes with messages. A Go error must follow the recorded
  success/failure path; the gate insists on a failing case for every throw path.
- **Takeover:** `enable` inserts a marked block that rebinds the method; `disable` restores it byte
  for byte. `promote` writes a state-free instance method as `Owner.name(...)` by reopening the
  class; `--revert` removes it.
- **State:** globals, class variables, constants changed at runtime and mutable default arguments
  are state. Leave such units in the original or port them with their callers.
