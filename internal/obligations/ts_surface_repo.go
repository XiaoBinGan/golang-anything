package obligations

import (
	"os"
	"path/filepath"
	"strings"
)

// scannedTS is one file's bounded surface with the repository-relative slash path used in ids.
type scannedTS struct {
	path string
	scan tsScan
}

func tsSurfaceFile(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".d.ts") {
		return false
	}
	for _, suffix := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

// tsScanHasCLI reports whether any source file read arguments or imported an argument parser.
func tsScanHasCLI(scan []scannedTS) bool {
	for _, s := range scan {
		if s.scan.HasCLI {
			return true
		}
	}
	return false
}

// tsScanHasServer reports whether any source file imported a route framework or serves raw
// HTTP. A server entry point with no recognised route stays unresolved instead of none-found.
func tsScanHasServer(scan []scannedTS) bool {
	for _, s := range scan {
		if s.scan.HasServer {
			return true
		}
	}
	return false
}

// scanTSRepository walks a TS/JS project and returns each source file's bounded surface. Test
// files are included: they can read environment variables and declare surface like any other.
// A generated dependency or build directory is skipped, as in the Python reader.
func scanTSRepository(root string) ([]scannedTS, bool) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "dist", "build", "out", "coverage",
				".next", ".nuxt", ".svelte-kit", ".turbo", ".cache":
				return filepath.SkipDir
			}
			return nil
		}
		if !tsSurfaceFile(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || strings.HasPrefix(rel, "..") {
			return nil
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, false
	}
	var out []scannedTS
	for _, rel := range files {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			var scan tsScan
			scan.Unresolved = append(scan.Unresolved, pythonUnresolved{
				Family: FamilyEnv, Line: 1,
				Reason: "the file could not be read; its environment surface is not enumerated",
			})
			out = append(out, scannedTS{path: rel, scan: scan})
			continue
		}
		scan, ok := scanTSSurface(rel, string(raw))
		if !ok {
			return nil, false
		}
		out = append(out, scannedTS{path: rel, scan: scan})
	}
	return out, true
}
