# Rust to Go

Rust units are recorded with a generated harness: `rustc` for a standalone file, or a cargo
package under `.golang-anything/` for a crate.

- **Runtime:** `rustc` or `cargo`. Coverage uses `rustc -C instrument-coverage` with the matching
  `rustup llvm-tools` (`llvm-profdata`/`llvm-cov`); `profile` uses macOS `sample` with native `-g`
  symbols. A cargo build needs a `Cargo.toml`.
- **Types:** the analyzer keeps Rust spellings (`i64`, `&str`, `Vec<u8>`, `Result<T, E>`); only
  `String` and `bool` have a typed Go scalar mapping, anything else crosses as JSON. A trailing
  error is not dropped.
- **Ownership:** `&self` methods and types the recorder has no literal for are blocked. Do not
  invent a port for a blocked export; report its reason.
- **Numbers:** Rust integers panic on overflow in debug where Go wraps; choose the width and
  explicit wrapping/checked arithmetic the case requires. `usize` is not necessarily 64-bit.
- **Strings:** Rust `String` is UTF-8 bytes; `len()` is bytes, `chars()` is scalar values, and
  slicing at a non-boundary panics. Go's byte and rune operations must match the observed result.
- **Takeover:** `enable` covers top-level functions with `Display` parameters.
