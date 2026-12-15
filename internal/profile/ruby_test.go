package profile

import "testing"

func TestIsRubyWorkload(t *testing.T) {
	cases := []struct {
		command []string
		script  string
		ok      bool
	}{
		{[]string{"ruby", "workload.rb", "--n", "3"}, "workload.rb", true},
		{[]string{"/opt/homebrew/bin/ruby", "w.rb"}, "w.rb", true},
		{[]string{"workload.rb", "a"}, "workload.rb", true},
		{[]string{"ruby", "-e", "puts 1"}, "", false},
		{[]string{"node", "workload.js"}, "", false},
	}
	for _, c := range cases {
		script, _, ok := isRubyWorkload(c.command)
		if ok != c.ok || script != c.script {
			t.Errorf("isRubyWorkload(%v) = (%q, %v), want (%q, %v)", c.command, script, ok, c.script, c.ok)
		}
	}
}
