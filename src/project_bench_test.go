package main

import (
	"os"
	"testing"
)

// The benchmarks read an existing project. Set
// ELASTICA_BENCH_ROOT to its root and ELASTICA_BENCH_TARGET to the ID searched.
func benchRoot(b *testing.B) *os.Root {
	b.Helper()
	dir := os.Getenv("ELASTICA_BENCH_ROOT")
	if dir == "" {
		b.Skip("ELASTICA_BENCH_ROOT is not set")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { root.Close() })
	return root
}

// BenchmarkLoad is the whole-project check, read from disk inside one process.
func BenchmarkLoad(b *testing.B) {
	root := benchRoot(b)
	for i := 0; i < b.N; i++ {
		if _, err := newSnapshot(root.FS(), true); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkHistoryAfterLoad selects and serializes the history of one ID in a
// project that is already loaded.
func BenchmarkHistoryAfterLoad(b *testing.B) {
	root := benchRoot(b)
	s, err := newSnapshot(root.FS(), true)
	if err != nil {
		b.Fatal(err)
	}
	target := os.Getenv("ELASTICA_BENCH_TARGET")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		issuesJSON(s.history(target, true))
	}
}
