package engine

import (
	"container/heap"
	"sync"
	"time"
)

// Loop is the event loop: a queue of tasks and a set of timers. Tasks may be
// posted from any goroutine; everything else belongs to one goroutine.
type Loop struct {
	mu     sync.Mutex
	tasks  []func()
	timers timerHeap
	seq    int
	wake   func() // interrupts the wait for events
}

type timer struct {
	at  time.Time
	seq int
	f   func()
	pos int
}

type timerHeap []*timer

func (h timerHeap) Len() int { return len(h) }
func (h timerHeap) Less(i, j int) bool {
	if h[i].at.Equal(h[j].at) {
		return h[i].seq < h[j].seq
	}
	return h[i].at.Before(h[j].at)
}
func (h timerHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i]; h[i].pos, h[j].pos = i, j }
func (h *timerHeap) Push(x any)   { t := x.(*timer); t.pos = len(*h); *h = append(*h, t) }
func (h *timerHeap) Pop() any {
	l := *h
	t := l[len(l)-1]
	l[len(l)-1] = nil
	*h = l[:len(l)-1]
	t.pos = -1
	return t
}

// Post queues a task.
func (l *Loop) Post(f func()) {
	l.mu.Lock()
	l.tasks = append(l.tasks, f)
	l.mu.Unlock()
	if l.wake != nil {
		l.wake()
	}
}

// After runs f once after d; the returned function cancels it.
func (l *Loop) After(d time.Duration, f func()) (cancel func()) {
	l.seq++
	t := &timer{at: time.Now().Add(d), seq: l.seq, f: f}
	heap.Push(&l.timers, t)
	return func() {
		if t.pos >= 0 {
			heap.Remove(&l.timers, t.pos)
			t.pos = -1
		}
	}
}

// Run executes the tasks and timers that are due, for a limited time so that
// input and painting are not starved. It reports whether anything ran.
func (l *Loop) Run() bool {
	start := time.Now()
	ran := false
	for time.Since(start) < 12*time.Millisecond {
		l.mu.Lock()
		var f func()
		if len(l.tasks) > 0 {
			f = l.tasks[0]
			l.tasks[0] = nil
			l.tasks = l.tasks[1:]
		}
		l.mu.Unlock()
		if len(l.timers) > 0 && !l.timers[0].at.After(time.Now()) {
			t := heap.Pop(&l.timers).(*timer)
			t.f()
			ran = true
		} else if f == nil {
			break
		}
		if f != nil {
			f()
			ran = true
		}
	}
	return ran
}

// Next returns the time until something is due, or a negative value if only
// a posted task can continue the loop.
func (l *Loop) Next() time.Duration {
	l.mu.Lock()
	n := len(l.tasks)
	l.mu.Unlock()
	if n > 0 {
		return 0
	}
	if len(l.timers) == 0 {
		return -1
	}
	return max(0, time.Until(l.timers[0].at))
}
