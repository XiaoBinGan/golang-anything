package httpflow

import "fmt"

// Step is one request in a sequential flow. Flow is nil for a static request;
// its path is then sent literally and contributes no graph edges.
type Step struct {
	Name string
	Path string
	Flow *Flow
}

// DependencyKind says how a later step consumes an earlier response binding.
type DependencyKind string

const (
	// PathDependency is a {{name}} placeholder in a later request path.
	PathDependency DependencyKind = "path"
	// ResponseDependency is a JSON response pointer bound to a capture, from
	// either capture or response_refs; the bound value is replaced by a marker.
	ResponseDependency DependencyKind = "response_ref"
)

// Capture records which step introduced a binding.
type Capture struct {
	Name    string
	Pointer string
	Step    string
}

// Dependency is one edge from a capture producer to the step that consumes it.
// Pointer is set for a response dependency; path bindings identify only the name.
type Dependency struct {
	Name     string
	Pointer  string
	Kind     DependencyKind
	Consumer string
	Producer string
}

// Graph is a validated sequence of flow steps with explicit capture and
// dependency edges. The graph is immutable once built.
type Graph struct {
	steps        []string
	captures     []Capture
	dependencies []Dependency
}

// BuildGraph validates every flow step in name order and records the capture
// and dependency edges. Path bindings must refer to an earlier step, while a
// response_refs entry may refer to a capture made by the same step. Nothing is
// returned on failure, so callers can reject the sequence before starting a
// server or sending any mutating request.
func BuildGraph(steps []Step) (*Graph, error) {
	graph := &Graph{}
	names := make(map[string]struct{})
	producers := make(map[string]string)
	seenSteps := make(map[string]struct{}, len(steps))
	for index, step := range steps {
		name := step.Name
		if name == "" {
			name = fmt.Sprintf("step-%d", index+1)
		}
		if _, duplicate := seenSteps[name]; duplicate {
			return nil, fmt.Errorf("duplicate flow step %q", name)
		}
		seenSteps[name] = struct{}{}
		graph.steps = append(graph.steps, name)
		if step.Flow == nil {
			continue
		}
		flow := *step.Flow
		if err := flow.Validate(step.Path, names); err != nil {
			return nil, fmt.Errorf("flow step %q: %w", name, err)
		}
		refs, err := pathRefs(step.Path)
		if err != nil {
			return nil, fmt.Errorf("flow step %q: %w", name, err)
		}
		for _, ref := range refs {
			graph.dependencies = append(graph.dependencies, Dependency{
				Name:     ref.name,
				Kind:     PathDependency,
				Consumer: name,
				Producer: producers[ref.name],
			})
		}
		for _, captureName := range sortedKeys(flow.Capture) {
			pointer := flow.Capture[captureName]
			producers[captureName] = name
			graph.captures = append(graph.captures, Capture{Name: captureName, Pointer: pointer, Step: name})
		}
		references, err := flow.References()
		if err != nil {
			return nil, fmt.Errorf("flow step %q: %w", name, err)
		}
		for _, pointer := range sortedKeys(references) {
			binding := references[pointer]
			graph.dependencies = append(graph.dependencies, Dependency{
				Name:     binding,
				Pointer:  pointer,
				Kind:     ResponseDependency,
				Consumer: name,
				Producer: producers[binding],
			})
		}
	}
	return graph, nil
}

// Steps returns the graph's step names in execution order, including static
// steps that have no flow edges.
func (g *Graph) Steps() []string {
	if g == nil {
		return nil
	}
	return append([]string(nil), g.steps...)
}

// Captures returns every captured binding in producer order.
func (g *Graph) Captures() []Capture {
	if g == nil {
		return nil
	}
	return append([]Capture(nil), g.captures...)
}

// Dependencies returns every capture-to-consumer edge in execution order, with
// path bindings before captures and response_refs within one step.
func (g *Graph) Dependencies() []Dependency {
	if g == nil {
		return nil
	}
	return append([]Dependency(nil), g.dependencies...)
}
