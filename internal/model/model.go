// Package model holds the plain data types shared by the workspace service,
// circuit analysis, real-time hub, REST API, web UI and MCP server.
package model

import (
	"fmt"
	"strings"
	"time"
)

// Actor kinds.
const (
	ActorHuman = "human"
	ActorAgent = "agent"
)

// Actor identifies who made a change.
type Actor struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // human|agent
}

// Normalize fills defaults and clamps values.
func (a Actor) Normalize() Actor {
	a.Name = strings.TrimSpace(a.Name)
	if len(a.Name) > 64 {
		a.Name = a.Name[:64]
	}
	if a.Kind != ActorAgent {
		a.Kind = ActorHuman
	}
	if a.Name == "" {
		if a.Kind == ActorAgent {
			a.Name = "agent"
		} else {
			a.Name = "anonymous"
		}
	}
	return a
}

// Workspace is the header of a circuit document.
type Workspace struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Revision    int64     `json:"revision"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Point is a canvas coordinate.
type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Instance is a placed component.
type Instance struct {
	ID         string            `json:"id"`
	TypeID     string            `json:"type"`
	Designator string            `json:"designator"`
	X          float64           `json:"x"`
	Y          float64           `json:"y"`
	Rotation   int               `json:"rotation"`
	Props      map[string]string `json:"props"`
	LastRev    int64             `json:"lastRevision"`
}

// Endpoint is one end of a wire.
type Endpoint struct {
	Instance string `json:"instance"` // instance id
	Pin      string `json:"pin"`      // pin id
}

func (e Endpoint) String() string { return e.Instance + "." + e.Pin }

// Wire connects two pins.
type Wire struct {
	ID        string   `json:"id"`
	A         Endpoint `json:"a"`
	B         Endpoint `json:"b"`
	Color     string   `json:"color,omitempty"`
	Label     string   `json:"label,omitempty"`
	Waypoints []Point  `json:"waypoints,omitempty"`
	LastRev   int64    `json:"lastRevision"`
}

// Snapshot is the full content of a workspace at a revision.
type Snapshot struct {
	Workspace
	Instances []Instance `json:"components"`
	Wires     []Wire     `json:"wires"`

	// Physical breadboard layout; independent of the schematic above.
	Boards     []Board     `json:"boards"`
	Placements []Placement `json:"placements"`
	Cables     []Cable     `json:"cables"`
	Cutting    Cutting     `json:"cutting"`
}

// Clone returns a deep copy.
func (s *Snapshot) Clone() *Snapshot {
	c := &Snapshot{Workspace: s.Workspace}
	c.Instances = make([]Instance, len(s.Instances))
	for i, in := range s.Instances {
		in.Props = cloneMap(in.Props)
		c.Instances[i] = in
	}
	c.Wires = make([]Wire, len(s.Wires))
	for i, w := range s.Wires {
		w.Waypoints = append([]Point(nil), w.Waypoints...)
		c.Wires[i] = w
	}
	c.Boards = append([]Board{}, s.Boards...)
	c.Placements = append([]Placement{}, s.Placements...)
	c.Cables = make([]Cable, len(s.Cables))
	for i, cb := range s.Cables {
		c.Cables[i] = cb.clone()
	}
	c.Cutting = s.Cutting
	return c
}

func cloneMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Instance returns the instance with the given id.
func (s *Snapshot) Instance(id string) (*Instance, int) {
	for i := range s.Instances {
		if s.Instances[i].ID == id {
			return &s.Instances[i], i
		}
	}
	return nil, -1
}

// InstanceByDesignator finds an instance by designator (case-insensitive).
func (s *Snapshot) InstanceByDesignator(d string) *Instance {
	for i := range s.Instances {
		if strings.EqualFold(s.Instances[i].Designator, d) {
			return &s.Instances[i]
		}
	}
	return nil
}

// Wire returns the wire with the given id.
func (s *Snapshot) Wire(id string) (*Wire, int) {
	for i := range s.Wires {
		if s.Wires[i].ID == id {
			return &s.Wires[i], i
		}
	}
	return nil, -1
}

// Entity kinds in a change.
const (
	EntityWorkspace = "workspace"
	EntityInstance  = "component"
	EntityWire      = "wire"
)

// Change kinds.
const (
	ChangeAdd    = "add"
	ChangeUpdate = "update"
	ChangeDelete = "delete"
)

// Change is one entity-level effect of an operation. For add and update the
// entity field holds the state after the change; for delete it holds the last
// state before removal. Fields lists the changed fields of an update.
type Change struct {
	Kind      string     `json:"kind"`   // add|update|delete
	Entity    string     `json:"entity"` // workspace|component|wire|board|placement|cable|cutting
	ID        string     `json:"id"`
	Fields    []string   `json:"fields,omitempty"`
	Component *Instance  `json:"component,omitempty"`
	Wire      *Wire      `json:"wire,omitempty"`
	Workspace *Workspace `json:"workspace,omitempty"`
	Board     *Board     `json:"board,omitempty"`
	Placement *Placement `json:"placement,omitempty"`
	Cable     *Cable     `json:"cable,omitempty"`
	Cutting   *Cutting   `json:"cutting,omitempty"`
}

// Operation is one accepted, revisioned batch of changes.
type Operation struct {
	WorkspaceID string    `json:"workspaceId"`
	Revision    int64     `json:"revision"`
	Actor       Actor     `json:"actor"`
	At          time.Time `json:"at"`
	Changes     []Change  `json:"changes"`
}

// Describe returns a one-line description of a change.
func (c Change) Describe() string {
	verb := map[string]string{ChangeAdd: "added", ChangeUpdate: "updated", ChangeDelete: "removed"}[c.Kind]
	var what string
	switch {
	case c.Component != nil:
		what = fmt.Sprintf("component %s (%s)", c.Component.Designator, c.Component.TypeID)
	case c.Wire != nil:
		what = "wire " + c.Wire.ID
	case c.Workspace != nil:
		what = fmt.Sprintf("workspace name to %q", c.Workspace.Name)
	default:
		if what = c.describeLayout(); what == "" {
			what = c.Entity + " " + c.ID
		}
	}
	s := verb + " " + what
	if c.Kind == ChangeUpdate && len(c.Fields) > 0 && c.Workspace == nil {
		s += " (" + strings.Join(c.Fields, ", ") + ")"
	}
	return s
}

// Summary returns a one-line description of the whole operation.
func (o Operation) Summary() string {
	parts := make([]string, 0, len(o.Changes))
	for i, c := range o.Changes {
		if i == 4 {
			parts = append(parts, fmt.Sprintf("and %d more", len(o.Changes)-4))
			break
		}
		parts = append(parts, c.Describe())
	}
	return fmt.Sprintf("r%d by %s (%s): %s", o.Revision, o.Actor.Name, o.Actor.Kind, strings.Join(parts, "; "))
}
