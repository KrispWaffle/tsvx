package core

import "context"

type WorkGroup interface {
	// Queue queues a function to run. It may be invoked immediately, or deferred until RunAndWait.
	// It is not safe to call Queue after RunAndWait has returned.
	Queue(fn func())

	// RunAndWait runs all queued functions, blocking until they have all completed.
	RunAndWait()
}

// NewWorkGroup gives a group that runs its functions one after the other.
func NewWorkGroup(concurrency int) WorkGroup { return &singleThreadedWorkGroup{} }

func WorkGroupConcurrency(singleThreaded bool) int { return 1 }

type singleThreadedWorkGroup struct {
	done bool
	fns  []func()
}

func (w *singleThreadedWorkGroup) Queue(fn func()) {
	if w.done {
		panic("Queue called after RunAndWait returned")
	}
	w.fns = append(w.fns, fn)
}

func (w *singleThreadedWorkGroup) RunAndWait() {
	for len(w.fns) > 0 {
		end := len(w.fns) - 1
		fn := w.fns[end]
		w.fns = w.fns[:end]
		fn()
	}
	w.done = true
}

// ThrottleGroup is like errgroup.Group. With one thread it runs each function at once.
type ThrottleGroup struct{ err error }

func NewThrottleGroup(ctx context.Context, semaphore chan struct{}) *ThrottleGroup {
	return &ThrottleGroup{}
}

func (tg *ThrottleGroup) Go(fn func() error) {
	if err := fn(); err != nil && tg.err == nil {
		tg.err = err
	}
}

// Wait gives the first error.
func (tg *ThrottleGroup) Wait() error { return tg.err }
