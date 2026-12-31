//go:build !cgo

// The parse without cgo: the work happens in a helper binary that was built with cgo, one persistent
// process per run, request and reply as JSON lines.
//
// Why bother: cgo costs a fixed 1.2 ms at startup, before any of this tool's own code runs (measured
// against a minimal cgo program, docs/project/PERF.md). A CLI that only reads cases and compares answers never needs
// a parser, and this build starts in the time a Go binary takes plus its own init.
package ts

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
)

// request is one parse, or one parse of bytes the caller already has.
type request struct {
	Path  string    `json:"path"`
	Lang  string    `json:"lang,omitempty"`
	Src   []byte    `json:"src,omitempty"`
	Batch []request `json:"batch,omitempty"`
}

// helper is the process and the pipe to it, started the first time a parse is asked for.
type helper struct {
	once sync.Once
	cmd  *exec.Cmd
	in   *bufio.Writer
	out  *bufio.Reader
	err  error
}

var shared helper

// helperPath is where the helper binary is: next to this one, or named by GOLANG_ANYTHING_PARSE.
func helperPath() (string, error) {
	if path := os.Getenv("GOLANG_ANYTHING_PARSE"); path != "" {
		return path, nil
	}
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	// The parser build sits beside the tool under a name that says what it is.
	for _, name := range []string{"golang-anything-parse", "golang-anything-parser"} {
		candidate := filepath.Join(filepath.Dir(self), name)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	if path, err := exec.LookPath("golang-anything-cgo"); err == nil {
		return path, nil
	}
	// A build of this tool made with cgo can parse: the commands that need it start it as a helper.
	// That keeps the common case to one binary and a flag, not a sidecar file. The running binary is
	// skipped: handing the work back to the process that has no parser is a loop, not a fallback.
	for _, candidate := range selfCandidates(filepath.Dir(self)) {
		info, err := os.Stat(candidate)
		if err != nil {
			continue
		}
		selfInfo, err := os.Stat(self)
		if err == nil && os.SameFile(info, selfInfo) {
			continue
		}
		return candidate, nil
	}
	return "", fmt.Errorf("no parser helper next to %s: build one with "+
		"`go build -o golang-anything-parse ./cmd/parse-helper` and put it beside this binary, "+
		"set GOLANG_ANYTHING_PARSE, or use a build made with CGO_ENABLED=1", self)
}

// start brings the helper up.
func (h *helper) start() {
	path, err := helperPath()
	if err != nil {
		h.err = err
		return
	}
	cmd := exec.Command(path, "__parse")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		h.err = err
		return
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		h.err = err
		return
	}
	if err := cmd.Start(); err != nil {
		h.err = fmt.Errorf("starting the parser helper (%s): %w\n"+
			"this build has no cgo parser of its own: put golang-anything-parse next to this binary, "+
			"or set GOLANG_ANYTHING_PARSE, or build the tool with CGO_ENABLED=1", path, err)
		return
	}
	h.cmd = cmd
	h.in = bufio.NewWriter(in)
	h.out = bufio.NewReader(out)
}

// ask sends one request and reads one answer.
func (h *helper) ask(req request) (*File, error) {
	h.once.Do(h.start)
	if h.err != nil {
		return nil, h.err
	}
	answer, err := h.roundTrip(req, req.Path)
	if err != nil {
		return nil, err
	}
	if answer.File == nil {
		return nil, fmt.Errorf("parser helper answered nothing for %s", req.Path)
	}
	return answer.File, nil
}

type helperAnswer struct {
	File   *File    `json:"file,omitempty"`
	Err    string   `json:"error,omitempty"`
	Files  []*File  `json:"files,omitempty"`
	Errors []string `json:"errors,omitempty"`
}

// roundTrip is the one place that speaks the helper's request/reply protocol. Parse and ParseBatch
// share it so a connection error, malformed reply or helper-side error keeps the same wording.
func (h *helper) roundTrip(req request, path string) (helperAnswer, error) {
	var answer helperAnswer
	h.once.Do(h.start)
	if h.err != nil {
		return answer, h.err
	}
	line, err := json.Marshal(req)
	if err != nil {
		return answer, err
	}
	if _, err := h.in.Write(append(line, '\n')); err != nil {
		return answer, fmt.Errorf("parser helper: %w", err)
	}
	if err := h.in.Flush(); err != nil {
		return answer, fmt.Errorf("parser helper: %w", err)
	}
	reply, err := h.out.ReadBytes('\n')
	if err != nil {
		return answer, fmt.Errorf("parser helper stopped: %w", err)
	}
	if err := json.Unmarshal(reply, &answer); err != nil {
		return answer, fmt.Errorf("parser helper sent %q: %w", reply, err)
	}
	if answer.Err != "" {
		return answer, fmt.Errorf("%s", answer.Err)
	}
	return answer, nil
}

// askBatch sends one group of parse requests. The helper answers them in input order while parsing
// the files on several goroutines; a read failure for one path is attached to that path only.
func (h *helper) askBatch(reqs []request) ([]*File, []error, error) {
	answer, err := h.roundTrip(request{Batch: reqs}, "")
	if err != nil {
		return nil, nil, err
	}
	if len(answer.Files) == 0 && len(answer.Errors) == 0 && answer.File != nil {
		// An older helper ignores the additive batch field and answers the single request path as
		// empty. Fall back to its one-request protocol so an engine and sidecar upgraded separately
		// still work instead of misreading the reply as a failed batch.
		files := make([]*File, len(reqs))
		errs := make([]error, len(reqs))
		for i := range reqs {
			files[i], errs[i] = h.ask(reqs[i])
		}
		return files, errs, nil
	}
	if len(answer.Files) != len(reqs) || len(answer.Errors) != len(reqs) {
		return nil, nil, fmt.Errorf("parser helper answered %d files and %d errors for %d requests", len(answer.Files), len(answer.Errors), len(reqs))
	}
	files := make([]*File, len(reqs))
	errs := make([]error, len(reqs))
	for i := range reqs {
		files[i] = answer.Files[i]
		if answer.Errors[i] != "" {
			errs[i] = fmt.Errorf("%s", answer.Errors[i])
		}
	}
	return files, errs, nil
}

// Warm starts the helper now, before the caller has anything to parse. Analyze calls it as soon
// as the walk finds its first non-Go source, so the rest of the walk hides the process start.
func Warm() { shared.once.Do(shared.start) }

// Parse reads and parses one file, through the helper. Go is the exception: go/parser is in the
// standard library, so it runs in this process without starting the cgo helper.
func Parse(path string) (*File, error) {
	lang, ok := LangOf(path)
	if !ok {
		return &File{Path: path}, nil
	}
	if lang == Go {
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		return parseGoSource(src, path), nil
	}
	return shared.ask(request{Path: path})
}

// ParseSource parses bytes the caller already has, through the helper. Go bytes go straight to
// go/parser: sending them to the helper would let a cgo build's language() default pick TypeScript.
func ParseSource(src []byte, lang Lang, path string) (*File, error) {
	if lang == "" {
		if byPath, ok := LangOf(path); ok {
			lang = byPath
		}
	}
	if lang == Go {
		return parseGoSource(src, path), nil
	}
	return shared.ask(request{Path: path, Lang: string(lang), Src: src})
}

// parseBatchChunk bounds one helper request. Paths are small, but their parsed File answers carry
// every export and risk; a bounded group keeps the reply line and the helper's transient memory
// modest on a repository with thousands of files while still giving several cores work at once.
const parseBatchChunk = 64

// ParseBatch parses files and returns one result per path in the caller's order. Go and unknown
// extensions are answered in this process, as Parse does; the remaining parses go to the helper
// in bounded batches, which it parses concurrently. Each error belongs to the index it came from.
func ParseBatch(paths []string) ([]*File, []error) {
	files := make([]*File, len(paths))
	errs := make([]error, len(paths))
	var remoteAt []int
	var remote []request
	for i, path := range paths {
		lang, ok := LangOf(path)
		if !ok {
			files[i] = &File{Path: path}
			continue
		}
		if lang == Go {
			src, err := os.ReadFile(path)
			if err != nil {
				errs[i] = err
				continue
			}
			files[i] = parseGoSource(src, path)
			continue
		}
		remoteAt = append(remoteAt, i)
		remote = append(remote, request{Path: path})
	}
	for start := 0; start < len(remote); start += parseBatchChunk {
		end := start + parseBatchChunk
		if end > len(remote) {
			end = len(remote)
		}
		got, gotErrs, err := shared.askBatch(remote[start:end])
		if err != nil {
			for _, i := range remoteAt[start:] {
				errs[i] = err
			}
			break
		}
		for j := range got {
			i := remoteAt[start+j]
			files[i], errs[i] = got[j], gotErrs[j]
		}
	}
	return files, errs
}

// ParserPath is where the parser would be found, asked of the code that will actually start it. doctor
// used to search again on its own and reported the missing parser for a setup that worked, because it
// only looked at GOLANG_ANYTHING_PARSE and PATH and not next to the binary.
func ParserPath() (string, error) { return helperPath() }

// selfCandidates are the other builds of this tool that can parse, in the order worth trying.
func selfCandidates(dir string) []string {
	var out []string
	// golang-anything comes last: it is the front binary now, built without cgo, and starting it for a parse
	// answers "__parse needs a build made with CGO_ENABLED=1" — which read as a broken parser rather than
	// the wrong helper.
	for _, name := range []string{"golang-anything-cgo", "golang-anything"} {
		out = append(out, filepath.Join(dir, name))
	}
	return out
}
