package core

import "context"

// Semaphore limits how many operations run at the same time. With one thread there is nothing to
// limit.
type Semaphore interface {
	Acquire() (release func())
	TryAcquire(ctx context.Context) (release func(), acquired bool)
}

type UnlimitedSemaphore struct{}

func release() {}

func (s UnlimitedSemaphore) Acquire() func() { return release }

func (s UnlimitedSemaphore) TryAcquire(ctx context.Context) (func(), bool) { return release, true }

type LimitedSemaphore struct{}

func NewLimitedSemaphore(maxConcurrency int) *LimitedSemaphore { return &LimitedSemaphore{} }

func (s *LimitedSemaphore) Acquire() func() { return release }

func (s *LimitedSemaphore) TryAcquire(ctx context.Context) (func(), bool) { return release, true }
