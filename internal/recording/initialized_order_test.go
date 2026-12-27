package recording

import (
	"strings"
	"testing"
)

func TestInspectCasesPythonInitializedPreservesObjectKeyOrder(t *testing.T) {
	manifest := InspectionManifest{Language: LangPython}
	const mismatch = "must match the original arguments and preserve each imported class and module"
	for _, tc := range []struct {
		name string
		line string
		bad  bool
	}{
		{
			name: "matching order and a different field order",
			line: `{"fn":"f","args":[{"a":1,"b":2}],"kwargs":{"x":{"p":1,"q":2}},"python_initialized":{"kwargs":{"x":{"p":1,"q":2}},"args":[{"a":1,"b":2}]},"ok":1}`,
		},
		{
			name: "reordered keyword arguments",
			line: `{"fn":"f","args":[],"kwargs":{"x":{"p":1,"q":2},"y":3},"python_initialized":{"kwargs":{"y":3,"x":{"p":1,"q":2}}},"ok":1}`,
			bad:  true,
		},
		{
			name: "reordered nested argument object",
			line: `{"fn":"f","args":[{"a":1,"b":2}],"python_initialized":{"args":[{"b":2,"a":1}]},"ok":1}`,
			bad:  true,
		},
		{
			name: "reordered escaped literal dictionary",
			line: `{"fn":"f","args":[{"$object":{"a":1,"b":2}}],"python_initialized":{"args":[{"$object":{"b":2,"a":1}}]},"ok":1}`,
			bad:  true,
		},
		{
			name: "dataclass attrs may change and its descriptor keys may move",
			line: `{"fn":"f","args":[{"attrs":{"x":1},"$object":{"$module":"m","name":"C"}}],"python_initialized":{"args":[{"attrs":{"x":2},"$object":{"name":"C","$module":"m"}}]},"ok":1}`,
		},
		{
			name: "reordered class call argument",
			line: `{"class":"C","ctor":[],"calls":[{"method":"m","args":[{"a":1,"b":2}]}],"python_initialized":{"calls":{"0":[{"b":2,"a":1}]}},"results":[{"ok":1},{"ok":2}]}`,
			bad:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := InspectCases(tc.line, manifest, false, ".")
			if tc.bad {
				if len(v.Problems) != 1 || !strings.Contains(v.Problems[0], mismatch) {
					t.Fatalf("InspectCases problems = %#v, want the python_initialized order refusal", v.Problems)
				}
			} else if len(v.Problems) != 0 {
				t.Fatalf("InspectCases problems = %#v, want a valid snapshot", v.Problems)
			}
		})
	}
}
