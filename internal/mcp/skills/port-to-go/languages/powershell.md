# PowerShell to Go

PowerShell is dynamic and case-insensitive by default. The recorder calls functions with
splatting in `pwsh`.

- **Runtime:** `pwsh`. Coverage sets a `Set-PSBreakpoint` per line; `profile` uses
  `Set-PSBreakpoint -Command` with entry timestamps.
- **Types:** type accelerators narrow to scalars (`int`, `float64`, `bool`, `string`, `char`);
  other values cross as JSON. Remember that a PowerShell function returns every uncaptured output,
  not just the expression written last.
- **Comparison and strings:** `-eq` is case-insensitive, `-ceq` is case-sensitive, `-like` and
  `-match` are wildcard/regex, and arrays compare by filtering. Go's `==` and `strings` functions
  behave differently; choose explicitly.
- **Arrays and pipelines:** a one-element result unrolls, `$null` disappears in pipelines, and
  `@(...)` forces an array. Reproduce the observed count and shape.
- **Errors:** terminating and non-terminating errors are different. A Go error follows the
  recorded success/failure path; each throw path needs a failing case.
- **Takeover:** `enable` inserts the marked block; `disable` restores it. `promote` does not cover
  PowerShell.
