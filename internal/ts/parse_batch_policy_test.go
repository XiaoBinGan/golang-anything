package ts

import (
	"runtime"
	"testing"
)

func TestBatchWorkersScaleWithRepositorySizeWithinAvailableCPUs(t *testing.T) {
	available := runtime.GOMAXPROCS(0)
	if got := BatchWorkers(0); got != 1 {
		t.Fatalf("empty batch workers = %d, want 1", got)
	}
	previous := 0
	for _, files := range []int{1, 64, 240, 511, 512, 1024, 2047, 2048, 4096} {
		got := BatchWorkers(files)
		if got < 1 || got > files || got > available {
			t.Fatalf("BatchWorkers(%d) = %d, available=%d", files, got, available)
		}
		if got < previous {
			t.Fatalf("BatchWorkers(%d) = %d decreased from %d", files, got, previous)
		}
		previous = got
	}
	if available >= 4 && BatchWorkers(512) <= BatchWorkers(511) {
		t.Fatalf("512 files did not raise the worker fan-out: 511=%d 512=%d", BatchWorkers(511), BatchWorkers(512))
	}
	if available >= 4 && BatchWorkers(2048) != available {
		t.Fatalf("2048 files workers = %d, want all %d processors", BatchWorkers(2048), available)
	}
}
