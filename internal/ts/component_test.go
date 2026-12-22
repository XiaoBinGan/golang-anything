package ts

import (
	"strings"
	"testing"
)

func TestScriptOfComponent(t *testing.T) {
	sfc := "<template>\n<div/>\n</template>\n<script setup lang=\"ts\">\nimport x from './x'\n</script>\n"
	got := ScriptOf("App.vue", sfc)
	lines := strings.Split(got, "\n")
	if len(lines) < 5 || lines[4] != "import x from './x'" {
		t.Fatalf("got=%q", got)
	}
	one := ScriptOf("App.svelte", "<script>a</script><script>b</script>")
	if strings.Contains(one, "ab") || strings.Count(one, "\n") != 0 {
		t.Fatalf("got=%q", one)
	}
}
