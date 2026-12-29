// Package breadboard derives the physical side of a circuit from a workspace
// snapshot: holes and strips, what may be seated where, cable routes and
// lengths, checks against the schematic and the cut list. All functions are
// pure and deterministic.
//
// Positions are whole hole pitches (2.54 mm) on one plane shared by all
// boards. x grows along the numbered columns of a board, y from row j to row a.
package breadboard

import (
	"fmt"
	"math"
	"strings"
	"sync"

	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

// PitchMM is the distance between two holes.
const PitchMM = library.PitchMM

// Pt is a position in hole pitches.
type Pt struct{ X, Y int }

// Hole is one hole of a board kind, with coordinates relative to the board.
// Its x is the column number.
type Hole struct {
	Name  string `json:"name"` // "a12", "top+12"
	X     int    `json:"x"`
	Y     int    `json:"y"`
	Strip string `json:"strip"` // holes with the same strip are connected
}

// Template describes a board kind.
type Template struct {
	Kind    string `json:"kind"`
	Columns int    `json:"columns"`
	Height  int    `json:"height"` // y of the last hole row
	Rails   bool   `json:"rails"`
	Holes   []Hole `json:"holes"`

	byPos  map[Pt]int
	byName map[string]int
}

// Kinds lists the supported boards, by number of points.
var Kinds = []string{"830", "400", "170"}

var templates = sync.OnceValue(func() map[string]*Template {
	return map[string]*Template{
		"830": build("830", 63, 3, 10),
		"400": build("400", 30, 2, 5),
		"170": build("170", 17, 0, 0),
	}
})

// TemplateFor returns the template of a board kind.
func TemplateFor(kind string) (*Template, bool) {
	t, ok := templates()[kind]
	return t, ok
}

// build lays out the holes. Rails have groups of five holes, the first one at
// column railStart.
func build(kind string, columns, railStart, railGroups int) *Template {
	t := &Template{Kind: kind, Columns: columns, Rails: railGroups > 0, byPos: map[Pt]int{}, byName: map[string]int{}}
	add := func(name string, x, y int, strip string) {
		t.byPos[Pt{x, y}] = len(t.Holes)
		t.byName[name] = len(t.Holes)
		t.Holes = append(t.Holes, Hole{name, x, y, strip})
		t.Height = max(t.Height, y)
	}
	top := 0
	rail := func(side, sign string, y int) {
		for g := 0; g < railGroups; g++ {
			half := "L"
			if g >= railGroups/2 {
				half = "R"
			}
			for i := 0; i < 5; i++ {
				x := railStart + g*6 + i
				add(fmt.Sprintf("%s%s%d", side, sign, x), x, y, side+sign+half)
			}
		}
	}
	if t.Rails {
		rail("top", "-", 0)
		rail("top", "+", 1)
		top = 4
	}
	for i, row := range "jihgf" {
		for c := 1; c <= columns; c++ {
			add(fmt.Sprintf("%c%d", row, c), c, top+i, fmt.Sprintf("f-j%d", c))
		}
	}
	for i, row := range "edcba" {
		for c := 1; c <= columns; c++ {
			add(fmt.Sprintf("%c%d", row, c), c, top+7+i, fmt.Sprintf("a-e%d", c))
		}
	}
	if t.Rails {
		rail("bottom", "-", top+14)
		rail("bottom", "+", top+15)
	}
	return t
}

// placedHole is a hole of a placed board, in shared coordinates.
type placedHole struct {
	board string
	name  string
	strip string // unique across boards
	at    Pt
}

func (h placedHole) ref() string { return h.board + "." + h.name }

// stripID joins both halves of a rail unless the board has split rails.
func stripID(b *model.Board, local string) string {
	if !b.SplitRails && isRail(local) {
		local = local[:len(local)-1]
	}
	return b.ID + ":" + local
}

func isRail(strip string) bool {
	return strings.HasPrefix(strip, "top") || strings.HasPrefix(strip, "bottom")
}

// StripName returns a strip id as people read it, e.g. "BB1 a-e12".
func StripName(id string) string { return strings.Replace(id, ":", " ", 1) }

// Overlap reports whether two boards would occupy the same space.
func Overlap(a, b *model.Board) bool {
	ta, ok1 := TemplateFor(a.Kind)
	tb, ok2 := TemplateFor(b.Kind)
	if !ok1 || !ok2 {
		return false
	}
	// outlines reach one pitch beyond the outer holes
	return a.X < b.X+tb.Columns+1 && b.X < a.X+ta.Columns+1 &&
		a.Y-1 < b.Y+tb.Height+1 && b.Y-1 < a.Y+ta.Height+1
}

// onBoard reports whether p lies within a board's outline.
func onBoard(b *model.Board, p Pt) bool {
	t, ok := TemplateFor(b.Kind)
	return ok && p.X > b.X && p.X <= b.X+t.Columns && p.Y >= b.Y && p.Y <= b.Y+t.Height
}

func rotate(x, y float64, rot int) (float64, float64) {
	switch rot {
	case 90:
		return -y, x
	case 180:
		return -x, -y
	case 270:
		return y, -x
	}
	return x, y
}

func round(v float64) int { return int(math.Round(v)) }
