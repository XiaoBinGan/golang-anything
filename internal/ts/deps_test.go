package ts

import "testing"

func TestPackageName(t *testing.T) {
	for in, want := range map[string]string{"yaml": "yaml", "svelte/compiler": "svelte", "@x18n/core": "@x18n/core", "@x18n/builtins/presets": "@x18n/builtins"} {
		if got := PackageName(in); got != want {
			t.Errorf("%q => %q want %q", in, got, want)
		}
	}
}
