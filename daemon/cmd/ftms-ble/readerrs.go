package main

import "sync"

// readErrors counts failed reads in a row for each endpoint.
type readErrors struct {
	mu sync.Mutex
	n  map[uint32]int
}

const maxReadErrors = 5

// tolerate counts a failure and reports whether to carry on.
func (r *readErrors) tolerate(ep uint32) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.n == nil {
		r.n = map[uint32]int{}
	}
	r.n[ep]++
	return r.n[ep] <= maxReadErrors
}

func (r *readErrors) ok(ep uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.n, ep)
}
