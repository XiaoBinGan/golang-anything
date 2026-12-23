package frontdoor

import (
	"fmt"
	"path/filepath"
)

// WireRoute registers one HTTP route on a front door. The front door must have
// an http state; its state records the route, the handler that answers it and
// the unit's kill switch. The route is validated with CheckRoutes before the
// state is saved.
func WireRoute(frontDoor, route, handlerName, unit, portModule, portFunc string) (string, error) {
	path, _, err := WireRoutes(frontDoor, []string{route}, handlerName, unit, portModule, portFunc)
	return path, err
}

// WireRoutes registers one or more routes for the same HTTP handler. Routes
// already registered to that handler are kept; the new routes are added after
// overlap and parameter conflicts have been checked. Nothing is written when a
// route is refused. The returned routes are the normalized routes this call
// asked for.
//
// HTTP route wiring updates the state only: the generated HTTP unit glue that
// calls the port is a later porting step. Serve options can dispatch handlers
// registered through ServerOptions.Routes today.
func WireRoutes(frontDoor string, routes []string, handlerName, unit, portModule, portFunc string) (string, []Route, error) {
	if len(routes) == 0 {
		return "", nil, fmt.Errorf("wire route: name at least one route, such as GET /users/{id}")
	}
	if handlerName == "" {
		return "", nil, fmt.Errorf("wire route: the handler name must not be empty")
	}
	dir, err := filepath.Abs(frontDoor)
	if err != nil {
		return "", nil, err
	}
	unlock, err := takeFrontDoorLock(dir)
	if err != nil {
		return "", nil, err
	}
	defer unlock()
	state, err := loadStateDir(dir)
	if err != nil {
		return "", nil, err
	}
	if state.Kind != AppHTTP {
		kind := state.Kind
		if kind == "" {
			kind = AppCLI
		}
		return "", nil, fmt.Errorf(
			"the front door in %s is a %s app: --route wires only http front doors; use --command for %s",
			frontDoor, kind, kind)
	}
	if state.Lifted {
		return "", nil, fmt.Errorf("the front door in %s is lifted: there is no fallback left to wire around", frontDoor)
	}

	requested := make([]Route, 0, len(routes))
	for _, text := range routes {
		route, err := ParseRoute(text)
		if err != nil {
			return "", nil, err
		}
		requested = append(requested, route)
	}

	existingIndex := -1
	for i := range state.Units {
		entry := &state.Units[i]
		if entry.Name != handlerName {
			continue
		}
		if unit != "" && entry.Crate != "" && entry.Crate != unit {
			return "", nil, fmt.Errorf(
				"handler %q already answers for %q, not %q: give this one another --call name",
				handlerName, entry.Crate, unit)
		}
		existingIndex = i
		break
	}

	combined := make([]string, 0, len(requested)+1)
	seen := map[string]bool{}
	if existingIndex >= 0 {
		for _, text := range state.Units[existingIndex].Routes {
			route, err := ParseRoute(text)
			if err != nil {
				return "", nil, fmt.Errorf("the wired route %q in %s is invalid: %w", text, filepath.Join(dir, StateFile), err)
			}
			if !seen[route.Key()] {
				seen[route.Key()] = true
				combined = append(combined, route.Key())
			}
		}
	}
	for _, route := range requested {
		if seen[route.Key()] {
			continue
		}
		seen[route.Key()] = true
		combined = append(combined, route.Key())
	}
	if _, err := CheckRoutes(state, handlerName, combined); err != nil {
		return "", nil, err
	}

	entry := WiredUnit{
		Name:     handlerName,
		Crate:    unit,
		Path:     portModule,
		Commands: []string{},
		Routes:   combined,
	}
	if unit != "" {
		entry.Switch = KillSwitch(unit)
	}
	if existingIndex >= 0 {
		previous := state.Units[existingIndex]
		if entry.Crate == "" {
			entry.Crate = previous.Crate
		}
		if entry.Switch == "" {
			entry.Switch = previous.Switch
		}
		if entry.Path == "" {
			entry.Path = previous.Path
		}
		state.Units[existingIndex] = entry
	} else {
		state.Units = append(state.Units, entry)
	}
	generated := generatedHTTPFrontDoor(dir)
	if generated {
		if _, err := httpRoutesGo(state); err != nil {
			return "", nil, err
		}
	}
	if err := saveStateDir(dir, state); err != nil {
		return "", nil, err
	}
	if generated {
		if err := writeHTTPWiring(dir, state, portModule, portFunc); err != nil {
			return "", nil, err
		}
	}
	return filepath.Join(dir, StateFile), requested, nil
}
