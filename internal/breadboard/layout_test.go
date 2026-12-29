package breadboard

import (
	"fmt"
	"strings"
	"testing"

	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

type typeMap map[string]*library.ComponentType

func (m typeMap) Get(id string) (*library.ComponentType, bool) { t, ok := m[id]; return t, ok }

func builtins(t testing.TB) typeMap {
	t.Helper()
	b, err := library.LoadBuiltins()
	if err != nil {
		t.Fatal(err)
	}
	b["mystery"] = &library.ComponentType{ID: "mystery", Name: "Mystery", Category: "sensor", Prefix: "X", Width: 60, Height: 60,
		Pins: []library.Pin{{ID: "a", Label: "a", Side: "l", Offset: 20, Role: "passive"}, {ID: "b", Label: "b", Side: "l", Offset: 40, Role: "passive"}}}
	return b
}

// world builds snapshots by hand.
type world struct {
	t     testing.TB
	types typeMap
	s     *model.Snapshot
}

func newWorld(t testing.TB) *world {
	return &world{t: t, types: builtins(t), s: &model.Snapshot{Cutting: model.Cutting{TipMM: 7, SlackMM: 3, NextCable: 1}}}
}

func (w *world) board(id, kind string, x, y int) *world {
	w.s.Boards = append(w.s.Boards, model.Board{ID: id, Kind: kind, X: x, Y: y})
	return w
}
func (w *world) part(des, typ string) *world {
	w.s.Instances = append(w.s.Instances, model.Instance{ID: des, TypeID: typ, Designator: des})
	return w
}
func (w *world) wire(a, b string) *world {
	ep := func(s string) model.Endpoint {
		i, p, _ := strings.Cut(s, ".")
		return model.Endpoint{Instance: i, Pin: p}
	}
	w.s.Wires = append(w.s.Wires, model.Wire{ID: fmt.Sprintf("w%d", len(w.s.Wires)), A: ep(a), B: ep(b)})
	return w
}
func (w *world) l() *Layout { return New(w.s, w.types) }
func (w *world) hole(ref string) Pt {
	w.t.Helper()
	b, h, _ := strings.Cut(ref, ".")
	p, err := w.l().FindHole(b, h)
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

// seat puts the footprint's origin at a hole.
func (w *world) placement(des, hole string, rot int) model.Placement {
	p := w.hole(hole)
	return model.Placement{Instance: des, Mode: model.PlaceSeated, X: p.X, Y: p.Y, Rotation: rot}
}
func (w *world) put(pl model.Placement) *world {
	w.t.Helper()
	if err := w.l().CheckPlacement(pl); err != nil {
		w.t.Fatal(err)
	}
	w.s.Placements = append(w.s.Placements, pl)
	return w
}
func (w *world) seat(des, hole string, rot int) *world { return w.put(w.placement(des, hole, rot)) }
func (w *world) leads(des, a, b string) *world {
	pl := w.placement(des, a, 0)
	q := w.hole(b)
	pl.X2, pl.Y2 = q.X, q.Y
	return w.put(pl)
}
func (w *world) aside(des string, x, y int) *world {
	return w.put(model.Placement{Instance: des, Mode: model.PlaceOffBoard, X: x, Y: y})
}
func (w *world) cable(a, b string) *world {
	w.t.Helper()
	end := func(s string) model.CableEnd {
		i, p, _ := strings.Cut(s, ".")
		if b, _ := w.s.Board(i); b == nil {
			return model.CableEnd{Instance: i, Pin: p}
		}
		h := w.hole(s)
		return model.CableEnd{X: h.X, Y: h.Y}
	}
	c := model.Cable{ID: fmt.Sprintf("k%d", w.s.Cutting.NextCable), Number: w.s.Cutting.NextCable, A: end(a), B: end(b), Origin: model.CableUser}
	for _, e := range []model.CableEnd{c.A, c.B} {
		if err := w.l().CheckEnd(e, 0); err != nil {
			w.t.Fatal(err)
		}
	}
	w.s.Cutting.NextCable++
	w.s.Cables = append(w.s.Cables, c)
	return w
}
func (w *world) kinds() string {
	var out []string
	for _, c := range w.l().Checks() {
		out = append(out, c.Kind)
	}
	return strings.Join(out, " ")
}

func TestBoardTemplates(t *testing.T) {
	for kind, want := range map[string]struct{ points, columns int }{"830": {830, 63}, "400": {400, 30}, "170": {170, 17}} {
		b, ok := TemplateFor(kind)
		if !ok || len(b.Holes) != want.points || b.Columns != want.columns {
			t.Fatalf("%s: %d holes, %d columns", kind, len(b.Holes), b.Columns)
		}
		if len(b.byPos) != want.points || len(b.byName) != want.points {
			t.Errorf("%s: holes share a position or a name", kind)
		}
		if b.Rails != (kind != "170") {
			t.Errorf("%s: rails = %v", kind, b.Rails)
		}
	}
	// With row 1 on top and column a on the left, + is left of − on both sides,
	// so from j (top) to a (bottom) the order is − + ... − +.
	b, _ := TemplateFor("830")
	y := func(n string) int { return b.Holes[b.byName[n]].Y }
	if !(y("top-3") < y("top+3") && y("top+3") < y("j3") && y("a3") < y("bottom-3") && y("bottom-3") < y("bottom+3")) {
		t.Error("rail order does not match the board")
	}
	if y("f1")-y("g1") != 1 || y("e1")-y("f1") != 3 || y("j1")-y("top+3") != 3 {
		t.Error("row spacing")
	}
	for _, n := range []string{"top+3", "top+7", "top+9", "bottom-61"} {
		if _, ok := b.byName[n]; !ok {
			t.Errorf("no hole %s", n)
		}
	}
	for _, n := range []string{"top+2", "top+8", "top+62"} {
		if _, ok := b.byName[n]; ok {
			t.Errorf("unexpected hole %s", n)
		}
	}
}

func TestBoardOverlap(t *testing.T) {
	a := &model.Board{ID: "BB1", Kind: "830"}
	for _, tc := range []struct {
		x, y int
		want bool
	}{{0, 0, true}, {10, 10, true}, {0, 20, true}, {0, 21, false}, {63, 0, true}, {64, 0, false}, {-64, 0, false}} {
		if got := Overlap(a, &model.Board{ID: "BB2", Kind: "830", X: tc.x, Y: tc.y}); got != tc.want {
			t.Errorf("at (%d, %d): overlap = %v", tc.x, tc.y, got)
		}
	}
}

func TestStrips(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0)
	same := func(a, b string) bool {
		l := w.l()
		return l.holes[w.hole("BB1."+a)].strip == l.holes[w.hole("BB1."+b)].strip
	}
	for _, tc := range []struct {
		a, b string
		want bool
	}{{"a12", "d12", true}, {"f3", "j3", true}, {"e12", "f12", false}, {"a12", "a13", false},
		{"top+3", "top+61", true}, {"top+3", "top-3", false}, {"top+3", "bottom+3", false}} {
		if got := same(tc.a, tc.b); got != tc.want {
			t.Errorf("%s and %s connected = %v", tc.a, tc.b, got)
		}
	}
	w.s.Boards[0].SplitRails = true
	if same("top+3", "top+61") || !same("top+3", "top+31") || !same("top+33", "top+61") {
		t.Error("split rails: each half must be its own strip")
	}
}

func TestSeatMicrocontroller(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).part("U1", "arduino-nano").seat("U1", "BB1.i10", 0)
	p := w.l().byID["U1"]
	d13, _ := p.pinAt("D13")
	d12, _ := p.pinAt("D12")
	if d13.Y-d12.Y != 6 || d13.X != d12.X {
		t.Fatalf("rows at %v and %v", d13, d12)
	}
	w.part("R1", "resistor")
	pl := w.placement("R1", "BB1.e10", 0) // under the Nano
	pl.X2, pl.Y2 = pl.X+5, pl.Y
	if err := w.l().CheckPlacement(pl); err == nil {
		t.Fatal("seated under the Nano")
	}
}

func TestSeatRejections(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).part("U1", "ic-74hc595").part("U2", "ic-74hc595").part("X1", "mystery").part("M1", "dc-motor-130").
		seat("U1", "BB1.f10", 0)
	for _, tc := range []struct {
		name string
		pl   model.Placement
		msg  string
	}{
		{"occupied", w.placement("U2", "BB1.f17", 0), "pin QB cannot use BB1.e17: U1.GND is there"},
		{"off the board", w.placement("U2", "BB1.f60", 0), "is not over a hole"},
		{"no footprint", w.placement("X1", "BB1.a1", 0), "no breadboard footprint"},
		{"off-board part over a board", model.Placement{Instance: "M1", Mode: model.PlaceOffBoard, X: 30, Y: 5}, "would lie on board BB1"},
	} {
		err := w.l().CheckPlacement(tc.pl)
		if err == nil || !strings.Contains(err.Error(), tc.msg) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	w.cable("BB1.a30", "BB1.a40")
	if err := w.l().CheckPlacement(w.placement("U2", "BB1.f30", 0)); err != nil {
		t.Errorf("free spot: %v", err)
	}
	w.cable("BB1.e25", "BB1.b25")
	if err := w.l().CheckPlacement(w.placement("U2", "BB1.f20", 0)); err == nil || !strings.Contains(err.Error(), "cable 2") {
		t.Errorf("hole used by a cable: %v", err)
	}
}

func TestFlexibleLeads(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).part("R1", "resistor").leads("R1", "BB1.a5", "BB1.a10")
	if w.l().free(w.hole("BB1.a7")) {
		t.Error("the hole under the resistor is free")
	}
	pl := w.placement("R1", "BB1.a5", 0)
	pl.X2, pl.Y2 = pl.X+1, pl.Y
	if err := w.l().CheckPlacement(pl); err == nil || !strings.Contains(err.Error(), "3 to 20 holes apart") {
		t.Errorf("too short: %v", err)
	}
}

func TestSeatAcrossTwoBoards(t *testing.T) {
	// facing rails between the boards leave rows a and j exactly 10 apart
	w := newWorld(t).board("BB1", "830", 0, 0).board("BB2", "830", 0, 21).part("U1", "esp32-devkitc-v4").seat("U1", "BB1.a10", 0)
	whole, shared := w.l().PartsOn("BB1")
	if len(whole) != 0 || len(shared) != 1 {
		t.Fatalf("whole %v shared %v", whole, shared)
	}
	for _, h := range []string{"BB1.b10", "BB1.e28", "BB2.i10", "BB2.f28"} {
		if !w.l().free(w.hole(h)) {
			t.Errorf("%s should stay free", h)
		}
	}
}

func TestReachableHoles(t *testing.T) {
	for _, tc := range []struct{ typ, origin, near, far string }{
		{"esp32-devkitc-v4", "BB1.i20", "", "j"},       // rows in a and i
		{"esp32-devkitc-v4", "BB1.j20", "a", ""},       // rows in b and j
		{"keyestudio-esp32-core", "BB1.i20", "a", "j"}, // rows in b and i
	} {
		w := newWorld(t).board("BB1", "830", 0, 0).part("U1", tc.typ).part("D1", "led").
			wire("U1.3V3", "D1.A").wire("U1.GPIO23", "D1.K").leads("D1", "BB1.a1", "BB1.a2")
		pv := w.l().Preview(w.placement("U1", tc.origin, 0))
		if !pv.OK {
			t.Fatalf("%s at %s: %s", tc.typ, tc.origin, pv.Error)
		}
		near, far := 0, 0
		for i, p := range pv.Pins {
			if p.Reachable && i < 19 {
				near++
			} else if p.Reachable {
				far++
			}
		}
		want := func(s string) int {
			if s == "" {
				return 0
			}
			return 19
		}
		if near != want(tc.near) || far != want(tc.far) {
			t.Errorf("%s at %s: %d and %d reachable pins", tc.typ, tc.origin, near, far)
		}
		w.seat("U1", tc.origin, 0)
		if tc.far != "" && !w.l().free(w.hole("BB1.j25")) || tc.near != "" && !w.l().free(w.hole("BB1.a25")) {
			t.Errorf("%s at %s: the outer hole is not free", tc.typ, tc.origin)
		}
		blocked := strings.Count(w.kinds(), CheckUnreachable)
		if wantBlocked := (38 - want(tc.near) - want(tc.far)) / 19; blocked != wantBlocked {
			t.Errorf("%s at %s: %d unreachable pins reported, want %d", tc.typ, tc.origin, blocked, wantBlocked)
		}
	}
}

func TestUprightModule(t *testing.T) {
	w := newWorld(t).board("BB1", "170", 0, 0).part("DS1", "lcd-128x32-i2c").seat("DS1", "BB1.a7", 0)
	l := w.l()
	used := 0
	for at := range l.holes {
		if !l.free(at) {
			used++
		}
	}
	if used != 4 {
		t.Errorf("%d holes used, want its 4 pins", used)
	}
	if edge := w.hole("BB1.a1").Y; l.byID["DS1"].body.cy <= float64(edge)+1 {
		t.Error("the body should stand beyond the board edge")
	}
}

func TestOffBoardAndRails(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).part("M1", "dc-motor-130").part("X1", "mystery").part("PR1", RailType).part("R1", "resistor").
		wire("PR1.P1", "R1.1").aside("M1", 70, 3).aside("X1", 70, 12)
	if w.l().byID["X1"].toScale {
		t.Error("a part without a footprint must be marked as not to scale")
	}
	if err := w.l().CheckEnd(model.CableEnd{Instance: "M1", Pin: w.types["dc-motor-130"].Pins[0].ID}, 0); err != nil {
		t.Errorf("cable to the motor: %v", err)
	}
	w.put(model.Placement{Instance: "PR1", Mode: model.PlaceRail, Board: "BB1", Side: "top"})
	d := w.l().connect(true)
	if d.find("p:PR1.P3") != d.find("s:BB1:top+") || d.find("p:PR1.N1") != d.find("s:BB1:top-") || d.find("p:PR1.P1") == d.find("p:PR1.N1") {
		t.Error("rail pins are not on their rails")
	}
	if !w.l().free(w.hole("BB1.top+3")) {
		t.Error("the rail part must not occupy holes")
	}
	if err := New(w.s, w.types).CheckPlacement(model.Placement{Instance: "PR1", Mode: model.PlaceRail, Board: "BB1", Side: "left"}); err == nil {
		t.Error("bad side accepted")
	}
}

func TestChecks(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).part("D1", "led").part("R1", "resistor").part("R2", "resistor").wire("D1.K", "R1.1").wire("R1.2", "R2.1")
	if k := w.kinds(); strings.Count(k, CheckUnplaced) != 3 {
		t.Fatalf("checks: %s", k)
	}
	// D1.K and R1.1 share strip a-e12, R1.2 and R2.1 do not touch
	w.leads("D1", "BB1.a11", "BB1.a12").leads("R1", "BB1.d12", "BB1.d18").leads("R2", "BB1.a25", "BB1.a30")
	cs := w.l().Checks()
	if len(cs) != 1 || cs[0].Kind != CheckMissing || strings.Join(cs[0].Pins, " ") != "R1.2 R2.1" {
		t.Fatalf("checks: %+v", cs)
	}
	w.cable("BB1.a18", "BB1.b25")
	if k := w.kinds(); k != "" {
		t.Fatalf("complete circuit reports %s", k)
	}
	// moving R2 away leaves the cable in the wrong strip
	w.s.Placements = w.s.Placements[:2]
	w.leads("R2", "BB1.a35", "BB1.a40")
	if k := w.kinds(); k != CheckMissing {
		t.Fatalf("after the move: %s", k)
	}
	// now short both nets in one strip
	w.s.Placements = w.s.Placements[:2]
	w.leads("R2", "BB1.b12", "BB1.b20")
	var short *Check
	for _, c := range w.l().Checks() {
		if c.Kind == CheckShort && len(c.Nets) == 2 {
			short = &c
		}
	}
	if short == nil || !strings.Contains(short.Message, "BB1 a-e12") {
		t.Fatalf("short not reported: %+v", w.l().Checks())
	}
}
