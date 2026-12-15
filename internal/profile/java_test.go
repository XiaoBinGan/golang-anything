package profile

import "testing"

func TestIsJavaWorkload(t *testing.T) {
	if !isJavaWorkload([]string{"java", "-cp", "out", "Work"}) {
		t.Error("java command not recognised")
	}
	if !isJavaWorkload([]string{"/opt/homebrew/opt/openjdk@11/bin/java", "Work"}) {
		t.Error("full java path not recognised")
	}
	if isJavaWorkload([]string{"javac", "Work.java"}) || isJavaWorkload([]string{"java"}) {
		t.Error("javac or a bare java should not be a workload")
	}
}

func TestSummariseJavaUsesTheTopFrame(t *testing.T) {
	raw := []byte(`{"recording":{"events":[
	  {"values":{"stackTrace":{"frames":[
	    {"method":{"name":"hot","type":{"name":"Work"}},"lineNumber":4},
	    {"method":{"name":"main","type":{"name":"Work"}},"lineNumber":10}
	  ]}}},
	  {"values":{"stackTrace":{"frames":[
	    {"method":{"name":"hot","type":{"name":"Work"}},"lineNumber":4}
	  ]}}}
	]}}`)
	hot, samples, err := summariseJava(raw)
	if err != nil {
		t.Fatal(err)
	}
	if samples != 2 || len(hot) != 1 || hot[0].Function != "hot" || hot[0].Share != 100 {
		t.Fatalf("hot=%+v samples=%d, want one hot() at 100%%", hot, samples)
	}
	if hot[0].File != "Work.java" || hot[0].Line != 4 {
		t.Errorf("file/line = %s:%d, want Work.java:4", hot[0].File, hot[0].Line)
	}
}
