package ts

import (
	"reflect"
	"testing"
)

func goThrows(t *testing.T, src string) map[string][]int {
	t.Helper()
	f := parseGoSource([]byte(src), "go_sample.go")
	out := map[string][]int{}
	for _, fn := range f.Fns {
		out[fn.Name] = fn.ThrowLines
	}
	return out
}

func TestGoErrorReturningFunctionsRecordThrowLines(t *testing.T) {
	src := `package sample

import (
	"errors"
	"fmt"
)

func Ok(x int) int { return x }

func Parse(s string) (int, error) {
	if s == "" {
		return 0, errors.New("empty")
	}
	if s == "fmt" {
		return 0, fmt.Errorf("bad %s", s)
	}
	return 1, nil
}

func Wrap(s string) (string, error) {
	n, err := Parse(s)
	if err != nil {
		return "", wrap(err)
	}
	return fmt.Sprint(n), nil
}

func Bare() error { return nil }
`
	got := goThrows(t, src)
	if len(got["Ok"]) != 0 {
		t.Fatalf("a function without an error result has throw lines: %v", got["Ok"])
	}
	if want := []int{12, 15}; !reflect.DeepEqual(got["Parse"], want) {
		t.Fatalf("Parse throw lines = %v, want %v", got["Parse"], want)
	}
	// `return "", wrap(err)` carries the err identifier; fmt.Sprint is not an error site.
	if want := []int{23}; !reflect.DeepEqual(got["Wrap"], want) {
		t.Fatalf("Wrap throw lines = %v, want %v", got["Wrap"], want)
	}
	// An error-returning function with no site still has the signature as its error path.
	if len(got["Bare"]) != 1 || got["Bare"][0] != 28 {
		t.Fatalf("Bare throw lines = %v, want [28]", got["Bare"])
	}
}

func TestGoErrorPathsIgnoreCommentsAndStrings(t *testing.T) {
	src := `package sample

func Parse(s string) (int, error) {
	// return 0, errors.New("in a comment")
	msg := "return err and fmt.Errorf here"
	_ = msg
	return 1, nil
}
`
	got := goThrows(t, src)
	if len(got["Parse"]) != 1 || got["Parse"][0] != 3 {
		t.Fatalf("Parse throw lines = %v, want only the signature [3]", got["Parse"])
	}
}

func TestBlockedGoFunctionDoesNotDemandAnErrorCase(t *testing.T) {
	src := `package sample

func Many() (int, int, error) {
	return 0, 0, nil
}
`
	got := goThrows(t, src)
	if len(got["Many"]) != 0 {
		t.Fatalf("blocked function recorded throw lines: %v", got["Many"])
	}
}
