package library

import (
	"fmt"
	"math"
)

// PitchMM is the distance between two breadboard holes in millimeters.
const PitchMM = 2.54

// Footprint is the physical shape of a part, used by the breadboard layout.
//
// Coordinates have their origin at a hole; x runs along the numbered columns
// of a board and y across them, from row j towards row a.
type Footprint struct {
	// Body is the part's outline, relative to the origin.
	Body FootprintBody `json:"body"`
	// Pins gives every pin's position in whole hole pitches.
	Pins []FootprintPin `json:"pins,omitempty"`
	// Leads replaces Pins for two-pin parts whose leads can be bent.
	Leads *LeadSpan `json:"leads,omitempty"`
	// OffBoard marks parts that do not plug into a breadboard.
	OffBoard bool `json:"offBoard,omitempty"`
}

// FootprintBody is a rectangle in millimeters. With flexible leads only the
// size is used: the body sits halfway between the two leads.
type FootprintBody struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// FootprintPin places a pin of the type on the hole grid.
type FootprintPin struct {
	Pin string `json:"pin"`
	X   int    `json:"x"`
	Y   int    `json:"y"`
}

// LeadSpan is the allowed distance between two flexible leads, in pitches.
type LeadSpan struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

func (f *Footprint) validate(t *ComponentType) error {
	bad := func(field, format string, a ...any) error {
		return &ValidationError{Field: "footprint." + field, Message: fmt.Sprintf(format, a...)}
	}
	for _, v := range []float64{f.Body.X, f.Body.Y, f.Body.Width, f.Body.Height} {
		if math.IsNaN(v) || math.Abs(v) > 500 {
			return bad("body", "values must be within ±500 mm")
		}
	}
	if f.Body.Width <= 0 || f.Body.Height <= 0 {
		return bad("body", "width and height must be positive, in millimeters")
	}
	if f.Leads != nil {
		if len(t.Pins) != 2 {
			return bad("leads", "flexible leads need a part with exactly two pins, got %d", len(t.Pins))
		}
		if len(f.Pins) > 0 {
			return bad("leads", "give either pins or leads, not both")
		}
		if f.Leads.Min < 1 || f.Leads.Max < f.Leads.Min || f.Leads.Max > 100 {
			return bad("leads", "min and max must satisfy 1 <= min <= max <= 100, got %d..%d", f.Leads.Min, f.Leads.Max)
		}
		return nil
	}
	at := map[[2]int]string{}
	seen := map[string]bool{}
	for i, p := range f.Pins {
		field := fmt.Sprintf("pins[%d]", i)
		if _, ok := t.Pin(p.Pin); !ok {
			return bad(field, "the part has no pin %q", p.Pin)
		}
		if seen[p.Pin] {
			return bad(field, "pin %q appears twice", p.Pin)
		}
		seen[p.Pin] = true
		if p.X < -200 || p.X > 200 || p.Y < -200 || p.Y > 200 {
			return bad(field, "pin %q is more than 200 pitches from the origin", p.Pin)
		}
		k := [2]int{p.X, p.Y}
		if other, dup := at[k]; dup {
			return bad(field, "pins %q and %q share position (%d, %d)", other, p.Pin, p.X, p.Y)
		}
		at[k] = p.Pin
	}
	for _, p := range t.Pins {
		if !seen[p.ID] {
			return bad("pins", "pin %q has no position", p.ID)
		}
	}
	return nil
}
