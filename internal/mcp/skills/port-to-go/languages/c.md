# C to Go

C is recorded with a unity build: the original file is included into a generated harness and
compiled with `clang`. There is no `enable` takeover for C.

- **Runtime:** `clang`; `fuzz` uses a clang-fuzz harness. Coverage uses
  `-fprofile-instr-generate -fcoverage-mapping` plus `llvm-profdata`/`llvm-cov`; `profile` uses
  macOS `sample` (the binary needs `-g`).
- **Widths:** `int`, `long`, `short`, `size_t` and typedefs whose names say integer are recorded
  as `int`; `float`/`double` as `float64`; `_Bool` as `bool`.
- **Strings and buffers:** `char *` and `const char *` cross as `string`. A non-const `char *`
  that the function writes into is a buffer, not a string: the recorder blocks it because a
  literal would be undefined behavior. Other pointers and buffers are blocked too.
- **Structs and unknown typedefs:** the recorder generates literals only for scalars, so a struct
  parameter or return blocks the export with a reason. Port the struct with a plain-data wrapper
  instead of guessing.
- **Memory and undefined behavior:** the port must not read or write out of bounds, free the
  original's memory or rely on unspecified evaluation order. A crashing original is not a case.
- **No takeover:** C and C++ have no `enable`.
