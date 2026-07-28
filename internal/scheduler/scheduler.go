package scheduler

import (
	"context"
	"sync"
)

type Task[T any] func(ctx context.Context) T

// RunAll executes tasks using up to `concurrency` goroutines and returns
// results in the same order as the input tasks.
func RunAll[T any](ctx context.Context, concurrency int, tasks []Task[T]) []T {
	results := make([]T, len(tasks))
	if concurrency < 1 {
		concurrency = 1
	}

	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for i, task := range tasks {
		i, task := i, task
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = task(ctx)
		}()
	}
	wg.Wait()
	return results
}
