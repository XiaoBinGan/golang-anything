package profile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSummariseSwiftSampleUsesTopOfStackSelfCounts(t *testing.T) {
	raw := []byte(`Call graph:
    100 Thread_1   DispatchQueue_1: com.apple.main-thread  (serial)
      100 start  (in dyld) + 6992  [0x1]
        100 main  (in App) + 380  [0x2]  /outside/main.swift:8
          100 outer(_:)  (in App) + 24  [0x3]  /outside/main.swift:6
            90 hot(_:)  (in App) + 252  [0x4]  /outside/main.swift:2
            10 memcpy  (in libsystem)  [0x5]
Sort by top of stack, same collapsed (when >= 5):
        hot(_:)  (in App)  90
        memcpy  (in libsystem)  10
        library  (in libsystem)  20
`)
	hot, samples, err := summariseSwiftSample(raw, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// main.swift is not in t.TempDir(), so no app frame is inside the repository.
	if len(hot) != 0 || samples != 120 {
		t.Fatalf("outside-repo frames: hot=%+v samples=%d", hot, samples)
	}
}

func TestSummariseSwiftSampleMapsRepositoryLocation(t *testing.T) {
	repo := t.TempDir()
	if real, err := filepath.EvalSymlinks(repo); err == nil {
		repo = real
	}
	file := filepath.Join(repo, "main.swift")
	if err := os.WriteFile(file, []byte("func hot() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw := []byte("Call graph:\n" +
		"  50 main  (in App) + 1  [0x1]  " + file + ":4\n" +
		"    40 hot(_:)  (in App) + 2  [0x2]  " + file + ":1\n" +
		"Sort by top of stack, same collapsed (when >= 5):\n" +
		"        hot(_:)  (in App)  40\n" +
		"        memcpy  (in libsystem)  10\n")
	hot, samples, err := summariseSwiftSample(raw, repo)
	if err != nil {
		t.Fatal(err)
	}
	if samples != 50 || len(hot) != 1 {
		t.Fatalf("hot=%+v samples=%d", hot, samples)
	}
	if hot[0].Function != "hot" || hot[0].File != "main.swift" || hot[0].Line != 1 {
		t.Errorf("hot row = %+v", hot[0])
	}
	if hot[0].Share < 79.9 || hot[0].Share > 80.1 {
		t.Errorf("share = %.2f, want 80", hot[0].Share)
	}
}
