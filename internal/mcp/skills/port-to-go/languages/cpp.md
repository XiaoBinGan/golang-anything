# C++ to Go

C++ shares the C walker and the unity build, compiled with `clang++ -std=c++17`. There is no
`enable` takeover for C++.

- **Runtime:** `clang++`; `fuzz` uses a clang++-fuzz harness. Coverage and `profile` follow C:
  LLVM profile data plus `llvm-profdata`/`llvm-cov`, and macOS `sample` with `-g`.
- **Names:** functions inside a namespace are kept under their qualified name
  (`f3d::detail::levenshtein`), which is what the recorder calls.
- **Strings:** `std::string`, `std::string_view` and `char *` cross as `string`; `char` stays a
  character. A non-const buffer written by the function is blocked.
- **Scalars:** `int`/`long`/`short`/`size_t` are `int`, `float`/`double` are `float64`, `bool` is
  `bool`.
- **Structs, templates and STL containers:** the recorder has no literal for them and blocks the
  export with a reason. Expose a plain-data function at the boundary and port the container logic
  in Go.
- **Undefined behavior:** do not reproduce out-of-bounds access, use-after-free or unsequenced
  side effects; make sure the port produces the recorded observable result without them.
