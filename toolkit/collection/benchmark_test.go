package collection_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/RongStudy/forgeGo/toolkit/collection"
)

func benchmarkInts(size int) []int {
	src := make([]int, size)
	for i := range src {
		src[i] = i
	}
	return src
}

func benchmarkVariants[R any](b *testing.B, toolkit, loop func() R) {
	b.Helper()
	for _, variant := range []struct {
		name string
		run  func() R
	}{{"Toolkit", toolkit}, {"Loop", loop}} {
		b.Run(variant.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				variant.run()
			}
		})
	}
}

func BenchmarkMap(b *testing.B) {
	for _, n := range []int{0, 8, 1024, 65536} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			src := benchmarkInts(n)
			benchmarkVariants(b, func() []int { return collection.Map(src, func(value int) int { return value * 3 }) }, func() []int {
				out := make([]int, len(src))
				for i, value := range src {
					out[i] = value * 3
				}
				return out
			})
		})
	}
}

func BenchmarkMapErr(b *testing.B) {
	src := benchmarkInts(1024)
	cause := errors.New("invalid element")
	for _, tc := range []struct {
		name string
		stop int
	}{{"success", -1}, {"first-error", 0}, {"last-error", len(src) - 1}} {
		b.Run(tc.name, func(b *testing.B) {
			transform := func(value int) (int, error) {
				if value == tc.stop {
					return 0, cause
				}
				return value * 3, nil
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := collection.MapErr(src, transform); !errors.Is(err, cause) && err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkFilter(b *testing.B) {
	for _, percent := range []int{0, 10, 50, 100} {
		b.Run(fmt.Sprintf("n=65536/keep=%d", percent), func(b *testing.B) {
			src := benchmarkInts(65536)
			keep := func(value int) bool { return value%100 < percent }
			benchmarkVariants(b, func() []int { return collection.Filter(src, keep) }, func() []int {
				out := make([]int, 0)
				for _, value := range src {
					if keep(value) {
						out = append(out, value)
					}
				}
				return out
			})
			b.Run("CloneDeleteFunc", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					_ = slices.DeleteFunc(slices.Clone(src), func(value int) bool { return !keep(value) })
				}
			})
		})
	}
}

func BenchmarkFilterMap(b *testing.B) {
	src := benchmarkInts(65536)
	benchmarkVariants(b, func() []int {
		return collection.FilterMap(src, func(n int) (int, bool) { return n * 2, n%2 == 0 })
	}, func() []int {
		out := make([]int, 0)
		for _, n := range src {
			if n%2 == 0 {
				out = append(out, n*2)
			}
		}
		return out
	})
	b.Run("FilterThenMap", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			kept := collection.Filter(src, func(n int) bool { return n%2 == 0 })
			collection.Map(kept, func(n int) int { return n * 2 })
		}
	})
}

func BenchmarkUnique(b *testing.B) {
	for _, distinct := range []int{1, 128, 65536} {
		b.Run(fmt.Sprintf("n=65536/keys=%d", distinct), func(b *testing.B) {
			src := benchmarkInts(65536)
			for i := range src {
				src[i] %= distinct
			}
			benchmarkVariants(b, func() []int { return collection.Unique(src) }, func() []int {
				out := make([]int, 0)
				seen := make(map[int]struct{})
				for _, n := range src {
					if _, ok := seen[n]; !ok {
						seen[n] = struct{}{}
						out = append(out, n)
					}
				}
				return out
			})
		})
	}
}

func BenchmarkUniqueBy(b *testing.B) {
	type item struct{ id, weight int }
	src := make([]item, 65536)
	for i := range src {
		src[i] = item{i % 128, i}
	}
	key := func(value item) int { return value.id }
	benchmarkVariants(b, func() []item { return collection.UniqueBy(src, key) }, func() []item {
		out := make([]item, 0)
		seen := make(map[int]struct{})
		for _, value := range src {
			k := key(value)
			if _, exists := seen[k]; !exists {
				seen[k] = struct{}{}
				out = append(out, value)
			}
		}
		return out
	})
}

func BenchmarkGroupBy(b *testing.B) {
	src := benchmarkInts(65536)
	for _, groups := range []int{1, 128} {
		b.Run(fmt.Sprintf("n=65536/groups=%d", groups), func(b *testing.B) {
			key := func(value int) int { return value % groups }
			benchmarkVariants(b, func() map[int][]int { return collection.GroupBy(src, key) }, func() map[int][]int {
				out := make(map[int][]int)
				for _, value := range src {
					k := key(value)
					out[k] = append(out[k], value)
				}
				return out
			})
		})
	}
}

func BenchmarkToMap(b *testing.B) {
	src := benchmarkInts(65536)
	for _, distinct := range []int{128, 65536} {
		b.Run(fmt.Sprintf("n=65536/keys=%d", distinct), func(b *testing.B) {
			pair := func(value int) (int, int) { return value % distinct, value }
			benchmarkVariants(b, func() map[int]int { return collection.ToMap(src, pair) }, func() map[int]int {
				out := make(map[int]int)
				for _, value := range src {
					key, n := pair(value)
					out[key] = n
				}
				return out
			})
		})
	}
}
