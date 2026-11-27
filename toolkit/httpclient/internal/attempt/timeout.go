// Package attempt shares managed timeout markers with resilience middleware.
package attempt

import (
	"context"
	"errors"
	"fmt"
)

// Deadline is the context cause when the client's own operation budget expires.
var Deadline = fmt.Errorf("httpclient: operation budget: %w", context.DeadlineExceeded)

// DownstreamTimeout marks a transport timeout caused by that budget.
var DownstreamTimeout = errors.New("httpclient: downstream exceeded the operation deadline")
