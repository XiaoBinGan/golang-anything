# Swift to Go

The recorder generates `main.swift` and compiles it with `swiftc` for record, bench and fuzz.

- **Runtime:** `swiftc`. Coverage uses `-profile-generate -profile-coverage-mapping` with
  `xcrun llvm-profdata`/`llvm-cov`; `profile` uses macOS `sample` and needs `-g` symbols.
- **Types:** `Int`/`Int32`/`Int64` are recorded as `int` (the scalar table maps the recorded
  `long` for Int64 to Go `int`), `UInt`/`UInt32` are `uint`, `UInt8` is `byte`, `Float` is
  `float32`, `Double`/`CGFloat` are `float64`, `Bool` is `bool`, `String` and `Character` are
  `string`. Int8, Int16, UInt16 and UInt64 cross as JSON without a typed stub.
- **Labels:** Swift's first argument label is part of the call. The recorder preserves it from the
  source signature; a port with different argument order is not the same function.
- **Optionals and failures:** `nil`, `try?`, `try!` and thrown errors have distinct observable
  behavior. Each throw path needs a failing case.
- **Strings and collections:** Swift `String` is a collection of grapheme clusters, not bytes or
  code points. Indexing, counting and case mapping can differ from Go; `Dictionary` order is not
  stable.
- **Takeover:** `enable` supports top-level functions and static/class methods in one type.
