# Kotlin to Go

Kotlin runs on the JVM and the recorder generates `Recorder.kt`, compiled once with `kotlinc`.

- **Runtime:** `kotlinc` + `java`; `fuzz` uses the same pair. Coverage uses the built-in ASM
  `-javaagent`; `profile` uses JFR. Top-level functions live in a `<File>Kt` facade, which the
  profiler maps back to the source file.
- **Widths:** `Int` is 32 bits, `Long` 64 bits, `Float` 32 bits, `Double` 64 bits. Scaffold writes
  `int32`, `int64`, `float32` and `float64` so overflow matches.
- **Nullability:** `T?` is not the same as `T`, and `!!` throws. A nullable value crosses through
  the recorded answer; `null` and a zero value are distinct.
- **Objects:** data-class `equals`/`hashCode`/`copy`/`toString`, default arguments, extension
  functions (`receiver.name(...)`) and companion/static methods each have their own signature.
- **Collections:** `List`/`Map` iteration order and `Set` order are observable; sort explicitly.
- **Failures:** exceptions need a failing case for every throw path. Preserve the class and message.
- **Takeover:** `enable` inserts the takeover block; `promote` writes a state-free instance method
  under `Owner.name(...)`. `--revert` removes it.
