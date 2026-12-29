package model

import "fmt"

// Entities of the physical breadboard layout.
const (
	EntityBoard     = "board"
	EntityPlacement = "placement"
	EntityCable     = "cable"
	EntityCutting   = "cutting"
)

// Placement modes.
const (
	PlaceSeated   = "seated"    // pins in holes
	PlaceOffBoard = "off-board" // beside the boards
	PlaceRail     = "rail"      // stands for a pair of power rails
)

// Cable origins.
const (
	CableAuto = "auto" // made by auto-wire, which may replace it
	CableUser = "user"
)

// Board is a solderless breadboard. X and Y are in hole pitches.
type Board struct {
	ID         string `json:"id"`   // e.g. "BB1"
	Kind       string `json:"kind"` // 830|400|170
	X          int    `json:"x"`
	Y          int    `json:"y"`
	SplitRails bool   `json:"splitRails"`
	LastRev    int64  `json:"lastRevision"`
}

// Placement puts a schematic component on the breadboard layout. X and Y
// locate the footprint's origin, or the first lead of a part with flexible
// leads, whose second lead is at X2, Y2.
type Placement struct {
	Instance string `json:"instance"`
	Mode     string `json:"mode"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Rotation int    `json:"rotation"`
	X2       int    `json:"x2,omitempty"`
	Y2       int    `json:"y2,omitempty"`
	Board    string `json:"board,omitempty"` // rail mode
	Side     string `json:"side,omitempty"`  // rail mode: top|bottom
	LastRev  int64  `json:"lastRevision"`
}

// CableEnd is a hole (X, Y) or, when Instance is set, a pin of an off-board part.
type CableEnd struct {
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Instance string `json:"instance,omitempty"`
	Pin      string `json:"pin,omitempty"`
}

// Cable is a solid-core wire cut to length.
type Cable struct {
	ID     string   `json:"id"`
	Number int      `json:"number"`
	A      CableEnd `json:"a"`
	B      CableEnd `json:"b"`
	Color  string   `json:"color,omitempty"`
	Label  string   `json:"label,omitempty"`
	Origin string   `json:"origin"`
	// Fixed cables run through Bends (possibly none); others are routed automatically.
	Fixed bool    `json:"fixed"`
	Bends []Point `json:"bends,omitempty"` // in hole pitches
	// Measured holds a typed length in mm per segment of a fixed cable, 0 = calculated.
	Measured []float64 `json:"measured,omitempty"`
	// A cable marked as cut keeps the route and length it had.
	Cut      bool    `json:"cut"`
	CutMM    int     `json:"cutMm,omitempty"`
	CutRoute []Point `json:"cutRoute,omitempty"`
	LastRev  int64   `json:"lastRevision"`
}

// Cutting holds the settings behind cut lengths.
type Cutting struct {
	TipMM   float64 `json:"tipMm"`
	SlackMM float64 `json:"slackMm"`
	// NextCable is the number the next cable gets; numbers are never reused.
	NextCable int `json:"-"`
}

func (c Cable) clone() Cable {
	c.Bends = append([]Point(nil), c.Bends...)
	c.Measured = append([]float64(nil), c.Measured...)
	c.CutRoute = append([]Point(nil), c.CutRoute...)
	return c
}

// Clone returns a deep copy.
func (c Cable) Clone() Cable { return c.clone() }

// Board returns the board with the given id.
func (s *Snapshot) Board(id string) (*Board, int) {
	for i := range s.Boards {
		if s.Boards[i].ID == id {
			return &s.Boards[i], i
		}
	}
	return nil, -1
}

// Placement returns the placement of an instance.
func (s *Snapshot) Placement(instance string) (*Placement, int) {
	for i := range s.Placements {
		if s.Placements[i].Instance == instance {
			return &s.Placements[i], i
		}
	}
	return nil, -1
}

// Cable returns the cable with the given id.
func (s *Snapshot) Cable(id string) (*Cable, int) {
	for i := range s.Cables {
		if s.Cables[i].ID == id {
			return &s.Cables[i], i
		}
	}
	return nil, -1
}

func (c Change) describeLayout() string {
	switch {
	case c.Board != nil:
		return fmt.Sprintf("breadboard %s (%s points)", c.Board.ID, c.Board.Kind)
	case c.Placement != nil:
		return "breadboard placement of " + c.Placement.Instance
	case c.Cable != nil:
		return fmt.Sprintf("cable %d", c.Cable.Number)
	case c.Cutting != nil:
		return fmt.Sprintf("cutting settings (tip %g mm, slack %g mm)", c.Cutting.TipMM, c.Cutting.SlackMM)
	}
	return ""
}
