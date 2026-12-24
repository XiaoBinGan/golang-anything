# Elixir to Go

Elixir is recorded through a generated harness run with `elixir`.

- **Runtime:** `elixir`. Coverage uses `:cover` line coverage over compiled `.beam` files;
  `profile` uses Erlang `eprof`.
- **Types:** Elixir is dynamic; parameters and results cross as JSON. Pattern matching in the
  function head decides which clause a call reaches, so preserve the clause order and guards.
- **Values:** atoms (`:ok`), tuples, lists, maps and keyword lists are distinct. Go has no atom;
  choose a representation that the recorded cases show and keep `nil`, `false` and `:nil` apart.
- **Strings:** binaries are UTF-8 by convention but can hold arbitrary bytes; `String.length` is
  graphemes, `byte_size` is bytes. Go's len/range must match the case.
- **Failures:** `raise`, `throw`, `exit` and `{:error, reason}` returns are different observable
  paths. Each raise path needs a failing case.
- **Takeover:** `enable` uses `defoverridable` plus a `GoPort` module.
