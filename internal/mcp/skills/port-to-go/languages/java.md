# Java to Go

Java is statically typed, but its widths and object identity are observable. The recorder compiles
a generated `Recorder.java` once with `javac` and runs it on the JVM.

- **Runtime:** `javac` + `java`; `fuzz` uses the same pair. Coverage uses the built-in ASM
  `-javaagent`; `profile` uses JFR (`jdk.ExecutionSample`).
- **Widths:** Java `int` wraps at 32 bits and `long` at 64 bits. Scaffold writes `int32`/`int64`
  so the port wraps where the original does; `float` is `float32`, `double` is `float64`.
- **Objects:** `null`, `equals` versus `==`, `StringBuilder` identity, autoboxing and
  `hashCode`/`toString` spelling are part of the contract. A Go nil pointer and a Java `null`
  may print differently.
- **Collections:** `HashMap` iteration order, `LinkedHashMap` insertion order, `TreeMap`
  comparator order and `HashSet` order are observable. Sort explicitly where output depends on
  order.
- **Classes:** instance methods are not exports; a state-free instance method can be promoted with
  `promote`. `enable` inserts the takeover block.
- **Failures:** checked and unchecked exceptions both need a recorded failing case for each throw
  path. Preserve the exception class and message where the case records them.
