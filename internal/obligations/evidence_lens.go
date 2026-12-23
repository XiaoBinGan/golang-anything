// This file ports the load and recorded/explained query half of upstream
// src/obligations/evidence/lens.rs. Lens::load canonicalizes the repository root, reads the
// recorded sources once, and prepares the CLI and route indexes from the ledger. The recorded
// queries use the already-ported body digest, CLI stdin, and HTTP body checks; the explained
// queries ask the same indexes whether the registry covers a line that no case records.
//
// The gain aggregation stays in evidence_gains.go, and the environment verdict and presentation
// of the fallback journal remain outside this bounded port. The HTTP route index here is the
// port that does not take the app recording config, matching newEvidenceRouteIndex.

package obligations

import (
	"errors"
	"fmt"
	"path/filepath"
)

// evidenceLens is upstream lens::Lens: the repository root, the sources read from it, and the
// prepared CLI and route indexes of the ledger.
type evidenceLens struct {
	root    string
	sources evidenceSources
	cli     evidenceCLIIndex
	http    evidenceRouteIndex
}

// newEvidenceLens prepares the indexes for an already-read source set. root must already be
// canonical, as it is after evidenceLoadLens.
func newEvidenceLens(root string, ledger Ledger, sources evidenceSources) evidenceLens {
	requests := make([]evidenceHTTPCase, 0, len(sources.HTTP))
	for _, request := range sources.HTTP {
		requests = append(requests, evidenceHTTPCase{
			Name:   request.Name,
			Method: request.Method,
			Path:   request.Path,
			Status: request.Status,
		})
	}
	return evidenceLens{
		root:    root,
		sources: sources,
		cli:     newEvidenceCLIIndex(ledger, sources.CLI),
		http:    newEvidenceRouteIndex(ledger, requests),
	}
}

// evidenceLoadLens is upstream Lens::load: canonicalize root (naming the root when its links
// cannot be resolved), read the recorded sources with the supplied readers, and prepare the
// indexes. A source read error stops the load so that no case is silently treated as absent.
func evidenceLoadLens(root string, ledger Ledger, readers evidenceSourceCaseReaders) (evidenceLens, error) {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return evidenceLens{}, fmt.Errorf("finding %s: %w", root, err)
	}
	sources, err := evidenceReadSources(resolved, readers)
	if err != nil {
		return evidenceLens{}, err
	}
	return newEvidenceLens(resolved, ledger, sources), nil
}

// cliRecorded reports whether a recorded CLI case has exactly these arguments, exits 0, adds no
// environment variables, and, when stdin is given, sends the same length and digest. A case
// whose stdin file is refused records nothing.
func (l evidenceLens) cliRecorded(args []string, stdin *evidenceDigest) bool {
	return evidenceCLIRecorded(l.root, l.sources.CLI, args, stdin)
}

// httpRecorded reports whether a recorded HTTP case has the same method and full path (query
// included), a 2xx response, and the same body; no body matches no digest.
func (l evidenceLens) httpRecorded(method, target string, body *evidenceDigest) bool {
	return evidenceHTTPRecorded(l.sources.HTTP, method, target, body)
}

// cliExplained reports whether the registry explains the command line. A nil error means it
// does; otherwise the error carries the index's reason, matching cli::Index::explains.
func (l evidenceLens) cliExplained(args []string) error {
	if why := l.cli.explains(args); why != "" {
		return errors.New(why)
	}
	return nil
}

// httpExplained returns the route when the registry explains the request, or an error why not.
// target may carry a query or a fragment.
func (l evidenceLens) httpExplained(method, target string) (string, error) {
	return l.http.explains(method, target)
}
