package ts

// Platform is a runtime a TS/JS file depends on.
type Platform string

const (
	PlatformNode    Platform = "node"
	PlatformBrowser Platform = "browser"
	PlatformEditor  Platform = "editor"
	PlatformUI      Platform = "ui"
)

// Decoded describes an exported parameter passed to a decoder.
type Decoded struct {
	Function string `json:"function"`
	Param    string `json:"param"`
	Call     string `json:"call"`
	Line     uint32 `json:"line"`
}

// FileFacts is the per-file scan result shape from rust-anything's src/ts/scan.rs.
type FileFacts struct {
	LOC         int                 `json:"loc"`
	Imports     []Import            `json:"imports"`
	Risks       map[string][]uint32 `json:"risks,omitempty"`
	Platforms   []Platform          `json:"platforms,omitempty"`
	Loops       int                 `json:"loops"`
	ParseErrors int                 `json:"parse_errors"`
	Decoded     []Decoded           `json:"decoded,omitempty"`
}

// DecodedInputAdvice is the warning shown when generated strings bypass decoding paths.
const DecodedInputAdvice = "generated strings may miss cases that depend on the decoded content. Record real payloads with `--inputs`."
