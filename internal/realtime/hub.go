// Package realtime fans accepted operations and presence out to browsers over
// Server-Sent Events. Agents (MCP) are never subscribers.
package realtime

import (
	"sync"

	"circuitwb/internal/model"
)

// Event kinds.
const (
	EventOp       = "op"
	EventPresence = "presence"
	EventCursor   = "cursor"
	EventDeleted  = "deleted"
)

// Event is delivered to subscribers of one workspace.
type Event struct {
	Kind         string
	Op           *model.Operation
	Participants []Participant
	Cursor       *CursorUpdate
}

// SubscriberBuffer is the per-subscriber queue length. A subscriber that
// falls this far behind is dropped; it reconnects and resumes from its last
// revision.
const SubscriberBuffer = 64

// Sub is one subscription.
type Sub struct {
	C  <-chan Event
	c  chan Event
	ws string
}

// Hub is the in-process broadcaster.
type Hub struct {
	mu     sync.Mutex
	subs   map[string]map[*Sub]struct{}
	closed bool
}

// NewHub creates a hub.
func NewHub() *Hub { return &Hub{subs: map[string]map[*Sub]struct{}{}} }

// Subscribe registers a subscriber for a workspace. It returns nil after Close.
func (h *Hub) Subscribe(ws string) *Sub {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil
	}
	c := make(chan Event, SubscriberBuffer)
	s := &Sub{C: c, c: c, ws: ws}
	if h.subs[ws] == nil {
		h.subs[ws] = map[*Sub]struct{}{}
	}
	h.subs[ws][s] = struct{}{}
	return s
}

// Unsubscribe removes a subscriber (safe to call twice).
func (h *Hub) Unsubscribe(s *Sub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drop(s)
}

func (h *Hub) drop(s *Sub) {
	m := h.subs[s.ws]
	if _, ok := m[s]; !ok {
		return
	}
	delete(m, s)
	close(s.c)
	if len(m) == 0 {
		delete(h.subs, s.ws)
	}
}

// Count returns the number of subscribers of a workspace.
func (h *Hub) Count(ws string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs[ws])
}

func (h *Hub) publish(ws string, ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs[ws] {
		select {
		case s.c <- ev:
		default:
			h.drop(s) // too slow: it will reconnect and resume
		}
	}
}

// PublishOperation implements workspace.Publisher.
func (h *Hub) PublishOperation(op *model.Operation) {
	h.publish(op.WorkspaceID, Event{Kind: EventOp, Op: op})
}

// WorkspaceDeleted implements workspace.Publisher.
func (h *Hub) WorkspaceDeleted(id string) {
	h.mu.Lock()
	subs := h.subs[id]
	for s := range subs {
		select {
		case s.c <- Event{Kind: EventDeleted}:
		default:
		}
		h.drop(s)
	}
	h.mu.Unlock()
}

// Close ends every subscription (used on shutdown so SSE handlers return).
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, m := range h.subs {
		for s := range m {
			h.drop(s)
		}
	}
}
