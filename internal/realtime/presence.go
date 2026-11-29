package realtime

import (
	"sort"
	"sync"
	"time"

	"circuitwb/internal/model"
)

// AgentPresenceTTL is how long an agent stays listed after its last MCP
// activity on a workspace.
const AgentPresenceTTL = 5 * time.Minute

// Participant is someone viewing or editing a workspace.
type Participant struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"` // human|agent
	Color    string    `json:"color"`
	LastSeen time.Time `json:"lastSeen"`

	conns int
}

// CursorUpdate is an ephemeral cursor/selection broadcast (never stored).
type CursorUpdate struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Color     string       `json:"color"`
	Cursor    *model.Point `json:"cursor,omitempty"`
	Selection []string     `json:"selection,omitempty"`
}

// Presence tracks participants per workspace and broadcasts changes.
type Presence struct {
	hub *Hub
	now func() time.Time

	mu     sync.Mutex
	ws     map[string]map[string]*Participant
	lastCu map[string]time.Time // throttle per participant
}

// NewPresence creates a tracker that broadcasts through hub.
func NewPresence(hub *Hub) *Presence {
	return &Presence{hub: hub, now: time.Now, ws: map[string]map[string]*Participant{}, lastCu: map[string]time.Time{}}
}

var palette = []string{"#f97316", "#22c55e", "#3b82f6", "#e11d48", "#a855f7", "#14b8a6", "#eab308", "#ec4899"}

func colorFor(id string) string {
	h := 0
	for _, c := range id {
		h = h*31 + int(c)
	}
	if h < 0 {
		h = -h
	}
	return palette[h%len(palette)]
}

// List returns the current participants, humans first.
func (p *Presence) List(ws string) []Participant {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.listLocked(ws)
}

func (p *Presence) listLocked(ws string) []Participant {
	out := []Participant{}
	for _, x := range p.ws[ws] {
		out = append(out, *x)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind == model.ActorHuman
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (p *Presence) broadcast(ws string) {
	list := p.listLocked(ws)
	p.hub.publish(ws, Event{Kind: EventPresence, Participants: list}) // lock order: presence.mu then hub.mu
}

// JoinHuman registers a browser connection. Several tabs with the same
// client id count as one participant.
func (p *Presence) JoinHuman(ws, id, name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := p.ws[ws]
	if m == nil {
		m = map[string]*Participant{}
		p.ws[ws] = m
	}
	a := model.Actor{Name: name, Kind: model.ActorHuman}.Normalize()
	x, ok := m[id]
	if !ok {
		x = &Participant{ID: id, Name: a.Name, Kind: model.ActorHuman, Color: colorFor(id)}
		m[id] = x
	}
	x.Name = a.Name
	x.conns++
	x.LastSeen = p.now()
	p.broadcast(ws)
}

// LeaveHuman unregisters a browser connection.
func (p *Presence) LeaveHuman(ws, id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	x, ok := p.ws[ws][id]
	if !ok {
		return
	}
	x.conns--
	if x.conns <= 0 {
		delete(p.ws[ws], id)
		delete(p.lastCu, ws+"/"+id)
		if len(p.ws[ws]) == 0 {
			delete(p.ws, ws)
		}
	}
	p.broadcast(ws)
}

// TouchAgent marks an agent present on a workspace for AgentPresenceTTL.
func (p *Presence) TouchAgent(ws, name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a := model.Actor{Name: name, Kind: model.ActorAgent}.Normalize()
	id := "agent:" + a.Name
	m := p.ws[ws]
	if m == nil {
		m = map[string]*Participant{}
		p.ws[ws] = m
	}
	x, ok := m[id]
	if !ok {
		x = &Participant{ID: id, Name: a.Name, Kind: model.ActorAgent, Color: "#8b5cf6"}
		m[id] = x
	}
	x.LastSeen = p.now()
	if !ok {
		p.broadcast(ws)
	}
}

// Expire removes agents idle for longer than AgentPresenceTTL.
func (p *Presence) Expire() {
	p.mu.Lock()
	defer p.mu.Unlock()
	cut := p.now().Add(-AgentPresenceTTL)
	for ws, m := range p.ws {
		changed := false
		for id, x := range m {
			if x.Kind == model.ActorAgent && x.LastSeen.Before(cut) {
				delete(m, id)
				changed = true
			}
		}
		if changed {
			p.broadcast(ws)
		}
		if len(m) == 0 {
			delete(p.ws, ws)
		}
	}
}

// Cursor broadcasts an ephemeral cursor/selection update, throttled to 10/s
// per participant. It returns false if the update was dropped.
func (p *Presence) Cursor(ws string, u CursorUpdate) bool {
	p.mu.Lock()
	x, ok := p.ws[ws][u.ID]
	if !ok {
		p.mu.Unlock()
		return false
	}
	k := ws + "/" + u.ID
	now := p.now()
	if now.Sub(p.lastCu[k]) < 100*time.Millisecond {
		p.mu.Unlock()
		return false
	}
	p.lastCu[k] = now
	x.LastSeen = now
	u.Name, u.Color = x.Name, x.Color
	p.mu.Unlock()
	p.hub.publish(ws, Event{Kind: EventCursor, Cursor: &u})
	return true
}
