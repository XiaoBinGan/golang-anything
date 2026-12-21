package routeparams

import "testing"

func TestPathParams(t *testing.T) {
	got := PathParams("/users/{id}/files/{*rest}", "/users/a%20b/files/a/b")
	if got["id"] != "a b" || got["rest"] != "a/b" {
		t.Fatalf("got=%v", got)
	}
	got = PathParams("/x/pre{name}.json", "/x/preab.json")
	if got["name"] != "ab" {
		t.Fatalf("got=%v", got)
	}
}
