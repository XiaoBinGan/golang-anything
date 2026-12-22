package frontdoor

import (
	"fmt"
	"sort"
)

type stateRouteOwner struct {
	unit       string
	switchName string
}

// bindStateHTTPRoutes matches handlers supplied through ServerOptions.Routes
// against the routes wired in an http front door state. The state remains the
// source of which routes exist: a handler for an unregistered route is refused,
// and every wired route needs a handler before the server starts.
func bindStateHTTPRoutes(frontDoor string, state State, registered []HTTPRoute) ([]HTTPRoute, error) {
	owners := map[string]stateRouteOwner{}
	for _, entry := range state.Units {
		switchName := entry.Switch
		if switchName == "" && entry.Crate != "" {
			switchName = KillSwitch(entry.Crate)
		}
		for _, text := range entry.Routes {
			route, err := ParseRoute(text)
			if err != nil {
				return nil, fmt.Errorf("front door in %s: wired route %q of %s is invalid: %w", frontDoor, text, entry.Name, err)
			}
			if previous, exists := owners[route.Key()]; exists {
				return nil, fmt.Errorf(
					"front door in %s wires route `%s` to both %s and %s", frontDoor, route.Key(), previous.unit, entry.Name)
			}
			owners[route.Key()] = stateRouteOwner{unit: entry.Name, switchName: switchName}
		}
	}

	bound := make([]HTTPRoute, 0, len(registered))
	seen := map[string]bool{}
	for _, handler := range registered {
		if handler.Handler == nil {
			return nil, fmt.Errorf("front door HTTP route %q has no handler", handler.Route.Key())
		}
		route, err := ParseRoute(handler.Route.Key())
		if err != nil {
			return nil, err
		}
		if seen[route.Key()] {
			return nil, fmt.Errorf("front door HTTP route `%s` is registered twice", route.Key())
		}
		seen[route.Key()] = true
		owner, ok := owners[route.Key()]
		if !ok {
			return nil, fmt.Errorf(
				"route `%s` is not wired in the front door at %s: wire it with `front-door wire --route %s` before serving it",
				route.Key(), frontDoor, route.Key())
		}
		if handler.Unit != "" && handler.Unit != owner.unit {
			return nil, fmt.Errorf(
				"route `%s` is wired to %s in %s, not %s", route.Key(), owner.unit, frontDoor, handler.Unit)
		}
		handler.Route = route
		if handler.Unit == "" {
			handler.Unit = owner.unit
		}
		if handler.Switch == "" {
			handler.Switch = owner.switchName
		}
		bound = append(bound, handler)
	}

	missing := make([]string, 0)
	for key := range owners {
		if !seen[key] {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf(
			"front door in %s has wired route `%s` without a handler: supply an HTTPRoute for every wired route through ServerOptions.Routes",
			frontDoor, missing[0])
	}
	return bound, nil
}

func stateHasWiredRoutes(state State) bool {
	for _, entry := range state.Units {
		if len(entry.Routes) > 0 {
			return true
		}
	}
	return false
}
