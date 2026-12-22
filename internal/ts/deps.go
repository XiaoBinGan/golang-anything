package ts

import "strings"

// Fit describes how well a Rust crate covers an npm package.
type Fit string

const (
	FitGood    Fit = "good"
	FitPartial Fit = "partial"
	FitNone    Fit = "none"
)

// PackageName returns the package part of a bare import specifier.
func PackageName(specifier string) string {
	parts := strings.SplitN(specifier, "/", 3)
	if strings.HasPrefix(parts[0], "@") && len(parts) >= 2 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}
