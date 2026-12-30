package frontdoor

import (
	"fmt"
	"path/filepath"
	"strings"
)

// UnsupportedShadowAdvice explains why a bridged unit cannot get a generated
// shadow drop-in yet. It mirrors upstream's unsupported_shadow_advice: the
// languages below bind calls when the original loads or compiles, so wiring a
// library unit silently without a shadow would leave the original package
// calling the old code. An empty result means the language needs no advisory.
func UnsupportedShadowAdvice(crateDir string, manifest libraryUnitManifest) string {
	language := strings.ToLower(strings.TrimSpace(manifest.Language))
	crate := manifestName(crateDir, manifest)
	switch language {
	case "powershell":
		return fmt.Sprintf(
			"there is no shadow module for PowerShell yet; once `diff` passes, `golang-anything enable %s` dot-sources %s at the end of the original file",
			crateDir, filepath.Join(crateDir, "ps", crate+".ps1"))
	case "php":
		return fmt.Sprintf(
			"PHP cannot redefine a function once the original is loaded, so there is no shadow module for PHP yet; once `diff` passes, require %s in place of the original files",
			filepath.Join(crateDir, "php", crate+".php"))
	case "swift":
		return fmt.Sprintf(
			"Swift binds calls when it compiles, so there is no shadow module for Swift yet; once `diff` passes, compile %s into the target in place of the original file",
			filepath.Join(crateDir, "swift", crate+".swift"))
	case "csharp", "c#":
		return fmt.Sprintf(
			"C# binds calls when it compiles, so there is no shadow module for C# yet; once `diff` passes, compile %s into the project and call its classes (or alias them with `using`), with the built library next to the app",
			filepath.Join(crateDir, "cs", crate+".cs"))
	}
	return ""
}

// languageDisplayName spells the language the way the error names it in prose.
// Bridged manifests store lowercase identifiers; upstream's Lang::name is the
// display form, such as PHP or C#.
func languageDisplayName(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "php":
		return "PHP"
	case "powershell":
		return "PowerShell"
	case "swift":
		return "Swift"
	case "csharp", "c#":
		return "C#"
	}
	return language
}

// manifestName is the crate folder's name, used to name the language wrapper a
// manual switch needs. A manifest may carry the crate name explicitly.
func manifestName(crateDir string, manifest libraryUnitManifest) string {
	if name := strings.TrimSpace(manifest.Crate); name != "" {
		return name
	}
	return filepath.Base(filepath.Clean(crateDir))
}
