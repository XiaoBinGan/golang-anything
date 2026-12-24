# Go source to Go

golang-anything's target is Go, so a Go source is read with `go/parser` rather than a bridge. Go
units are planned by `analyze` and recorded at P1; the full gate/check loop and takeover for Go
sources are not wired. Treat a Go unit as analyze + record only and report the blocker.

- **Unit:** one package directory. File boundaries do not split a Go unit.
- **Signatures:** exported package-level free functions with scalar parameters and results, and an
  optional trailing `error`. Slices, maps, structs, interfaces, generics, variadics, methods and
  channels are blocked with a reason in the manifest.
- **Recording:** `record --unit <package> --only f <crate>` writes the same `cases.jsonl` as every
  other language; `--inputs` replays calls from a JSONL file.
- **Not wired:** `gate`, `check`, `enable` and `promote` are not available for a Go source unit.
  Say so instead of treating a green `record` as a finished port.
