package collection_test

import (
	"maps"
	"math"
	"slices"
	"testing"

	"github.com/RongStudy/forgeGo/toolkit/collection"
)

type team string

type record struct {
	id    itemID
	team  team
	score int
	tags  []string // record intentionally does not satisfy comparable.
}

type records []record

func ids(src records) []itemID {
	out := make([]itemID, len(src))
	for i, value := range src {
		out[i] = value.id
	}
	return out
}

func TestIndexesAndUniqueByWithNamedTypes(t *testing.T) {
	src := records{{1, "a", 10, []string{"one"}}, {2, "b", 20, nil}, {3, "a", 0, nil}, {1, "a", 30, nil}}
	var groups map[team]records = collection.GroupBy(src, func(value record) team { return value.team })
	if len(groups) != 2 {
		t.Fatalf("unexpected groups: %v", groups)
	}
	equalSlice(t, ids(groups["a"]), []itemID{1, 3, 1})
	equalSlice(t, ids(groups["b"]), []itemID{2})

	var calls []itemID
	index := collection.ToMap(src, func(value record) (team, int) {
		calls = append(calls, value.id)
		return value.team, value.score
	})
	equalSlice(t, calls, []itemID{1, 2, 3, 1})
	if !maps.Equal(index, map[team]int{"a": 30, "b": 20}) {
		t.Fatalf("unexpected index: %v", index)
	}
	zero := collection.ToMap(src[:3], func(value record) (team, int) { return value.team, value.score })
	if value, present := zero["a"]; !present || value != 0 {
		t.Fatalf("last zero value did not overwrite: %v", zero)
	}
	var unique records = collection.UniqueBy(src, func(value record) itemID { return value.id })
	equalSlice(t, ids(unique), []itemID{1, 2, 3})
	if unique[0].score != 10 {
		t.Fatalf("UniqueBy lost first value: %+v", unique[0])
	}

	// Replacing an output slot is independent; mutating a referenced value isn't.
	groups["a"][0].tags[0] = "shared"
	groups["a"][0] = record{id: 99}
	unique[0] = record{id: 100}
	if src[0].id != 1 || src[0].tags[0] != "shared" {
		t.Fatalf("incorrect shallow-copy behavior: %+v", src[0])
	}
}

func TestIndexEmptyAndSingle(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  records
	}{{"nil", nil}, {"empty", records{}}, {"single", records{{id: 1}}}} {
		t.Run(tc.name, func(t *testing.T) {
			groupCalls, mapCalls := 0, 0
			groups := collection.GroupBy(tc.src, func(value record) team { groupCalls++; return value.team })
			index := collection.ToMap(tc.src, func(value record) (itemID, int) { mapCalls++; return value.id, value.score })
			if groups == nil || index == nil || len(groups) != len(tc.src) || len(index) != len(tc.src) || groupCalls != len(tc.src) || mapCalls != len(tc.src) {
				t.Fatalf("groups=%v, index=%v, calls=%d/%d", groups, index, groupCalls, mapCalls)
			}
			if len(tc.src) > 0 {
				equalSlice(t, ids(groups[""]), []itemID{1})
				if value, present := index[1]; !present || value != 0 {
					t.Fatalf("missing single zero value: %v", index)
				}
			}
			groups["writable"] = records{{id: 2}}
			index[2] = 2
		})
	}
}

func TestGroupByCallbackOrder(t *testing.T) {
	input := []int{2, 1, 4, 7, 4}
	var calls []int
	groups := collection.GroupBy(input, func(value int) int { calls = append(calls, value); return value % 2 })
	equalSlice(t, calls, input)
	equalSlice(t, groups[0], []int{2, 4, 4})
	equalSlice(t, groups[1], []int{1, 7})
}

func TestMapOperationsUseNativeFloatKeys(t *testing.T) {
	nan := math.NaN()
	values := []float64{nan, math.Copysign(0, -1), nan, 0}
	groups := collection.GroupBy(values, func(n float64) float64 { return n })
	index := collection.ToMap(values, func(n float64) (float64, bool) { return n, math.Signbit(n) })
	if len(groups) != 3 || len(groups[0]) != 2 || len(index) != 3 || index[0] {
		t.Fatalf("unexpected float grouping/overwrite: %v, %v", groups, index)
	}
	if _, exists := groups[nan]; exists {
		t.Fatal("a NaN key should not look itself up")
	}
	if _, exists := index[nan]; exists {
		t.Fatal("a NaN key should not look itself up")
	}
	n := 0
	for key, group := range groups {
		if math.IsNaN(key) {
			n++
			if len(group) != 1 || !math.IsNaN(group[0]) {
				t.Fatalf("wrong NaN group: %v", group)
			}
		}
	}
	if n != 2 {
		t.Fatalf("got %d NaN groups, want 2", n)
	}
}

func TestLargeInputs(t *testing.T) {
	const n = 32 * 1024
	src := make([]int, n)
	for i := range src {
		src[i] = i
	}
	before := slices.Clone(src)
	mapped := collection.Map(src, func(n int) int { return -n })
	checked, err := collection.MapErr(src, func(n int) (int, error) { return -n, nil })
	kept := collection.Filter(src, func(n int) bool { return n%2 == 0 })
	fused := collection.FilterMap(src, func(n int) (int, bool) { return -n, n%2 == 0 })
	unique := collection.Unique(src)
	byKey := collection.UniqueBy(src, func(n int) int { return n % 128 })
	groups := collection.GroupBy(src, func(n int) int { return n % 128 })
	indexed := collection.ToMap(src, func(n int) (int, int) { return n % 128, n })
	if len(mapped) != n || len(kept) != n/2 || len(fused) != n/2 || len(byKey) != 128 || len(groups) != 128 || len(indexed) != 128 || err != nil {
		t.Fatalf("bad large-input result sizes or error: %v", err)
	}
	equalSlice(t, checked, mapped)
	equalSlice(t, unique, before)
	equalSlice(t, byKey, before[:128])
	for i := range src {
		if mapped[i] != -i || groups[i%128][i/128] != i || indexed[i%128] != n-128+i%128 || (i%2 == 0 && (kept[i/2] != i || fused[i/2] != -i)) {
			t.Fatalf("wrong large-input result near element %d", i)
		}
	}
	equalSlice(t, src, before)
}

func FuzzToMap(f *testing.F) {
	f.Add([]byte{3, 1, 3, 2, 0, 1})
	f.Add([]byte{})
	f.Add([]byte{255})
	f.Fuzz(func(t *testing.T, data []byte) {
		before := slices.Clone(data)
		type entry struct {
			key   byte
			index int
		}
		input := make([]entry, len(data))
		for i, key := range data {
			input[i] = entry{key, i}
		}
		got := collection.ToMap(input, func(e entry) (byte, int) { return e.key, e.index })
		if got == nil {
			t.Fatal("index must be a writable map")
		}
		want := make(map[byte]int)
		for i := len(data) - 1; i >= 0; i-- {
			if _, seen := want[data[i]]; !seen {
				want[data[i]] = i
			}
		}
		if !maps.Equal(got, want) {
			t.Fatalf("index mismatch: got %v, want %v", got, want)
		}
		for i, value := range input {
			if value.key != before[i] || value.index != i {
				t.Fatal("ToMap wrote to its input")
			}
		}
	})
}
