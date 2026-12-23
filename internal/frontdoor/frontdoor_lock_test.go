package frontdoor

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestFrontDoorLockMakesASecondOwnerWait(t *testing.T) {
	dir := t.TempDir()
	release, err := takeFrontDoorLock(dir)
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}

	started := make(chan struct{})
	acquired := make(chan func(), 1)
	failed := make(chan error, 1)
	go func() {
		close(started)
		second, err := takeFrontDoorLock(dir)
		if err != nil {
			failed <- err
			return
		}
		acquired <- second
	}()
	<-started

	select {
	case second := <-acquired:
		second()
		t.Fatal("a second lock was acquired while the first was still held")
	case err := <-failed:
		t.Fatalf("second lock: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	release()
	select {
	case second := <-acquired:
		second()
	case err := <-failed:
		t.Fatalf("second lock after release: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("the second lock was not acquired after the first was released")
	}
}

func TestConcurrentWireLibraryCallsAllLand(t *testing.T) {
	const count = 12
	api := make([]string, 0, count)
	for i := 0; i < count; i++ {
		name := "unit" + string(rune('a'+i))
		api = append(api, `{"unit":"src/`+name+`","module":"`+name+`","exports":["run"]}`)
	}
	dir := saveLibraryState(t, libraryState(api...))

	start := make(chan struct{})
	errs := make(chan error, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		name := "unit" + string(rune('a'+i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := WireLibrary(dir, LibraryWireOptions{
				Unit:  "src/" + name,
				Crate: name + "-rs",
				Path:  "../" + name + "-rs",
			})
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent WireLibrary: %v", err)
		}
	}

	state, err := loadStateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Units) != count {
		names := make([]string, 0, len(state.Units))
		for _, unit := range state.Units {
			names = append(names, unit.Name)
		}
		t.Fatalf("concurrent wiring kept %d of %d units: %v", len(state.Units), count, names)
	}
	saved := make(map[string]string, len(state.Units))
	for _, unit := range state.Units {
		saved[unit.Name] = unit.Crate
	}
	for i := 0; i < count; i++ {
		want := "unit" + string(rune('a'+i))
		if crate, ok := saved[want]; !ok || crate != want+"-rs" {
			t.Errorf("state unit %s = %s (present %v), want %s-rs", want, crate, ok, want)
		}
	}
}

func TestWireRoutesWaitsForTheFrontDoorLock(t *testing.T) {
	dir := t.TempDir()
	state := State{Schema: StateSchema, Name: "server", Commands: []string{}, Units: []WiredUnit{}, Kind: AppHTTP}
	if err := saveStateDir(dir, state); err != nil {
		t.Fatal(err)
	}
	release, err := takeFrontDoorLock(dir)
	if err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		_, _, err := WireRoutes(dir, []string{"GET /users/{id}"}, "api", "example.com/api", "", "")
		done <- err
	}()
	<-started
	select {
	case err := <-done:
		t.Fatalf("WireRoutes finished while the lock was held: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("WireRoutes after release: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("WireRoutes did not resume after the lock was released")
	}
	saved, err := loadStateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Units) != 1 || len(saved.Units[0].Routes) != 1 || saved.Units[0].Routes[0] != "GET /users/{id}" {
		t.Fatalf("wired routes = %+v", saved.Units)
	}
}

func TestLiftWaitsForTheFrontDoorLock(t *testing.T) {
	root := repo(t)
	out, err := Scaffold(Options{Repo: root, Name: "prog"})
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range out.Commands {
		if _, err := Wire(out.Dir, command.Key, "runCommand", "", "example.com/prog/go-app/portstore", "echo"); err != nil {
			t.Fatal(err)
		}
	}
	release, err := takeFrontDoorLock(out.Dir)
	if err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		close(started)
		_, err := Lift(out.Dir)
		done <- err
	}()
	<-started
	select {
	case err := <-done:
		t.Fatalf("Lift finished while the lock was held: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Lift after release: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Lift did not resume after the lock was released")
	}
	state, err := loadStateDir(out.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if !state.Lifted {
		t.Fatal("lifted state is false after the waiting lift completed")
	}
	mainGo, err := os.ReadFile(filepath.Join(out.Dir, "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mainGo), "lifted: every recorded command runs in Go") {
		t.Fatalf("main.go was not lifted:\n%s", mainGo)
	}
}
