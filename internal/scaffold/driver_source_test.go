package scaffold

import (
	"strings"
	"testing"
)

func TestDriverSourceUsesCrateModulePath(t *testing.T) {
	src := DriverSource("example.com/app/go-ports/u")
	if !strings.Contains(src, `"example.com/app/go-ports/u"`) {
		t.Fatalf("DriverSource did not use the crate module path")
	}
	if !strings.Contains(src, "func main()") {
		t.Fatalf("DriverSource is not the driver main")
	}
}
