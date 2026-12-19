package profile

import (
	"path/filepath"
	"strings"
)

// isScalaWorkload recognizes scala-cli run with a .scala/.sc source.
func isScalaWorkload(command []string) bool {
	if len(command) == 0 {
		return false
	}
	base := filepath.Base(command[0])
	if base != "scala-cli" && base != "scala" {
		return false
	}
	for _, a := range command[1:] {
		if strings.HasSuffix(a, ".scala") || strings.HasSuffix(a, ".sc") {
			return true
		}
	}
	return false
}

// scalaProfileArgs runs the app on the system JVM with JFR enabled and interpretation, so short Scala
// methods are not inlined out of JFR samples.
func scalaProfileArgs(command []string, jfrPath string) []string {
	args := []string{"run", "--server=false", "--jvm", "system", "--java-opt=-Xint",
		"--java-opt=-XX:StartFlightRecording=filename=" + jfrPath + ",settings=profile"}
	if len(command) > 2 && command[1] == "run" {
		return append(args, command[2:]...)
	}
	if len(command) > 2 {
		return append(args, command[1:]...)
	}
	return args
}
