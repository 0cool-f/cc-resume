package store

import (
	"runtime"
	"sync"
)

// forEach runs fn(i) for every i in [0, n) on at most GOMAXPROCS goroutines
// and returns when all are done. fn must only write to its own index of any
// shared slice; results are therefore in input order, whatever the schedule.
func forEach(n int, fn func(i int)) {
	workers := min(runtime.GOMAXPROCS(0), n)
	if workers <= 1 {
		for i := range n {
			fn(i)
		}
		return
	}
	next := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i := range next {
				fn(i)
			}
		})
	}
	for i := range n {
		next <- i
	}
	close(next)
	wg.Wait()
}
