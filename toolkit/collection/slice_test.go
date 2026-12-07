package collection_test

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/RongStudy/forgeGo/toolkit/collection"
)

type itemID int
type itemIDs []itemID

func equalSlice[S ~[]E, E comparable](t *testing.T, got, want S) {
	t.Helper()
	if (got == nil) != (want == nil) || !slices.Equal(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestSliceResultsAndCallbackOrder(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  itemIDs
	}{
		{"nil", nil},
		{"empty", itemIDs{}},
		{"single", itemIDs{0}},
		{"repeated", itemIDs{3, 0, 2, 3, 2, 0, 4, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := slices.Clone(tc.src)
			var mapped []string
			var filteredMap, filtered, unique, byParity itemIDs
			if tc.src != nil {
				mapped = []string{}
				filteredMap, filtered, unique, byParity = itemIDs{}, itemIDs{}, itemIDs{}, itemIDs{}
			}
			for _, n := range tc.src {
				mapped = append(mapped, fmt.Sprint(n))
				if n%2 == 0 {
					filtered = append(filtered, n)
					filteredMap = append(filteredMap, n*10)
				}
				if !slices.Contains(unique, n) {
					unique = append(unique, n)
				}
				if !slices.ContainsFunc(byParity, func(first itemID) bool { return first%2 == n%2 }) {
					byParity = append(byParity, n)
				}
			}
			for _, fn := range []struct {
				name string
				run  func(record func(itemID))
			}{
				{"Map", func(record func(itemID)) {
					equalSlice(t, collection.Map(tc.src, func(n itemID) string { record(n); return fmt.Sprint(n) }), mapped)
				}},
				{"MapErr", func(record func(itemID)) {
					out, err := collection.MapErr(tc.src, func(n itemID) (string, error) { record(n); return fmt.Sprint(n), nil })
					if err != nil {
						t.Fatal(err)
					}
					equalSlice(t, out, mapped)
				}},
				{"Filter", func(record func(itemID)) {
					equalSlice(t, collection.Filter(tc.src, func(n itemID) bool { record(n); return n%2 == 0 }), filtered)
				}},
				{"FilterMap", func(record func(itemID)) {
					var out []itemID = collection.FilterMap(tc.src, func(n itemID) (itemID, bool) { record(n); return n * 10, n%2 == 0 })
					equalSlice(t, itemIDs(out), filteredMap)
				}},
				{"UniqueBy", func(record func(itemID)) {
					equalSlice(t, collection.UniqueBy(tc.src, func(n itemID) itemID { record(n); return n % 2 }), byParity)
				}},
			} {
				var calls itemIDs
				fn.run(func(n itemID) { calls = append(calls, n) })
				if !slices.Equal(calls, original) {
					t.Errorf("%s called for %v, want %v in order", fn.name, calls, original)
				}
			}
			equalSlice(t, collection.Unique(tc.src), unique)
			equalSlice(t, tc.src, original)
		})
	}
}

func TestFilterNoMatch(t *testing.T) {
	src := itemIDs{1}
	equalSlice(t, collection.Filter(src, func(itemID) bool { return false }), itemIDs{})
	equalSlice(t, collection.FilterMap(src, func(itemID) (string, bool) { return "ignored", false }), []string{})
}

func TestNonEmptySliceStorageIsIndependent(t *testing.T) {
	src := []int{7, 8, 9}
	identity := func(n int) int { return n }
	checked, err := collection.MapErr(src, func(n int) (int, error) { return n, nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		out  []int
	}{
		{"Map", collection.Map(src, identity)},
		{"MapErr", checked},
		{"Filter", collection.Filter(src, func(int) bool { return true })},
		{"FilterMap", collection.FilterMap(src, func(n int) (int, bool) { return n, true })},
		{"Unique", collection.Unique(src)},
		{"UniqueBy", collection.UniqueBy(src, identity)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			equalSlice(t, tc.out, []int{7, 8, 9})
			tc.out[0] = -1
			equalSlice(t, src, []int{7, 8, 9})
		})
	}
}

type parseFailure struct{ cause error }

func (e *parseFailure) Error() string { return "parse failed" }
func (e *parseFailure) Unwrap() error { return e.cause }

func TestMapErrFirstFailureAndErrorChain(t *testing.T) {
	src := itemIDs{9911, 9912, 9913}
	root := errors.New("bad syntax")
	cause := &parseFailure{cause: root}
	for stop := range src {
		t.Run(fmt.Sprint(stop), func(t *testing.T) {
			var calls itemIDs
			out, err := collection.MapErr(src, func(n itemID) (string, error) {
				calls = append(calls, n)
				if n == src[stop] {
					return "not a partial result", cause
				}
				return "ok", nil
			})
			if out != nil || !errors.Is(err, root) || !errors.Is(errors.Unwrap(err), cause) {
				t.Fatalf("got %v, %v, want nil slice and preserved error chain", out, err)
			}
			if detail, ok := errors.AsType[*parseFailure](err); !ok || detail != cause {
				t.Fatalf("AsType lost callback error: %v", err)
			}
			if !strings.Contains(err.Error(), fmt.Sprintf("index %d:", stop)) || strings.Contains(err.Error(), fmt.Sprint(src[stop])) {
				t.Fatalf("wrong error context: %s", err)
			}
			equalSlice(t, calls, src[:stop+1])
		})
	}
}

func TestUniqueUsesNativeKeys(t *testing.T) {
	nan := math.NaN()
	negativeZero := math.Copysign(0, -1)
	values := []float64{nan, negativeZero, nan, 0}
	for _, got := range [][]float64{
		collection.Unique(values),
		collection.UniqueBy(values, func(x float64) float64 { return x }),
	} {
		if len(got) != 3 || !math.IsNaN(got[0]) || got[1] != 0 || !math.Signbit(got[1]) || !math.IsNaN(got[2]) {
			t.Fatalf("unexpected NaN / signed zero result: %v", got)
		}
	}
	equalSlice(t, collection.Unique([]any{nil, itemID(2), int(2), nil, itemID(2)}), []any{nil, itemID(2), int(2)})
}

func FuzzUnique(f *testing.F) {
	f.Add([]byte{3, 1, 3, 2, 0, 1})
	f.Add([]byte{})
	f.Add([]byte{255})
	f.Fuzz(func(t *testing.T, data []byte) {
		before := slices.Clone(data)
		var want []byte
		if data != nil {
			want = []byte{}
		}
		var seen [256]bool
		for _, n := range data {
			if !seen[n] {
				seen[n] = true
				want = append(want, n)
			}
		}
		got := collection.Unique(data)
		equalSlice(t, got, want)
		equalSlice(t, collection.Unique(got), want)
		equalSlice(t, data, before)
	})
}
