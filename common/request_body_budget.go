package common

import "sync"

const KeyRequestBodyReservation = "request_body_reservation"

// RequestBodyBudget bounds decoded HTTP bodies retained by in-flight requests.
// It counts disk bodies too: decoding or a failed disk cache may need memory.
type RequestBodyBudget struct {
	mu          sync.Mutex
	maxBytes    int64
	maxRequests int
	bytes       int64
	requests    int
}

func NewRequestBodyBudget(maxBytes int64, maxRequests int) *RequestBodyBudget {
	return &RequestBodyBudget{maxBytes: maxBytes, maxRequests: maxRequests}
}

type RequestBodyReservation struct {
	budget   *RequestBodyBudget
	bytes    int64
	released bool
}

// TryAcquire never queues uploads while the process is at capacity.
func (b *RequestBodyBudget) TryAcquire(size int64) *RequestBodyReservation {
	b.mu.Lock()
	defer b.mu.Unlock()
	if size < 0 || size > b.maxBytes-b.bytes || b.requests >= b.maxRequests {
		return nil
	}
	b.bytes += size
	b.requests++
	return &RequestBodyReservation{budget: b, bytes: size}
}

func (r *RequestBodyReservation) Limit() int64 {
	r.budget.mu.Lock()
	defer r.budget.mu.Unlock()
	return r.bytes
}

// Shrink releases the unused pessimistic reservation after a complete read.
// The request slot remains held through streaming, retries and storage cleanup.
func (r *RequestBodyReservation) Shrink(size int64) {
	r.budget.mu.Lock()
	defer r.budget.mu.Unlock()
	if !r.released && size >= 0 && size < r.bytes {
		r.budget.bytes -= r.bytes - size
		r.bytes = size
	}
}

func (r *RequestBodyReservation) Release() {
	r.budget.mu.Lock()
	defer r.budget.mu.Unlock()
	if r.released {
		return
	}
	r.released = true
	r.budget.bytes -= r.bytes
	r.budget.requests--
}
