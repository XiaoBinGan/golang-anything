package bridge

// ControlSource is the generated cmd/portctl/main.go template. gate compares the checked-in driver
// with it so an edited portctl cannot make check report answers the port never produced.
func ControlSource(crate string) string {
	return `// Command portctl answers calls to the port over stdio: one JSON object per line in, one out.
//
// The protocol is deliberately dull, because every runtime can speak it:
//
//	in:  {"name":"count","args":["a b "]}
//	out: {"ok":2} | {"error":"RangeError: …"} | {"panic":"…"}
//
// It is long-lived: a host starts it once and keeps the pipe open, so the cost is the pipe, not a
// process per call.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	port "` + crate + `"
)

type request struct {
	Name string ` + "`json:\"name\"`" + `
	Args []any  ` + "`json:\"args\"`" + `
}

type reply struct {
	Ok    any    ` + "`json:\"ok,omitempty\"`" + `
	Error string ` + "`json:\"error,omitempty\"`" + `
	Panic string ` + "`json:\"panic,omitempty\"`" + `
}

// tabMode is for runtimes without a JSON reader in their standard library (Java, Kotlin): one line in,
// ` + "`name\\targ\\targ`" + `, one line out, ` + "`ok\\tvalue`" + ` or ` + "`err\\tmessage`" + `. The JSON path stays the default, so every existing
// wrapper is unaffected.
var tabMode = flag.Bool("tab", false, "answer the tab-separated protocol instead of JSON")

func main() {
	flag.Parse()
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 1<<20)
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	enc := json.NewEncoder(out)
	for in.Scan() {
		line := in.Bytes()
		if len(line) == 0 {
			continue
		}
		if *tabMode {
			fields := strings.Split(string(line), "\t")
			args := make([]any, 0, len(fields))
			for _, f := range fields[1:] {
				args = append(args, f)
			}
			r := port.Answer(fields[0], args)
			// Answer returns the reply the JSON path encodes: a map with at most one of ok, error, panic.
			if msg, bad := r["panic"]; bad {
				fmt.Fprintf(out, "err\t%v\n", msg)
			} else if msg, bad := r["error"]; bad {
				fmt.Fprintf(out, "err\t%v\n", msg)
			} else {
				fmt.Fprintf(out, "ok\t%v\n", r["ok"])
			}
			out.Flush()
			continue
		}
		var req request
		if err := json.Unmarshal(line, &req); err != nil {
			enc.Encode(reply{Error: "bad request: " + err.Error()})
			out.Flush()
			continue
		}
		enc.Encode(port.Answer(req.Name, req.Args))
		out.Flush()
	}
}

`
}
