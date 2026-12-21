package api

import (
	"sync"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

// hubBuffer bounds queued events per subscriber; a slower subscriber
// drops events and resumes from the stored seq instead.
const hubBuffer = 64

// Hub is the in-memory event publisher: one subscriber set per
// conversation, guarded by a mutex. It implements domain.Publisher.
type Hub struct {
	mu   sync.Mutex
	subs map[int64]map[chan assistantdomain.Event]struct{}
}

var _ assistantdomain.Publisher = (*Hub)(nil)

func (h *Hub) Publish(event assistantdomain.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[event.ConversationID] {
		select {
		case ch <- event:
		default:
		}
	}
}

// Subscribe registers a live listener for one conversation. The returned
// func removes it and must be called when the listener goes away.
func (h *Hub) Subscribe(conversationID int64) (<-chan assistantdomain.Event, func()) {
	ch := make(chan assistantdomain.Event, hubBuffer)
	h.mu.Lock()
	if h.subs[conversationID] == nil {
		h.subs[conversationID] = map[chan assistantdomain.Event]struct{}{}
	}
	h.subs[conversationID][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs[conversationID], ch)
	}
}

// NewHub builds an empty event hub.
func NewHub() *Hub {
	return &Hub{
		subs: map[int64]map[chan assistantdomain.Event]struct{}{},
	}
}
