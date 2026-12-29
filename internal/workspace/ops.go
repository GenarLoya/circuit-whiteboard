package workspace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"circuitwb/internal/model"
)

// Operation names accepted by Apply.
const (
	OpAddComponent    = "add_component"
	OpUpdateComponent = "update_component"
	OpRemoveComponent = "remove_component"
	OpAddWire         = "add_wire"
	OpUpdateWire      = "update_wire"
	OpRemoveWire      = "remove_wire"
	OpRenameWorkspace = "rename_workspace"

	// Breadboard layout, see layout.go.
	OpAddBoard          = "add_board"
	OpUpdateBoard       = "update_board"
	OpRemoveBoard       = "remove_board"
	OpPlacePart         = "place_part"
	OpUnplacePart       = "unplace_part"
	OpAddCable          = "add_cable"
	OpUpdateCable       = "update_cable"
	OpRemoveCable       = "remove_cable"
	OpAutoWire          = "auto_wire"
	OpUpdateCutSettings = "update_cut_settings"
)

// Op is one requested change. Which fields apply depends on Op.
//
// Components can be referenced (ID, wire endpoints) by instance id, by
// designator (e.g. "U1"), or by the Ref given to an add_component earlier in
// the same batch.
type Op struct {
	Op string `json:"op"`

	// add_component / update_component / remove_component / update_wire / remove_wire
	ID  string `json:"id,omitempty"`
	Ref string `json:"ref,omitempty"` // add_component: batch-local alias

	Type       string            `json:"type,omitempty"`
	Designator *string           `json:"designator,omitempty"`
	X          *float64          `json:"x,omitempty"`
	Y          *float64          `json:"y,omitempty"`
	Rotation   *int              `json:"rotation,omitempty"`
	Props      map[string]string `json:"props,omitempty"`

	// add_wire
	A *EndpointRef `json:"a,omitempty"`
	B *EndpointRef `json:"b,omitempty"`
	// add_wire / update_wire
	Color     *string        `json:"color,omitempty"`
	Label     *string        `json:"label,omitempty"`
	Waypoints *[]model.Point `json:"waypoints,omitempty"`

	// rename_workspace
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`

	// Breadboard layout. X and Y are whole hole pitches there; A and B of a
	// cable name a hole ("BB1.a12", "BB1.top+12") or an off-board pin ("M1.1").
	Kind       string `json:"kind,omitempty"`       // add_board: 830, 400 or 170
	SplitRails *bool  `json:"splitRails,omitempty"` // add_board, update_board
	// place_part: mode seated (default), off-board or rail; At is the hole of
	// the part's first pin, or a board side such as "BB1.top" for rail mode.
	Mode string   `json:"mode,omitempty"`
	At   string   `json:"at,omitempty"`
	At2  string   `json:"at2,omitempty"` // hole of the second flexible lead
	X2   *float64 `json:"x2,omitempty"`
	Y2   *float64 `json:"y2,omitempty"`
	// add_cable, update_cable
	Bends    *[]model.Point `json:"bends,omitempty"`    // fixes the route
	Auto     *bool          `json:"auto,omitempty"`     // true: back to automatic routing
	Measured *[]float64     `json:"measured,omitempty"` // mm per segment, 0 = calculated
	Cut      *bool          `json:"cut,omitempty"`
	// update_cut_settings
	TipMM   *float64 `json:"tipMm,omitempty"`
	SlackMM *float64 `json:"slackMm,omitempty"`
}

// EndpointRef names a pin by component (id, designator or batch ref) and pin
// (id or label). It unmarshals from "U1.GPIO4" or {"instance":"U1","pin":"GPIO4"}.
type EndpointRef struct {
	Instance string `json:"instance"`
	Pin      string `json:"pin"`
}

func (e EndpointRef) String() string { return e.Instance + "." + e.Pin }

// ParseEndpoint parses "U1.GPIO4".
func ParseEndpoint(s string) (EndpointRef, error) {
	s = strings.TrimSpace(s)
	inst, pin, ok := strings.Cut(s, ".")
	if !ok || inst == "" || pin == "" {
		return EndpointRef{}, fmt.Errorf("endpoint %q must look like COMPONENT.PIN (e.g. U1.GPIO4)", s)
	}
	return EndpointRef{Instance: inst, Pin: pin}, nil
}

// UnmarshalJSON accepts a string or an object.
func (e *EndpointRef) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		v, err := ParseEndpoint(s)
		if err != nil {
			return err
		}
		*e = v
		return nil
	}
	type plain EndpointRef
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*e = EndpointRef(p)
	return nil
}

// Helpers for building ops in Go code (tests, MCP, web handlers).

// Ptr returns a pointer to v.
func Ptr[T any](v T) *T { return &v }

// AddComponent builds an add_component op.
func AddComponent(typeID string, x, y *float64, props map[string]string) Op {
	return Op{Op: OpAddComponent, Type: typeID, X: x, Y: y, Props: props}
}

// Connect builds an add_wire op from "U1.PIN" strings.
func Connect(a, b string) Op {
	ea, _ := ParseEndpoint(a)
	eb, _ := ParseEndpoint(b)
	return Op{Op: OpAddWire, A: &ea, B: &eb}
}
