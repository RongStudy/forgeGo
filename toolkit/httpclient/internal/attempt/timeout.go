// Package attempt shares managed timeout markers with resilience middleware.
package attempt

import (
	"context"
	"errors"
	"fmt"
)

// ErrDeadline is the context cause when the client's own operation budget expires.
var ErrDeadline = fmt.Errorf("httpclient: operation budget: %w", context.DeadlineExceeded)

// ErrDownstreamTimeout marks a transport timeout caused by that budget.
var ErrDownstreamTimeout = errors.New("httpclient: downstream exceeded the operation deadline")
