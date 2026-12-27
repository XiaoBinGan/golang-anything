package ts

import "runtime"

// BatchWorkers chooses how many files one parse batch works on at once. A small repository is
// dominated by per-parser setup and scheduler cost, so two workers give nearly all of the wall-time
// gain without making every core decode the same fixed overhead; larger trees need four or all
// available processors to keep the wall clock down. Both the in-process parser and the helper use
// this one policy so a build does not silently choose a different fan-out from the other.
func BatchWorkers(files int) int {
	if files < 1 {
		return 1
	}
	limit := 2
	if files >= 512 {
		limit = 4
	}
	if files >= 2048 {
		limit = runtime.GOMAXPROCS(0)
	}
	if available := runtime.GOMAXPROCS(0); limit > available {
		limit = available
	}
	if limit > files {
		limit = files
	}
	if limit < 1 {
		limit = 1
	}
	return limit
}
