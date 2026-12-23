# Python to Go

Python's dynamic values and native operators are part of the contract. Start from the recorded
answers and inspect the source for a trap before choosing Go types.

- **Booleans and numbers:** `bool` is an `int` subtype in Python. Equality, arithmetic, division,
  floor modulo with negative operands and arbitrary-size integers can differ from Go. Pick Go
  types that preserve the observed result, not merely the annotation.
- **None and truthiness:** `None`, empty containers, zero and empty strings have distinct
  identities but shared truthiness rules. An empty Go slice is not necessarily `None`, and a
  missing field is not the same as a zero value.
- **Strings and bytes:** Python strings are Unicode code points and methods differ from Go's
  byte and rune operations. Encoding, decoding, slicing and `repr`/`str` spelling can change
  output; preserve them where recorded.
- **Containers and order:** dict insertion order, key equality, list aliasing, mutation during
  iteration and set ordering can be observable. Do not substitute a Go map where ordering is
  visible.
- **Exceptions and output:** Python raises typed exceptions with messages; Go errors and panics
  do not automatically have the same shape. Preserve the success/failure path and stdout the
  recorder observed. If an original error is caused by invalid input, reproducing the failure
  may be the correct port.
- **Imports and state:** module globals, environment reads and mutable defaults are state. The
  bridge should keep such units out of the pure port; report the blocker or port the state with
  its caller.

Do not widen the recorded input domain by hand. Add a new case through `record` or `fuzz`, then
make the Go port match it.
