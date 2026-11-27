// Package collection provides synchronous operations on slices without
// modifying the input. Non-empty result slices have independent storage;
// values are copied shallowly. Slice results preserve nil versus empty inputs,
// and map results are always initialized and writable.
//
// Callbacks must not be nil or mutate the input during iteration. They are run
// in input order, once per visited element, without panic recovery. The caller
// must synchronize concurrent writes to inputs or shared referenced values.
//
// Operations that use map keys follow Go's native equality and hashing rules.
// Interface keys must contain hashable values, including any interface fields
// within a composite key. Non-reflexive keys such as NaN are not coalesced.
package collection
