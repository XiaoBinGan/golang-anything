# Scala to Go

Scala is recorded through a generated harness run with `scala-cli`.

- **Runtime:** `scala-cli`. Coverage uses the Java ASM coverage agent; `profile` uses JFR with
  `scala-cli --java-opt -Xint`.
- **Types:** type names are recorded as written. `String` maps to Go `string`; `Int`, `Long`,
  `Double` and `Option[T]` cross as JSON unless the shared scalar table recognises the spelling.
  `case class` equality and `toString` are observable.
- **Collections:** `List`, `Vector`, `Seq`, `Map` and `Set` have their own iteration and equality
  rules; `Set` order is not insertion order. Choose a Go representation that preserves the cases.
- **Objects and companions:** object methods and top-level `def`s are the exports. `enable`
  renames the original and inserts a `GoPort` object that calls the port.
- **Failures:** exceptions need a failing case for every throw path; preserve class and message.
- **Takeover:** `enable` is available; there is no `promote` support for Scala.
