# Bash to Go

Bash functions are recorded through a generated harness and run by `bash`.

- **Runtime:** `bash`. Coverage uses an xtrace via `BASH_XTRACEFD` with `PS4` carrying source file
  and line; `profile` uses the same trace with `EPOCHREALTIME` deltas.
- **Types:** shell has no types; everything crosses as JSON. Arguments are strings, and numeric
  operations are string-to-integer conversions with their own errors.
- **Words and quoting:** word splitting, glob expansion, `IFS`, `"$@"` versus `$@`, arrays and
  special characters are the language. A Go port should use the already-split arguments the
  recorder passes, not re-join them into a shell command.
- **Exit status and output:** a function's last command sets `$?`, uncaptured stdout is the result,
  and `set -e`/pipes change what runs. Reproduce stdout, stderr and the returned status the case
  records.
- **Takeover:** `enable` redefines a same-name function in the original script; `disable` removes
  the block.
