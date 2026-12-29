package cli

import (
	"context"
	"strconv"
	"sync"

	"patrol/internal/cmux"
)

// openSessions locks the sessions repl, repl-2, repl-3… out of locked, at least one; on a failure it closes those
// already open. closeAll closes the page of each.
func openSessions(ctx context.Context, repl string, locked []string, n int, look lookNote) (repls []string, closeAll func(), err error) {
	closeAll = func() {
		var wg sync.WaitGroup

		for _, r := range repls {
			wg.Go(func() { closePage(ctx, r) })
		}

		wg.Wait()
	}

	for i := 1; i <= max(n, 1); i++ {
		name := repl
		if i > 1 {
			name += "-" + strconv.Itoa(i)
		}

		lerr := cmux.LockPage(ctx, name, "", locked)
		marked := look.note(ctx, lerr)

		if lerr != nil {
			err = lockRefusal(lerr)
		} else {
			err = marked
		}

		if err != nil {
			closeAll()

			return nil, nil, err
		}

		repls = append(repls, name)
	}

	return repls, closeAll, nil
}

// spreadRoutes reads the routes, each session one at a time. next blocks until the next route in list order is read;
// wait returns once every session is idle.
func spreadRoutes[T any](repls, routes []string, read func(repl, route string) T) (next func() T, wait func()) {
	todo := make(chan int, len(routes))
	results := make([]chan T, len(routes))

	for i := range routes {
		results[i] = make(chan T, 1)
		todo <- i
	}

	close(todo)

	var wg sync.WaitGroup

	for _, repl := range repls {
		wg.Go(func() {
			for i := range todo {
				results[i] <- read(repl, routes[i])
			}
		})
	}

	at := 0
	next = func() T {
		at++

		return <-results[at-1]
	}

	return next, wg.Wait
}
