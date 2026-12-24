# PHP to Go

PHP values are dynamically typed; source type declarations narrow only when the recorder sees
them. Values are generated as PHP literals and recorded with `php`.

- **Runtime:** `php`. Coverage uses the phpdbg opcode log; `profile` uses xhprof (the extension
  plus reflection for file/line mapping).
- **Types:** declared scalar types `int`/`float`/`bool`/`string` map to Go scalars; arrays, objects
  and untyped parameters cross as JSON. Keep the recorded domain; do not add types by hand.
- **Arrays:** PHP arrays are ordered maps, and their key order is observable. A Go map has no order
  and its keys cannot be integers and strings at once; choose a slice or an explicit sort.
- **Strings and numbers:** numeric strings coerce in arithmetic, `==` is loose, and string
  indexing/case functions differ from Go's byte and rune operations. Reproduce what the case shows.
- **Failures:** warnings, notices and exceptions are distinct. A Go error must follow the recorded
  success/failure path; the gate requires a failing case for each throw path.
- **Takeover:** `enable` inserts the block; `promote` writes a proxy for a state-free instance
  method; `--revert` removes it.
