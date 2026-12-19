package profile

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestScalaProfilerFindsHotFunction(t *testing.T) {
	scalaCLI, err := exec.LookPath("scala-cli")
	if err != nil {
		t.Skip("scala-cli is not installed")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "Hot.scala")
	src := "object Hot {\n  def hot(n: Int): Int = { var s = 0; var i = 0; while (i < n) { s += i; i += 1 }; s }\n}\nobject Main { def main(args: Array[String]): Unit = { println(Hot.hot(50000000)) } }\n"
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(Options{Repo: dir, Command: []string{scalaCLI, "run", "--server=false", script}, Top: 5})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range rep.Hot {
		if h.Function == "hot" && h.File == "Hot.scala" {
			return
		}
	}
	t.Fatalf("profile did not report hot in Hot.scala: %+v", rep.Hot)
}
