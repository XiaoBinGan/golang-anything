# C# to Go

The recorder builds one generated `.csproj` with `dotnet build` and runs it on the .NET runtime.

- **Runtime:** `dotnet`; `fuzz` uses dotnet too. Coverage uses coverlet.console (optional:
  `dotnet tool install --global coverlet.console` or `GOLANG_ANYTHING_COVERLET`); `profile` uses
  dotnet-trace (optional tool). A missing tool means not measured, not 0%.
- **Widths:** `int` is 32 bits, `long` 64 bits, `float` 32 bits, `double` 64 bits. Scaffold writes
  `int32`, `int64`, `float32`, `float64` so overflow matches. `decimal` crosses as JSON.
- **Nullability and overloading:** a nullable value (`int?`) is not the same as a value type, and
  overloads share a name. The manifest keeps one entry per overload; do not collapse them.
- **Objects:** `ToString()` spelling, `Equals`/`GetHashCode`, struct value copies, extension
  methods and static methods are observable. `string` comparison may be culture-sensitive.
- **Collections:** `Dictionary`/`HashSet` iteration order is not guaranteed; sort where output
  depends on it.
- **Failures:** exceptions need a failing case for every throw path; preserve class and message.
- **Takeover:** `enable` inserts the block; `promote` writes a proxy for a state-free instance
  method; `--revert` removes it.
