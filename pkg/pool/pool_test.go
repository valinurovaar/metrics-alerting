package pool_test

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"metrics-alerting/pkg/pool"
)

type pooledState struct {
	text     string
	count    int
	values   []int
	entries  map[string]int
	number   *int
	resets   *atomic.Int64
	borrowed atomic.Bool
}

func newPooledState(resets *atomic.Int64) *pooledState {
	return &pooledState{
		values:  make([]int, 0, 8),
		entries: make(map[string]int),
		number:  new(int),
		resets:  resets,
	}
}

func (s *pooledState) Reset() {
	s.text = ""
	s.count = 0
	s.values = s.values[:0]
	clear(s.entries)
	*s.number = 0
	s.resets.Add(1)
}

func stateIsReset(s *pooledState) bool {
	return s != nil && s.text == "" && s.count == 0 && len(s.values) == 0 &&
		s.entries != nil && len(s.entries) == 0 && s.number != nil && *s.number == 0
}

func TestGetUsesFactoryWhenEmpty(t *testing.T) {
	var factoryCalls int
	var resets atomic.Int64
	p := pool.New(func() *pooledState {
		factoryCalls++
		return newPooledState(&resets)
	})
	if factoryCalls != 0 {
		t.Fatalf("factory calls before Get = %d, want 0", factoryCalls)
	}
	first := p.Get()
	if !stateIsReset(first) {
		t.Fatalf("first Get did not return a usable fresh object: %+v", first)
	}
	second := p.Get()
	if !stateIsReset(second) {
		t.Fatalf("second Get did not return a usable fresh object: %+v", second)
	}
	if first == second {
		t.Error("Get returned an object that is still borrowed")
	}
	if factoryCalls != 2 {
		t.Errorf("factory calls = %d, want 2 for an empty pool", factoryCalls)
	}
	if resets.Load() != 0 {
		t.Error("Get reset an object before it was returned to the pool")
	}
}

func TestPutResetsBeforeReturning(t *testing.T) {
	var resets atomic.Int64
	p := pool.New(func() *pooledState { return newPooledState(&resets) })
	state := p.Get()
	state.text = "previous request"
	state.count = 42
	state.values = append(state.values, 1, 2, 3)
	state.entries["old"] = 7
	*state.number = 99
	backing := &state.values[0]
	capacity := cap(state.values)
	entries := state.entries
	number := state.number

	p.Put(state)
	if got := resets.Load(); got != 1 {
		t.Fatalf("Reset calls when Put returned = %d, want 1", got)
	}
	// There are no concurrent borrowers in this test, so the effects of the
	// completed Reset can be inspected before the next Get.
	if !stateIsReset(state) {
		t.Errorf("Put did not clear the state synchronously: %+v", state)
	}
	if cap(state.values) != capacity || &state.values[:cap(state.values)][0] != backing {
		t.Error("reset discarded the slice allocation")
	}
	if len(entries) != 0 {
		t.Error("reset replaced the map without clearing its shared storage")
	}
	if state.number != number || *number != 0 {
		t.Error("reset discarded the numeric pointer instead of clearing its value")
	}

	// sync.Pool may discard its cached value, particularly under -race. Both a
	// reused object and a fresh factory object must have clean state.
	if next := p.Get(); !stateIsReset(next) {
		t.Errorf("Get after Put returned stale state: %+v", next)
	}
	if got := resets.Load(); got != 1 {
		t.Errorf("Reset calls after Get = %d, want 1", got)
	}
}

func TestPoolRemainsUsableAfterGarbageCollection(t *testing.T) {
	var resets atomic.Int64
	p := pool.New(func() *pooledState { return newPooledState(&resets) })
	state := p.Get()
	state.text = "request"
	state.values = append(state.values, 1)
	state.entries["request"] = 1
	p.Put(state)

	runtime.GC()
	runtime.GC()
	if next := p.Get(); !stateIsReset(next) {
		t.Errorf("Get after garbage collection returned invalid state: %+v", next)
	}
}

func TestPoolConcurrentBorrowers(t *testing.T) {
	const workers = 16
	const iterations = 200
	var resets atomic.Int64
	p := pool.New(func() *pooledState { return newPooledState(&resets) })
	errors := make(chan error, workers)
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for iteration := 0; iteration < iterations; iteration++ {
				state := p.Get()
				if state == nil {
					errors <- fmt.Errorf("pool returned nil")
					return
				}
				if !state.borrowed.CompareAndSwap(false, true) {
					errors <- fmt.Errorf("pool returned an object already owned by another borrower")
					return
				}
				if !stateIsReset(state) {
					errors <- fmt.Errorf("borrowed object contains stale state")
					state.borrowed.Store(false)
					return
				}
				state.text = "in use"
				state.count = iteration + 1
				state.values = append(state.values, iteration)
				state.entries["in use"] = iteration
				*state.number = iteration + 1
				state.borrowed.Store(false)
				p.Put(state)
			}
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		t.Error(err)
	}
	if got, want := resets.Load(), int64(workers*iterations); got != want {
		t.Errorf("Reset calls = %d, want %d", got, want)
	}
}

func TestNewRejectsNilFactory(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("New accepted a nil factory")
		}
	}()
	pool.New[*pooledState](nil)
}
