//go:build cgo

package ts

import "testing"

func TestJavaExportsRecordInterfaceEnumAndNestedTypes(t *testing.T) {
	tests := []struct {
		name, file, source, want string
		receiver                 string
	}{
		{
			name: "record", file: "Point.java",
			source: "package acme;\npublic record Point(int x, int y) {\n" +
				"  public static Point origin() { return new Point(0, 0); }\n" +
				"  public static int sum(int a, int b) { return a + b; }\n}\n",
			want: "sum",
		},
		{
			name: "interface", file: "Ops.java",
			source: "package acme;\npublic interface Ops {\n" +
				"  static int twice(int n) { return n * 2; }\n  int instance();\n" +
				"  private static int hidden() { return 0; }\n}\n",
			want: "twice",
		},
		{
			name: "enum", file: "Color.java",
			source: "package acme;\npublic enum Color {\n  RED;\n" +
				"  public static int weight() { return 1; }\n}\n",
			want: "weight",
		},
		{
			name: "nested", file: "Outer.java",
			source: "package acme;\npublic class Outer {\n" +
				"  public static int top() { return 1; }\n" +
				"  public static class Inner { public static int twice(int n) { return n * 2; } }\n}\n",
			want: "twice", receiver: "Outer.Inner",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			file, err := ParseSource([]byte(tc.source), Java, tc.file)
			if err != nil {
				t.Fatal(err)
			}
			for _, fn := range file.Fns {
				if fn.Name != tc.want {
					continue
				}
				if tc.receiver != "" && fn.Receiver != tc.receiver {
					t.Errorf("receiver = %q, want %q", fn.Receiver, tc.receiver)
				}
				return
			}
			t.Fatalf("export %q not found in %+v", tc.want, file.Fns)
		})
	}
}
