package secrets

import (
	"context"
	"sync/atomic"
)

// endsAfter is a context that reports itself cancelled from its n-th Err
// call on, so a test can stop a job at a chosen point without timers.
type endsAfter struct {
	context.Context
	n     int64
	calls atomic.Int64
}

func (c *endsAfter) Err() error {
	if c.calls.Add(1) >= c.n {
		return context.Canceled
	}
	return nil
}

func (c *endsAfter) Done() <-chan struct{} { return nil }
