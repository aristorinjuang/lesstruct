package jobs

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// defaultMaxFinished bounds how many finished jobs a MemoryStore keeps.
	defaultMaxFinished = 32
	// defaultRetention is how long a finished job is kept after finishing.
	defaultRetention = 24 * time.Hour
)

// MemoryStoreOption configures a MemoryStore.
type MemoryStoreOption func(*MemoryStore)

// WithMaxFinished caps the number of finished jobs kept. The oldest
// finished job goes first; queued and running jobs are never evicted.
// Non-positive values select the default.
func WithMaxFinished(n int) MemoryStoreOption {
	return func(s *MemoryStore) {
		if n > 0 {
			s.maxFinished = n
		}
	}
}

// WithRetention sets how long a finished job is kept after it finishes.
// Non-positive values select the default.
func WithRetention(d time.Duration) MemoryStoreOption {
	return func(s *MemoryStore) {
		if d > 0 {
			s.retention = d
		}
	}
}

// WithMemoryClock installs the store's clock (tests).
func WithMemoryClock(now func() time.Time) MemoryStoreOption {
	return func(s *MemoryStore) {
		if now != nil {
			s.now = now
		}
	}
}

// MemoryStore is an in-memory Store guarded by a mutex. Finished jobs are
// dropped when they outlive the retention window or exceed the finished cap.
type MemoryStore struct {
	mu          sync.Mutex
	jobs        map[string]Job
	maxFinished int
	retention   time.Duration
	now         func() time.Time
}

// sweepLocked drops expired finished jobs, then evicts the oldest finished
// jobs past the cap. Callers must hold s.mu.
func (s *MemoryStore) sweepLocked() {
	now := s.now()
	for id, job := range s.jobs {
		if finished(job) && job.FinishedAt != nil && s.retention > 0 && now.Sub(*job.FinishedAt) > s.retention {
			delete(s.jobs, id)
		}
	}
	s.enforceCapLocked()
}

// enforceCapLocked evicts oldest finished jobs until the cap holds.
// Callers must hold s.mu.
func (s *MemoryStore) enforceCapLocked() {
	var finishedJobs []Job
	for _, job := range s.jobs {
		if finished(job) {
			finishedJobs = append(finishedJobs, job)
		}
	}
	if len(finishedJobs) <= s.maxFinished {
		return
	}
	slices.SortFunc(finishedJobs, func(a, b Job) int {
		if a.FinishedAt != nil && b.FinishedAt != nil {
			if c := a.FinishedAt.Compare(*b.FinishedAt); c != 0 {
				return c
			}
		}
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	for _, job := range finishedJobs[:len(finishedJobs)-s.maxFinished] {
		delete(s.jobs, job.ID)
	}
}

// Create stores a new job. A blank id is generated.
func (s *MemoryStore) Create(_ context.Context, job Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
	if job.ID == "" {
		job.ID = newID()
	}
	s.jobs[job.ID] = cloneJob(job)
	s.enforceCapLocked()
	return nil
}

// Get returns a copy of the job with id, or ErrNotFound.
func (s *MemoryStore) Get(_ context.Context, id string) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
	job, ok := s.jobs[id]
	if !ok {
		return Job{}, ErrNotFound
	}
	return cloneJob(job), nil
}

// Latest returns the newest kept job of kind, or ErrNotFound.
func (s *MemoryStore) Latest(_ context.Context, kind string) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
	var best Job
	found := false
	for _, job := range s.jobs {
		if job.Kind != kind {
			continue
		}
		if !found || job.CreatedAt.After(best.CreatedAt) ||
			(job.CreatedAt.Equal(best.CreatedAt) && job.ID > best.ID) {
			best = job
			found = true
		}
	}
	if !found {
		return Job{}, ErrNotFound
	}
	return cloneJob(best), nil
}

// Update replaces the stored job with the same id, or returns ErrNotFound.
func (s *MemoryStore) Update(_ context.Context, job Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
	if _, ok := s.jobs[job.ID]; !ok {
		return ErrNotFound
	}
	s.jobs[job.ID] = cloneJob(job)
	s.enforceCapLocked()
	return nil
}

// NewMemoryStore builds a MemoryStore with the default cap and retention.
func NewMemoryStore(opts ...MemoryStoreOption) *MemoryStore {
	s := &MemoryStore{
		jobs:        make(map[string]Job),
		maxFinished: defaultMaxFinished,
		retention:   defaultRetention,
		now:         time.Now,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}
