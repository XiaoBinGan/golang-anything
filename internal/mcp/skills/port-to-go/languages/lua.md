# Lua to Go

Lua is recorded through a generated harness. Top-level functions are the exports.

- **Runtime:** `lua`. Coverage uses `debug.sethook(..., "l")` line events filtered to the unit
  chunk; `profile` uses the hook's call/return events for timing.
- **Types:** Lua is dynamic; values cross as JSON. Numbers are doubles in most builds, so `1` and
  `1.0` share a type where an integer subtype is absent; strings coerce in arithmetic.
- **Tables:** one table type serves arrays and maps. `#t` is a border, not necessarily the count;
  iteration order is unspecified, and `nil` values remove keys. Choose an explicit Go
  representation for each recorded shape.
- **Truthiness and equality:** only `false` and `nil` are false; `0` and `""` are true. Equality
  does not coerce, and `..` on a number formats it differently from Go's formatting.
- **Errors:** `error()` values can be strings or tables and `pcall` changes the path. Each throw
  path needs a failing case.
- **Takeover:** `enable` redefines the function at the end of the chunk.
