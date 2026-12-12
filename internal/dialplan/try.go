// Package dialplan tries preselected destinations. Selection and permission
// checks belong to the caller; retries must not change the chosen route.
package dialplan

import (
	"context"
	"errors"
	"net"
	"time"
)

func Try[T comparable](ctx context.Context, addresses []T, dial func(context.Context, T) (net.Conn, error), permanent func(error) bool) (net.Conn, error) {
	seen := make(map[T]bool, len(addresses))
	candidates := make([]T, 0, len(addresses))
	for _, a := range addresses {
		if !seen[a] {
			candidates = append(candidates, a)
			seen[a] = true
		}
	}
	last := errors.New("no eligible addresses")
	for i, a := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		attempt := ctx
		cancel := func() {}
		if left := len(candidates) - i; left > 1 {
			budget := 3 * time.Second
			if deadline, ok := ctx.Deadline(); ok {
				budget = min(budget, time.Until(deadline)/time.Duration(left))
			}
			attempt, cancel = context.WithTimeout(ctx, budget)
		}
		conn, err := dial(attempt, a)
		cancel()
		if err == nil && conn != nil && ctx.Err() == nil {
			return conn, nil
		}
		if conn != nil {
			conn.Close()
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil {
			err = errors.New("dial returned no connection")
		}
		if permanent != nil && permanent(err) {
			return nil, err
		}
		last = err
	}
	return nil, last
}
