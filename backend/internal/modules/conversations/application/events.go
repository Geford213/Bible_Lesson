package application

import "sync"

type eventHub struct {
	mu          sync.Mutex
	subscribers map[chan struct{}]struct{}
}

func newEventHub() *eventHub { return &eventHub{subscribers: make(map[chan struct{}]struct{})} }
func (h *eventHub) subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	h.subscribers[ch] = struct{}{}
	h.mu.Unlock()
	var once sync.Once
	return ch, func() { once.Do(func() { h.mu.Lock(); delete(h.subscribers, ch); close(ch); h.mu.Unlock() }) }
}
func (h *eventHub) publish() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subscribers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
