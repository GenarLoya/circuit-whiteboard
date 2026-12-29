package breadboard

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"circuitwb/internal/circuit"
	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

// RailType is the schematic part that stands for a pair of power rails.
const RailType = "breadboard-power-rail"

// PinPos is where a pin of a placed part is.
type PinPos struct {
	Pin string
	At  Pt
}

// body is a part's outline in pitches: a rectangle turned by the direction
// (ux, uy) around its center, plus the leads of a flexible part.
type body struct {
	cx, cy, hw, hh float64
	ux, uy         float64
	leads          bool
	ax, ay, bx, by float64
}

func (b *body) contains(x, y float64) bool {
	const eps = 0.01
	dx, dy := x-b.cx, y-b.cy
	if math.Abs(dx*b.ux+dy*b.uy) < b.hw-eps && math.Abs(-dx*b.uy+dy*b.ux) < b.hh-eps {
		return true
	}
	return b.leads && segDist(x, y, b.ax, b.ay, b.bx, b.by) < 0.4
}

// corners returns the outline for drawing.
func (b *body) corners() []model.Point {
	var out []model.Point
	for _, s := range [][2]float64{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}} {
		w, h := s[0]*b.hw, s[1]*b.hh
		out = append(out, model.Point{X: b.cx + w*b.ux - h*b.uy, Y: b.cy + w*b.uy + h*b.ux})
	}
	return out
}

func segDist(x, y, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	t := 0.0
	if l := dx*dx + dy*dy; l > 0 {
		t = math.Max(0, math.Min(1, ((x-ax)*dx+(y-ay)*dy)/l))
	}
	return math.Hypot(x-ax-t*dx, y-ay-t*dy)
}

type part struct {
	in      *model.Instance
	t       *library.ComponentType
	p       *model.Placement
	pins    []PinPos
	body    *body
	toScale bool
}

func (p *part) pinAt(id string) (Pt, bool) {
	for _, pp := range p.pins {
		if pp.Pin == id {
			return pp.At, true
		}
	}
	return Pt{}, false
}

// Layout answers questions about one snapshot.
type Layout struct {
	s     *model.Snapshot
	types circuit.Types
	nl    *circuit.Netlist
	holes map[Pt]placedHole
	strip map[string][]placedHole
	parts []*part
	byID  map[string]*part
	pinAt map[Pt]string // "U1.GPIO4" of the pin seated or lying there
	endAt map[Pt]int    // cable number ending there
}

// New indexes a snapshot. It keeps references to s, which must not change
// while the layout is in use.
func New(s *model.Snapshot, types circuit.Types) *Layout {
	l := &Layout{s: s, types: types, holes: map[Pt]placedHole{}, strip: map[string][]placedHole{},
		byID: map[string]*part{}, pinAt: map[Pt]string{}, endAt: map[Pt]int{}}
	for i := range s.Boards {
		b := &s.Boards[i]
		t, ok := TemplateFor(b.Kind)
		if !ok {
			continue
		}
		for _, h := range t.Holes {
			ph := placedHole{b.ID, h.Name, stripID(b, h.Strip), Pt{b.X + h.X, b.Y + h.Y}}
			l.holes[ph.at] = ph
			l.strip[ph.strip] = append(l.strip[ph.strip], ph)
		}
	}
	for i := range s.Placements {
		pl := &s.Placements[i]
		in, _ := s.Instance(pl.Instance)
		if in == nil {
			continue
		}
		p := l.place(in, pl)
		l.parts = append(l.parts, p)
		l.byID[in.ID] = p
		for _, pp := range p.pins {
			l.pinAt[pp.At] = in.Designator + "." + pp.Pin
		}
	}
	for i := range s.Cables {
		for _, e := range []model.CableEnd{s.Cables[i].A, s.Cables[i].B} {
			if e.Instance == "" {
				l.endAt[Pt{e.X, e.Y}] = s.Cables[i].Number
			}
		}
	}
	return l
}

// netlist derives the schematic nets on first use.
func (l *Layout) netlist() *circuit.Netlist {
	if l.nl == nil {
		l.nl = circuit.Build(l.s, l.types)
	}
	return l.nl
}

// place computes pin positions and outline of an instance at a placement.
func (l *Layout) place(in *model.Instance, pl *model.Placement) *part {
	p := &part{in: in, p: pl}
	p.t, _ = l.types.Get(in.TypeID)
	if p.t == nil || pl.Mode == model.PlaceRail {
		p.toScale = p.t != nil
		return p
	}
	at := func(x, y int) Pt {
		dx, dy := rotate(float64(x), float64(y), pl.Rotation)
		return Pt{pl.X + round(dx), pl.Y + round(dy)}
	}
	rect := func(x, y, w, h float64) *body {
		cx, cy := rotate(x+w/2, y+h/2, pl.Rotation)
		ux, uy := rotate(1, 0, pl.Rotation)
		return &body{cx: float64(pl.X) + cx, cy: float64(pl.Y) + cy, hw: w / 2, hh: h / 2, ux: ux, uy: uy}
	}
	fp := p.t.Footprint
	switch {
	case fp != nil && fp.Leads != nil:
		p.toScale = true
		a, b := Pt{pl.X, pl.Y}, Pt{pl.X2, pl.Y2}
		if pl.Mode == model.PlaceOffBoard {
			b = at(max(fp.Leads.Min, 1), 0)
		}
		p.pins = []PinPos{{p.t.Pins[0].ID, a}, {p.t.Pins[1].ID, b}}
		dx, dy := float64(b.X-a.X), float64(b.Y-a.Y)
		d := math.Hypot(dx, dy)
		if d == 0 {
			d, dx = 1, 1
		}
		p.body = &body{cx: float64(a.X+b.X) / 2, cy: float64(a.Y+b.Y) / 2, hw: fp.Body.Width / PitchMM / 2, hh: fp.Body.Height / PitchMM / 2,
			ux: dx / d, uy: dy / d, leads: true, ax: float64(a.X), ay: float64(a.Y), bx: float64(b.X), by: float64(b.Y)}
	case fp != nil && len(fp.Pins) > 0:
		p.toScale = true
		for _, fpin := range fp.Pins {
			p.pins = append(p.pins, PinPos{fpin.Pin, at(fpin.X, fpin.Y)})
		}
		b := fp.Body
		p.body = rect(b.X/PitchMM, b.Y/PitchMM, b.Width/PitchMM, b.Height/PitchMM)
	default:
		// No footprint: borrow the schematic symbol, one pitch per grid step.
		const unit = 20.0
		w, h := float64(p.t.Width)/unit, float64(p.t.Height)/unit
		used := map[Pt]bool{}
		for _, pin := range p.t.Pins {
			o := float64(pin.Offset) / unit
			x, y := 0.0, o
			switch pin.Side {
			case library.SideRight:
				x = math.Ceil(w)
			case library.SideTop:
				x, y = o, 0
			case library.SideBottom:
				x, y = o, math.Ceil(h)
			}
			q := Pt{round(x), round(y)}
			for used[q] {
				if pin.Side == library.SideTop || pin.Side == library.SideBottom {
					q.X++
				} else {
					q.Y++
				}
			}
			used[q] = true
			p.pins = append(p.pins, PinPos{pin.ID, at(q.X, q.Y)})
		}
		p.body = rect(0, 0, math.Ceil(w), math.Ceil(h))
	}
	return p
}

// PlacementError says why a part cannot go somewhere.
type PlacementError struct {
	Pin     string // the pin at fault, if any
	Message string
}

func (e *PlacementError) Error() string { return e.Message }

// CanSeat reports whether a type plugs into breadboard holes.
func CanSeat(t *library.ComponentType) bool {
	return t != nil && t.Footprint != nil && !t.Footprint.OffBoard && (t.Footprint.Leads != nil || len(t.Footprint.Pins) > 0)
}

// CheckPlacement validates a placement against everything else in the layout.
// The instance's own current placement is ignored.
func (l *Layout) CheckPlacement(pl model.Placement) error {
	in, _ := l.s.Instance(pl.Instance)
	if in == nil {
		return &PlacementError{Message: fmt.Sprintf("component %q not found", pl.Instance)}
	}
	fail := func(pin, format string, a ...any) error {
		return &PlacementError{Pin: pin, Message: in.Designator + pinSuffix(pin) + " " + fmt.Sprintf(format, a...)}
	}
	p := l.place(in, &pl)
	if p.t == nil {
		return fail("", "has a type that is no longer in the library")
	}
	if pl.Mode == model.PlaceRail {
		b, _ := l.s.Board(pl.Board)
		if p.t.ID != RailType {
			return fail("", "is not a power rail part")
		}
		if b == nil {
			return fail("", "needs an existing board, got %q", pl.Board)
		}
		if t, _ := TemplateFor(b.Kind); t == nil || !t.Rails {
			return fail("", "cannot use board %s: it has no power rails", b.ID)
		}
		if pl.Side != "top" && pl.Side != "bottom" {
			return fail("", "needs side top or bottom")
		}
		for _, o := range l.parts {
			if o.in.ID != in.ID && o.p.Mode == model.PlaceRail && o.p.Board == pl.Board && o.p.Side == pl.Side {
				return fail("", "cannot use the %s rails of %s: %s already does", pl.Side, pl.Board, o.in.Designator)
			}
		}
		return nil
	}
	if p.t.ID == RailType {
		return fail("", "stands for a pair of rails: assign it to a side of a board")
	}
	others := map[Pt]string{}
	for _, o := range l.parts {
		if o.in.ID == in.ID {
			continue
		}
		for _, pp := range o.pins {
			others[pp.At] = o.in.Designator + "." + pp.Pin
		}
	}
	if pl.Mode == model.PlaceOffBoard {
		for _, pp := range p.pins {
			for i := range l.s.Boards {
				if onBoard(&l.s.Boards[i], pp.At) {
					return fail(pp.Pin, "would lie on board %s; seat the part or move it beside the board", l.s.Boards[i].ID)
				}
			}
			if o, ok := others[pp.At]; ok {
				return fail(pp.Pin, "would lie on %s", o)
			}
		}
		return nil
	}
	if !CanSeat(p.t) {
		return fail("", "has no breadboard footprint, so it can only be placed beside a board")
	}
	if fl := p.t.Footprint.Leads; fl != nil {
		d := math.Hypot(float64(pl.X2-pl.X), float64(pl.Y2-pl.Y))
		if d < float64(fl.Min)-1e-9 || d > float64(fl.Max)+1e-9 {
			return fail("", "needs its leads %d to %d holes apart, got %.1f", fl.Min, fl.Max, d)
		}
	}
	for _, pp := range p.pins {
		h, ok := l.holes[pp.At]
		if !ok {
			return fail(pp.Pin, "is not over a hole")
		}
		if o, ok := others[pp.At]; ok {
			return fail(pp.Pin, "cannot use %s: %s is there", h.ref(), o)
		}
		if n, ok := l.endAt[pp.At]; ok {
			return fail(pp.Pin, "cannot use %s: cable %d ends there", h.ref(), n)
		}
		if o := l.coveredBy(pp.At, in.ID); o != nil {
			return fail(pp.Pin, "cannot use %s: it is under %s", h.ref(), o.in.Designator)
		}
	}
	for _, at := range sortedPts(others) {
		if p.body.contains(float64(at.X), float64(at.Y)) {
			return fail("", "would cover %s", others[at])
		}
	}
	for _, at := range sortedPts(l.endAt) {
		if p.body.contains(float64(at.X), float64(at.Y)) {
			return fail("", "would cover the end of cable %d", l.endAt[at])
		}
	}
	return nil
}

func pinSuffix(pin string) string {
	if pin == "" {
		return ""
	}
	return " pin " + pin
}

func sortedPts[V any](m map[Pt]V) []Pt {
	out := make([]Pt, 0, len(m))
	for p := range m {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Y != out[j].Y {
			return out[i].Y < out[j].Y
		}
		return out[i].X < out[j].X
	})
	return out
}

// coveredBy returns the part whose body lies over a hole, ignoring one instance.
func (l *Layout) coveredBy(at Pt, except string) *part {
	for _, p := range l.parts {
		if p.in.ID != except && p.body != nil && p.body.contains(float64(at.X), float64(at.Y)) {
			return p
		}
	}
	return nil
}

// free reports whether a cable can end in the hole at p.
func (l *Layout) free(p Pt) bool {
	if _, ok := l.holes[p]; !ok {
		return false
	}
	if _, ok := l.pinAt[p]; ok {
		return false
	}
	if _, ok := l.endAt[p]; ok {
		return false
	}
	return l.coveredBy(p, "") == nil
}

// CheckEnd validates a cable end. except is the number of the cable being
// edited, whose own ends do not count as occupied.
func (l *Layout) CheckEnd(e model.CableEnd, except int) error {
	if e.Instance != "" {
		p := l.byID[e.Instance]
		in, _ := l.s.Instance(e.Instance)
		if in == nil {
			return fmt.Errorf("component %q not found", e.Instance)
		}
		if p == nil {
			return fmt.Errorf("%s is not placed on the breadboard layout", in.Designator)
		}
		if p.p.Mode != model.PlaceOffBoard {
			return fmt.Errorf("%s is seated on a board: end the cable in a free hole of the pin's strip", in.Designator)
		}
		if _, ok := p.pinAt(e.Pin); !ok {
			return fmt.Errorf("%s has no pin %q", in.Designator, e.Pin)
		}
		return nil
	}
	at := Pt{e.X, e.Y}
	h, ok := l.holes[at]
	if !ok {
		return fmt.Errorf("there is no hole at (%d, %d)", e.X, e.Y)
	}
	if o, ok := l.pinAt[at]; ok {
		return fmt.Errorf("hole %s is occupied by %s", h.ref(), o)
	}
	if n, ok := l.endAt[at]; ok && n != except {
		return fmt.Errorf("hole %s is occupied by cable %d", h.ref(), n)
	}
	if p := l.coveredBy(at, ""); p != nil {
		return fmt.Errorf("hole %s is under %s", h.ref(), p.in.Designator)
	}
	return nil
}

// EndPos returns the position of a cable end.
func (l *Layout) EndPos(e model.CableEnd) (Pt, bool) {
	if e.Instance == "" {
		return Pt{e.X, e.Y}, true
	}
	if p := l.byID[e.Instance]; p != nil {
		return p.pinAt(e.Pin)
	}
	return Pt{}, false
}

// EndRef names a cable end, e.g. "BB1.a12" or "M1.1".
func (l *Layout) EndRef(e model.CableEnd) string {
	if e.Instance != "" {
		if in, _ := l.s.Instance(e.Instance); in != nil {
			return in.Designator + "." + e.Pin
		}
		return e.Instance + "." + e.Pin
	}
	if h, ok := l.holes[Pt{e.X, e.Y}]; ok {
		return h.ref()
	}
	return fmt.Sprintf("(%d, %d)", e.X, e.Y)
}

// FindHole resolves a hole name on a board to its position.
func (l *Layout) FindHole(board, name string) (Pt, error) {
	b, _ := l.s.Board(board)
	if b == nil {
		return Pt{}, fmt.Errorf("board %q not found", board)
	}
	t, ok := TemplateFor(b.Kind)
	if !ok {
		return Pt{}, fmt.Errorf("board %s has unknown kind %q", board, b.Kind)
	}
	i, ok := t.byName[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return Pt{}, fmt.Errorf("board %s has no hole %q (use names like a12 or top+12)", board, name)
	}
	return Pt{b.X + t.Holes[i].X, b.Y + t.Holes[i].Y}, nil
}

// PartsOn returns the instances with a pin in a board or assigned to its
// rails, split into those entirely on it and those shared with another board.
func (l *Layout) PartsOn(board string) (whole, shared []string) {
	for _, p := range l.parts {
		if p.p.Mode == model.PlaceRail {
			if p.p.Board == board {
				whole = append(whole, p.in.ID)
			}
			continue
		}
		if p.p.Mode != model.PlaceSeated {
			continue
		}
		on, off := false, false
		for _, pp := range p.pins {
			if l.holes[pp.At].board == board {
				on = true
			} else {
				off = true
			}
		}
		switch {
		case on && off:
			shared = append(shared, p.in.ID)
		case on:
			whole = append(whole, p.in.ID)
		}
	}
	return whole, shared
}

// EndOnBoard reports whether a cable end is a hole of the board.
func (l *Layout) EndOnBoard(e model.CableEnd, board string) bool {
	return e.Instance == "" && l.holes[Pt{e.X, e.Y}].board == board
}

// Designator returns the name of an instance for messages.
func (l *Layout) Designator(id string) string {
	if in, _ := l.s.Instance(id); in != nil {
		return in.Designator
	}
	return id
}

// SeatOrigin returns the footprint origin that puts the type's first pin on p.
func SeatOrigin(t *library.ComponentType, p Pt, rot int) Pt {
	if t.Footprint == nil || t.Footprint.Leads != nil {
		return p
	}
	for _, fp := range t.Footprint.Pins {
		if fp.Pin == t.Pins[0].ID {
			dx, dy := rotate(float64(fp.X), float64(fp.Y), rot)
			return Pt{p.X - round(dx), p.Y - round(dy)}
		}
	}
	return p
}

// SecondLead returns the default position of the second flexible lead.
func SecondLead(t *library.ComponentType, p Pt, rot int) Pt {
	dx, dy := rotate(float64(DefaultSpan(t)), 0, rot)
	return Pt{p.X + round(dx), p.Y + round(dy)}
}

type box struct{ x1, y1, x2, y2 float64 }

func (p *part) box() box {
	b := box{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	grow := func(x, y float64) {
		b = box{math.Min(b.x1, x), math.Min(b.y1, y), math.Max(b.x2, x), math.Max(b.y2, y)}
	}
	for _, pp := range p.pins {
		grow(float64(pp.At.X), float64(pp.At.Y))
	}
	if p.body != nil {
		for _, c := range p.body.corners() {
			grow(c.X, c.Y)
		}
	}
	return b
}

// FreeSpot finds a place beside the boards for an off-board part.
func (l *Layout) FreeSpot(pl model.Placement) model.Placement {
	in, _ := l.s.Instance(pl.Instance)
	if in == nil {
		return pl
	}
	x, y := 0, 0
	for i := range l.s.Boards {
		if t, ok := TemplateFor(l.s.Boards[i].Kind); ok {
			x = max(x, l.s.Boards[i].X+t.Columns)
			y = min(y, l.s.Boards[i].Y)
		}
	}
	pl.X, pl.Y = 0, 0
	b := l.place(in, &pl).box()
	pl.X = x + 4 - int(math.Floor(b.x1))
	for pl.Y = y - int(math.Floor(b.y1)); ; pl.Y++ {
		me := l.place(in, &pl).box()
		clear := true
		for _, o := range l.parts {
			if o.in.ID == in.ID || len(o.pins) == 0 {
				continue
			}
			if ob := o.box(); me.x1 < ob.x2+1 && ob.x1 < me.x2+1 && me.y1 < ob.y2+1 && ob.y1 < me.y2+1 {
				clear = false
			}
		}
		if clear || pl.Y > 10000 {
			return pl
		}
	}
}

// CheckBoards validates board positions and what lies beside the boards.
func (l *Layout) CheckBoards() error {
	for i := range l.s.Boards {
		for j := i + 1; j < len(l.s.Boards); j++ {
			if a, b := &l.s.Boards[i], &l.s.Boards[j]; Overlap(a, b) {
				return fmt.Errorf("boards %s and %s would overlap", a.ID, b.ID)
			}
		}
	}
	for _, p := range l.parts {
		if p.p.Mode == model.PlaceOffBoard {
			if err := l.CheckPlacement(*p.p); err != nil {
				return err
			}
		}
	}
	return nil
}

// CableViews derives every cable, in the order of the snapshot.
func (l *Layout) CableViews() []CableView {
	out := []CableView{}
	routes := l.Routes()
	for i := range l.s.Cables {
		out = append(out, l.cableView(&l.s.Cables[i], routes[i]))
	}
	return out
}
