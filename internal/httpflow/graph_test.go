package httpflow

import (
	"reflect"
	"strings"
	"testing"
)

func TestBuildGraphModelsUpstreamItemFlow(t *testing.T) {
	create := &Flow{ExpectStatus: 201, Capture: map[string]string{"item": "/id"}}
	read := &Flow{ExpectStatus: 200, ResponseRefs: map[string]string{"/id": "item"}}
	steps := []Step{
		{Name: "01-create", Path: "/items", Flow: create},
		{Name: "02-read", Path: "/items/{{item}}", Flow: read},
		{Name: "03-close", Path: "/items/{{item}}/close", Flow: &Flow{ExpectStatus: 200}},
		{Name: "04-confirm", Path: "/items/{{item}}", Flow: read},
		{Name: "05-delete", Path: "/items/{{item}}/delete", Flow: &Flow{ExpectStatus: 200}},
	}
	graph, err := BuildGraph(steps)
	if err != nil {
		t.Fatalf("BuildGraph: %v", err)
	}
	wantCaptures := []Capture{{Name: "item", Pointer: "/id", Step: "01-create"}}
	if !reflect.DeepEqual(graph.Captures(), wantCaptures) {
		t.Fatalf("captures=%+v, want %+v", graph.Captures(), wantCaptures)
	}
	wantDependencies := []Dependency{
		{Name: "item", Pointer: "/id", Kind: ResponseDependency, Consumer: "01-create", Producer: "01-create"},
		{Name: "item", Kind: PathDependency, Consumer: "02-read", Producer: "01-create"},
		{Name: "item", Pointer: "/id", Kind: ResponseDependency, Consumer: "02-read", Producer: "01-create"},
		{Name: "item", Kind: PathDependency, Consumer: "03-close", Producer: "01-create"},
		{Name: "item", Kind: PathDependency, Consumer: "04-confirm", Producer: "01-create"},
		{Name: "item", Pointer: "/id", Kind: ResponseDependency, Consumer: "04-confirm", Producer: "01-create"},
		{Name: "item", Kind: PathDependency, Consumer: "05-delete", Producer: "01-create"},
	}
	if !reflect.DeepEqual(graph.Dependencies(), wantDependencies) {
		t.Fatalf("dependencies=%+v, want %+v", graph.Dependencies(), wantDependencies)
	}
	if got := graph.Steps(); !reflect.DeepEqual(got, []string{"01-create", "02-read", "03-close", "04-confirm", "05-delete"}) {
		t.Fatalf("steps=%v", got)
	}
}

func TestBuildGraphAllowsSameStepResponseReference(t *testing.T) {
	flow := &Flow{
		ExpectStatus: 200,
		Capture:      map[string]string{"id": "/id"},
		ResponseRefs: map[string]string{"/id": "id"},
	}
	graph, err := BuildGraph([]Step{{Name: "read", Path: "/items", Flow: flow}})
	if err != nil {
		t.Fatalf("BuildGraph: %v", err)
	}
	deps := graph.Dependencies()
	if len(deps) != 1 || deps[0].Consumer != "read" || deps[0].Producer != "read" {
		t.Fatalf("dependencies=%+v", deps)
	}
}

func TestBuildGraphRefusesInvalidSequencesBeforeExecution(t *testing.T) {
	capture := &Flow{ExpectStatus: 200, Capture: map[string]string{"item": "/id"}}
	tests := []struct {
		name  string
		steps []Step
		want  string
	}{
		{
			name: "dependency on later capture",
			steps: []Step{
				{Name: "read", Path: "/items/{{item}}", Flow: &Flow{ExpectStatus: 200}},
				{Name: "create", Path: "/items", Flow: capture},
			},
			want: "no earlier capture",
		},
		{
			name: "missing response binding",
			steps: []Step{
				{Name: "read", Path: "/items", Flow: &Flow{ExpectStatus: 200, ResponseRefs: map[string]string{"/id": "item"}}},
				{Name: "create", Path: "/items", Flow: capture},
			},
			want: "response reference item has no capture",
		},
		{
			name: "duplicate capture in a later step",
			steps: []Step{
				{Name: "first", Path: "/items", Flow: capture},
				{Name: "second", Path: "/items", Flow: capture},
			},
			want: "duplicate capture item",
		},
		{
			name: "conflicting response bindings",
			steps: []Step{{
				Name: "create",
				Path: "/items",
				Flow: &Flow{
					ExpectStatus: 200,
					Capture:      map[string]string{"item": "/id"},
					ResponseRefs: map[string]string{"/id": "other"},
				},
			}},
			want: "conflicting response bindings at /id",
		},
		{
			name: "duplicate step name",
			steps: []Step{
				{Name: "same", Path: "/a"},
				{Name: "same", Path: "/b"},
			},
			want: "duplicate flow step",
		},
		{
			name: "bad path",
			steps: []Step{{
				Name: "read",
				Path: "/items/{{item}}x",
				Flow: &Flow{ExpectStatus: 200},
			}},
			want: "complete path segment",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			graph, err := BuildGraph(test.steps)
			if graph != nil || err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("graph=%+v err=%v, want %q", graph, err, test.want)
			}
		})
	}
}

func TestBuildGraphLeavesStaticRequestPathsAlone(t *testing.T) {
	graph, err := BuildGraph([]Step{
		{Name: "static", Path: "/literal/{{not-a-binding}}"},
		{Name: "", Path: "/generated"},
	})
	if err != nil {
		t.Fatalf("BuildGraph: %v", err)
	}
	if len(graph.Captures()) != 0 || len(graph.Dependencies()) != 0 {
		t.Fatalf("static paths produced edges: captures=%v deps=%v", graph.Captures(), graph.Dependencies())
	}
	if got := graph.Steps(); !reflect.DeepEqual(got, []string{"static", "step-2"}) {
		t.Fatalf("steps=%v", got)
	}
}

func TestGraphAccessorsReturnCopies(t *testing.T) {
	graph, err := BuildGraph([]Step{{
		Name: "create",
		Path: "/items",
		Flow: &Flow{ExpectStatus: 200, Capture: map[string]string{"item": "/id"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	graph.Steps()[0] = "changed"
	graph.Captures()[0].Name = "changed"
	graph.Dependencies()[0].Name = "changed"
	if graph.Steps()[0] != "create" || graph.Captures()[0].Name != "item" || graph.Dependencies()[0].Name != "item" {
		t.Fatalf("graph mutated through accessors: %v %+v %+v", graph.Steps(), graph.Captures(), graph.Dependencies())
	}
}
