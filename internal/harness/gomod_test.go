package harness

import "testing"

func TestLocalModuleVersionFollowsTheMajorVersionInThePath(t *testing.T) {
	for _, tc := range []struct {
		module string
		want   string
	}{
		{"example.com/m", "v0.0.0"},
		{"example.com/m/v2", "v2.0.0"},
		{"gopkg.in/yaml.v3", "v3.0.0"},
		{"gopkg.in/check.v1-unstable", "v1.0.0"},
		{"example.com/v2ray", "v0.0.0"},
		// Negative controls: only the whole major suffix counts, and a
		// trailing -unstable is removed repeatedly as Rust's trim_end_matches does.
		{"gopkg.in/yaml.v3-unstable-unstable", "v3.0.0"},
		{"example.com/m/v02", "v2.0.0"},
		{"example.com/m/v", "v0.0.0"},
		{"example.com/m/v2/extra", "v0.0.0"},
		{"gopkg.in/yaml.v3-beta", "v0.0.0"},
		{"gopkg.in/yaml.v3/v4", "v0.0.0"},
		{"example.com/m/v999999999999999999999999999999", "v0.0.0"},
	} {
		if got := LocalModuleVersion(tc.module); got != tc.want {
			t.Errorf("LocalModuleVersion(%q) = %q, want %q", tc.module, got, tc.want)
		}
	}
}

func TestGoModDirectiveReadsFirstValuedLine(t *testing.T) {
	for _, tc := range []struct {
		name      string
		goMod     string
		directive string
		want      string
		wantOK    bool
	}{
		{"plain", "module example.com/demo\n\ngo 1.24\n", "module", "example.com/demo", true},
		{"bom", "\ufeffmodule example.com/demo\n", "module", "example.com/demo", true},
		{"crlf and tabs", "module\texample.com/demo\r\n\r\ngo\t1.24\r\n", "go", "1.24", true},
		{"comment lines", "// module example.com/commented\nmodule example.com/real\n", "module", "example.com/real", true},
		{"inline comment", "module example.com/real // dependency name\n", "module", "example.com/real", true},
		{"empty directive first", "module\nmodule example.com/later\n", "module", "example.com/later", true},
		{"comment-only value", "module // no value yet\nmodule example.com/later\n", "module", "example.com/later", true},
		{"exact directive word", "modulex example.com/not-it\nmodule example.com/real\n", "module", "example.com/real", true},
		{"quoted path", `module "example.test/quoted"//comment` + "\n", "module", `"example.test/quoted"`, true},
		{"escaped path", "module \"example.test/\\x71uoted\"\n", "module", `"example.test/\x71uoted"`, true},
		{"block comment is not a directive", "/* module example.com/not-it */\n", "module", "", false},
		{"only a comment", "// module example.com/not-it\n", "module", "", false},
		{"missing value", "module   \n", "module", "", false},
		{"prefix is not the directive", "require example.com/dep v1.0.0\n", "module", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := GoModDirective(tc.goMod, tc.directive)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("GoModDirective(%q, %q) = %q, %v; want %q, %v", tc.goMod, tc.directive, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestGoModulePathUnquotesOnlyValidGoStringLiterals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		goMod  string
		want   string
		wantOK bool
	}{
		{"plain", "module example.com/demo\n", "example.com/demo", true},
		{"quoted and commented", `module "example.test/quoted"//comment`, "example.test/quoted", true},
		{"escaped quotes", "module \"example.test/\\x71uoted\"\n", "example.test/quoted", true},
		{"unicode escape", "module \"example.test/\\u0061\"\n", "example.test/a", true},
		{"empty quoted path", "module \"\"\n", "", true},
		{"invalid escape", "module \"bad\\xZZ\"\n", "", false},
		{"unterminated quote", "module \"bad\n", "", false},
		{"missing module line", "go 1.24\n", "", false},
		{"quoted-looking unquoted token", "module 'x'\n", "'x'", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := GoModulePath(tc.goMod)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("GoModulePath(%q) = %q, %v; want %q, %v", tc.goMod, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}
