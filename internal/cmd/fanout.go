package cmd

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/Infra-Heroes/heroctl/internal/client"
)

// fanoutLimit bounds how many projects are read at the same time.
const fanoutLimit = 6

// perProject is what was read for one project, or why it could not be.
type perProject[T any] struct {
	Project client.Project
	Rows    []T
	Err     error
}

// eachProject reads something from every project, a few at a time, and keeps their order.
// One project that fails does not hide the others.
func eachProject[T any](ctx context.Context, projects []client.Project, read func(context.Context, client.Project) ([]T, error)) []perProject[T] {
	out := make([]perProject[T], len(projects))
	slots := make(chan struct{}, fanoutLimit)
	var wg sync.WaitGroup
	for i, p := range projects {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			rows, err := read(ctx, p)
			out[i] = perProject[T]{Project: p, Rows: rows, Err: err}
		}()
	}
	wg.Wait()
	return out
}

// projectErrors joins what failed, naming the project.
func projectErrors[T any](got []perProject[T]) error {
	var errs []error
	for _, g := range got {
		if g.Err != nil {
			errs = append(errs, fmt.Errorf("project %s: %w", g.Project.Name, g.Err))
		}
	}
	return errors.Join(errs...)
}
