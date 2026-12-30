// Command analyze is the lean analyze-only build. The dispatcher prefers it for `analyze` so a
// plan does not pay the full engine's package initialization.
package main

import (
	"os"

	"github.com/XiaoBinGan/golang-anything/internal/analyzecli"
)

func main() {
	os.Exit(analyzecli.Main(os.Args[1:]))
}
