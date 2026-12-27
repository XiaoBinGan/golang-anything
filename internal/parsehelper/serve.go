//go:build cgo

// Package parsehelper answers parse requests for a build of golang-anything that has no cgo.
//
// It reads one JSON request per line on stdin and writes one answer per line: the file tree-sitter
// produced, or the error. It exists so the tool's own binary does not pay cgo's fixed startup cost for
// the commands that never parse anything: a cgo build of this tool answers `__parse` itself, and the
// fast build starts it. One binary set, two roles.
package parsehelper

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sync"

	"github.com/XiaoBinGan/golang-anything/internal/ts"
)

type request struct {
	Path  string    `json:"path"`
	Lang  string    `json:"lang,omitempty"`
	Src   []byte    `json:"src,omitempty"`
	Batch []request `json:"batch,omitempty"`
}

// answer parses one request exactly as a single helper call always has. Go and unknown extensions
// are handled in the caller before a request reaches the helper, but Parse uses them too, so a
// request forwarded with such a path still gets the same answer.
func answer(req request) (*ts.File, error) {
	if len(req.Src) > 0 {
		lang := ts.Lang(req.Lang)
		if lang == "" {
			lang, _ = ts.LangOf(req.Path)
		}
		return ts.ParseSource(req.Src, lang, req.Path)
	}
	return ts.Parse(req.Path)
}

func writeAnswer(out *bufio.Writer, file *ts.File, err error) {
	reply := struct {
		File *ts.File `json:"file,omitempty"`
		Err  string   `json:"error,omitempty"`
	}{File: file}
	if err != nil {
		reply.Err = err.Error()
	}
	body, _ := json.Marshal(reply)
	out.Write(append(body, '\n'))
	out.Flush()
}

// answerBatch parses a batch concurrently and writes files and errors in request order. Each
// request has its own tree-sitter parser and tree, so the calls share no mutable parser state.
func answerBatch(out *bufio.Writer, requests []request) {
	files := make([]*ts.File, len(requests))
	errs := make([]string, len(requests))
	// Use the same fan-out policy as the in-process parser: more workers on a small tree add
	// tree-sitter setup and scheduler work without reducing wall time.
	workers := ts.BatchWorkers(len(requests))
	jobs := make(chan int)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := range jobs {
				file, err := answer(requests[i])
				files[i] = file
				if err != nil {
					errs[i] = err.Error()
				}
			}
		}()
	}
	for i := range requests {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	body, _ := json.Marshal(struct {
		Files  []*ts.File `json:"files"`
		Errors []string   `json:"errors"`
	}{Files: files, Errors: errs})
	out.Write(append(body, '\n'))
	out.Flush()
}

// Serve answers parse requests on stdin until it closes.
func Serve() {
	if len(os.Args) < 2 || os.Args[1] != "__parse" {
		fmt.Fprintln(os.Stderr, "golang-anything: __parse is started by the tool itself")
		os.Exit(2)
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 1<<26)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	for in.Scan() {
		line := in.Bytes()
		if len(line) == 0 {
			continue
		}
		var req request
		if err := json.Unmarshal(line, &req); err != nil {
			fmt.Fprintf(out, "{\"error\":%q}\n", "bad request: "+err.Error())
			out.Flush()
			continue
		}
		if len(req.Batch) > 0 {
			answerBatch(out, req.Batch)
			continue
		}
		file, err := answer(req)
		writeAnswer(out, file, err)
	}
}
