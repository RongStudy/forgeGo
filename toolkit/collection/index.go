package collection

// GroupBy groups elements by key, preserving input order and duplicates within
// each group. The map is writable even for empty input; its keys are unordered.
func GroupBy[S ~[]E, E any, K comparable](src S, key func(E) K) map[K]S {
	out := make(map[K]S)
	for _, value := range src {
		k := key(value)
		out[k] = append(out[k], value)
	}
	return out
}

// ToMap turns each element into a key-value pair. When keys compare equal,
// the last value wins, even if it is a zero value. The map is writable even
// for empty input; its keys are unordered.
func ToMap[S ~[]E, E any, K comparable, V any](src S, pair func(E) (K, V)) map[K]V {
	out := make(map[K]V)
	for _, value := range src {
		k, v := pair(value)
		out[k] = v
	}
	return out
}
