# TypeScript and JavaScript to Go

JavaScript's observable values are wider than Go's ordinary JSON types. Preserve what the
original actually returns, throws, prints and mutates; do not "fix" behavior that recorded cases
show.

- **Numbers:** every JavaScript number is an IEEE-754 double. `-0`, `NaN`, `Infinity`, integer
  precision and number-to-string spelling (`1e6`, `0.1 + 0.2`) can all differ from Go `float64`
  formatting or integer types. The repository's `jswire` markers carry values JSON cannot; check
  the recorded value before choosing a Go type.
- **Strings:** JavaScript indexes and measures UTF-16 code units, while Go indexes bytes and
  iterates runes. Length, slicing, surrogate pairs, lone surrogates, regex and case mapping need
  explicit matching.
- **Coercion and equality:** `==`, `+`, truthiness, `typeof null`, `Number(...)` and template
  spelling have no direct Go equivalent. Convert only where the original does, and reproduce
  its order of evaluation.
- **Arrays and objects:** holes, `undefined` versus `null`, extra properties, key order and
  aliasing are observable. A Go slice or map is not automatically the same value.
- **Failures:** record every return and throw path. A Go error or panic must follow the same
  externally observed success/failure behavior as the wrapper; a recovered panic is not
  automatically equivalent to a JavaScript exception.
- **Mutation and output:** when the original changes arguments or prints, keep those effects
  visible to the generated wrapper. Do not drop a signature or callback the bridge marks as
  blocked.

If the bridge marks an export blocked, report its reason instead of forcing it into a Go
function with a different contract.
