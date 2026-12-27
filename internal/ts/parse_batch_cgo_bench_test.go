//go:build cgo

package ts

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// Analyze sends every source file in one ParseBatch call. This benchmark keeps the same 64-file
// set for the sequential and batched paths, so the difference is parser scheduling rather than
// generated or cached fixture work.
func BenchmarkParseBatch(b *testing.B) {
	dir := b.TempDir()
	paths := make([]string, 64)
	for i := range paths {
		paths[i] = filepath.Join(dir, fmt.Sprintf("unit%02d.ts", i))
		body := fmt.Sprintf("export function fn%02d(text: string): number {\n  let n = 0\n  for (const c of text) if (c === ' ') n++\n  return n\n}\n", i)
		if err := os.WriteFile(paths[i], []byte(body), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("sequential", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			for _, path := range paths {
				if _, err := Parse(path); err != nil {
					b.Fatal(err)
				}
			}
		}
	})
	b.Run("batch", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			files, errs := ParseBatch(paths)
			for j := range paths {
				if errs[j] != nil || files[j] == nil || len(files[j].Fns) != 1 {
					b.Fatalf("path %d: file=%v err=%v", j, files[j], errs[j])
				}
			}
		}
	})
}
