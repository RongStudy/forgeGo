// Package logcontext carries explicit correlation identifiers without importing
// any logging implementation.
package logcontext

import "context"

type key struct{}

// IDs holds request and application tracing identifiers.
type IDs struct{ Request, Trace, Span string }

// WithIDs stores a copy of the identifiers in ctx.
func WithIDs(ctx context.Context, id IDs) context.Context { return context.WithValue(ctx, key{}, id) }

// From returns the attached identifiers, or the zero value.
func From(ctx context.Context) IDs { v, _ := ctx.Value(key{}).(IDs); return v }
