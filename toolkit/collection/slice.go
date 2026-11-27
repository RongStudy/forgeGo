package collection

import "fmt"

// Map applies transform to each element and returns the results in input order.
func Map[S ~[]E, E, R any](src S, transform func(E) R) []R {
	if src == nil {
		return nil
	}
	out := make([]R, len(src))
	for i, value := range src {
		out[i] = transform(value)
	}
	return out
}

// MapErr applies transform in input order. On the first error it stops and
// returns a nil slice and the error wrapped with the zero-based input index.
// It does not undo side effects of transform.
func MapErr[S ~[]E, E, R any](src S, transform func(E) (R, error)) ([]R, error) {
	if src == nil {
		return nil, nil
	}
	out := make([]R, len(src))
	for i, value := range src {
		result, err := transform(value)
		if err != nil {
			return nil, fmt.Errorf("collection.MapErr: index %d: %w", i, err)
		}
		out[i] = result
	}
	return out, nil
}

// Filter returns the elements accepted by keep, in their original order.
// If src is non-nil and nothing matches, the result is a non-nil empty slice.
func Filter[S ~[]E, E any](src S, keep func(E) bool) S {
	if src == nil {
		return nil
	}
	out := make(S, 0)
	for _, value := range src {
		if keep(value) {
			out = append(out, value)
		}
	}
	return out
}

// FilterMap applies transform once per element and keeps the returned value
// only when the second result is true. Kept values stay in input order. If src
// is non-nil and nothing matches, the result is a non-nil empty slice.
func FilterMap[S ~[]E, E, R any](src S, transform func(E) (R, bool)) []R {
	if src == nil {
		return nil
	}
	out := make([]R, 0)
	for _, value := range src {
		if result, keep := transform(value); keep {
			out = append(out, result)
		}
	}
	return out
}

// Unique removes duplicate elements, preserving each first occurrence and its
// order. Equality follows Go map key semantics.
func Unique[S ~[]E, E comparable](src S) S {
	return UniqueBy(src, func(value E) E { return value })
}

// UniqueBy removes elements with duplicate selected keys, preserving each first
// occurrence and its order. The key function runs once even for duplicates.
func UniqueBy[S ~[]E, E any, K comparable](src S, key func(E) K) S {
	if src == nil {
		return nil
	}
	out := make(S, 0)
	seen := make(map[K]struct{})
	for _, value := range src {
		k := key(value)
		if _, exists := seen[k]; !exists {
			seen[k] = struct{}{}
			out = append(out, value)
		}
	}
	return out
}
