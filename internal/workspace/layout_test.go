package workspace

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"circuitwb/internal/breadboard"
	"circuitwb/internal/model"
)

func ends(a, b string) Op {
	x, _ := ParseEndpoint(a)
	y, _ := ParseEndpoint(b)
	return Op{Op: OpAddCable, A: &x, B: &y}
}

func seatAt(id, at string) Op { return Op{Op: OpPlacePart, ID: id, At: at} }
func boardOp(kind string, x, y float64) Op {
	return Op{Op: OpAddBoard, Kind: kind, X: &x, Y: &y}
}
func comp(typ string) Op { return Op{Op: OpAddComponent, Type: typ} }

func view(t *testing.T, s *Service, id string) *breadboard.View {
	t.Helper()
	v, err := s.Breadboard(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func cableNo(t *testing.T, v *breadboard.View, n int) breadboard.CableView {
	t.Helper()
	for _, c := range v.Cables {
		if c.Number == n {
			return c
		}
	}
	t.Fatalf("no cable %d", n)
	return breadboard.CableView{}
}

// refuse checks that a batch fails with a message and changes nothing.
func refuse(t *testing.T, s *Service, id, msg string, ops ...Op) {
	t.Helper()
	before, _ := s.Get(context.Background(), id)
	_, err := s.Apply(context.Background(), id, human, nil, ops)
	var e *Error
	if !errors.As(err, &e) || !strings.Contains(e.Message, msg) {
		t.Fatalf("got %v, want %q", err, msg)
	}
	after, _ := s.Get(context.Background(), id)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("a rejected batch changed the workspace")
	}
}

func TestLayoutBatchAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "l.db")
	s, rec := open(t, path)
	ws, _ := s.Create(context.Background(), "L", "")
	mustApply(t, s, ws.ID, human, comp("resistor"), comp("dc-motor-130"), Connect("R1.2", "M1.+"))
	n := len(rec.ops)
	refuse(t, s, ws.ID, "is not over a hole", boardOp("830", 0, 0), Op{Op: OpPlacePart, ID: "R1", X: f(-5), Y: f(3)})

	r := mustApply(t, s, ws.ID, agent, boardOp("830", 0, 0),
		Op{Op: OpPlacePart, ID: "R1", At: "BB1.a5", At2: "BB1.a10"},
		Op{Op: OpPlacePart, ID: "M1", Mode: model.PlaceOffBoard},
		ends("BB1.b10", "M1.+"))
	if r.Revision != 2 || len(rec.ops) != n+1 || rec.ops[n].Actor != agent || len(rec.ops[n].Changes) != 4 {
		t.Fatalf("revision %d, %d broadcasts", r.Revision, len(rec.ops)-n)
	}
	if !strings.Contains(rec.ops[n].Summary(), "BB1") {
		t.Errorf("summary: %s", rec.ops[n].Summary())
	}
	id := view(t, s, ws.ID).Cables[0].ID
	mustApply(t, s, ws.ID, human, Op{Op: OpUpdateCable, ID: id, Measured: &[]float64{220}},
		Op{Op: OpUpdateCutSettings, TipMM: f(8), SlackMM: f(4)})
	mustApply(t, s, ws.ID, human, Op{Op: OpUpdateCable, ID: id, Cut: Ptr(true)})

	a := view(t, s, ws.ID)
	s2, _ := open(t, path)
	b := view(t, s2, ws.ID)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("after restart:\n%+v\n%+v", a, b)
	}
	if len(b.Checks) != 0 || !b.Cables[0].Cut || b.Cutting.TipMM != 8 || b.Cutting.NextCable != 2 {
		t.Fatalf("layout: %+v", b)
	}
}

func TestBoardRules(t *testing.T) {
	s, _, id := setup(t)
	refuse(t, s, id, "unknown board kind", Op{Op: OpAddBoard, Kind: "999"})
	refuse(t, s, id, "whole number", boardOp("830", 0.5, 0))
	refuse(t, s, id, "whole number", boardOp("830", 1e6, 0))
	mustApply(t, s, id, human, boardOp("830", 0, 0))
	refuse(t, s, id, "would overlap", boardOp("170", 5, 5))
	refuse(t, s, id, "has no rails", Op{Op: OpAddBoard, Kind: "170"}, Op{Op: OpUpdateBoard, ID: "BB2", SplitRails: Ptr(true)})
	r := mustApply(t, s, id, human, Op{Op: OpAddBoard, Kind: "170", Ref: "mini"}, Op{Op: OpUpdateBoard, ID: "mini", X: f(3), Y: f(40)})
	if r.Refs["mini"] != "BB2" || view(t, s, id).Boards[1].Y != 40 {
		t.Fatalf("refs %v, boards %+v", r.Refs, view(t, s, id).Boards)
	}
	// removed and added again in one batch
	mustApply(t, s, id, human, Op{Op: OpRemoveBoard, ID: "BB2"}, Op{Op: OpAddBoard, Kind: "400"})
	if b := view(t, s, id).Boards; len(b) != 2 || b[1].ID != "BB2" || b[1].Kind != "400" {
		t.Fatalf("boards %+v", b)
	}
}

func TestMoveBoardWithContents(t *testing.T) {
	s, _, id := setup(t)
	mustApply(t, s, id, human, comp("resistor"), comp("ic-74hc595"), boardOp("830", 0, 0), boardOp("830", 0, 21),
		Op{Op: OpPlacePart, ID: "R1", At: "BB1.a5", At2: "BB1.a10"},
		ends("BB1.c5", "BB1.c15"), ends("BB1.d20", "BB2.d20"))
	in := cableNo(t, view(t, s, id), 1)
	mustApply(t, s, id, human, Op{Op: OpUpdateCable, ID: in.ID, Bends: &[]model.Point{{X: 5, Y: 11.5}, {X: 15, Y: 11.5}}, Measured: &[]float64{0, 30}})
	out := cableNo(t, view(t, s, id), 2)
	r := mustApply(t, s, id, human, Op{Op: OpUpdateCable, ID: out.ID, Bends: &[]model.Point{}, Measured: &[]float64{99}})
	if len(r.Notices) != 0 {
		t.Fatal(r.Notices)
	}
	r = mustApply(t, s, id, human, Op{Op: OpUpdateBoard, ID: "BB1", X: f(2), Y: f(-10)})
	v := view(t, s, id)
	if p := v.Parts[0]; p.Pins[0].Hole != "BB1.a5" || p.Pins[1].Hole != "BB1.a10" {
		t.Fatalf("part left behind: %+v", p.Pins)
	}
	c := cableNo(t, v, 1)
	if c.From != "BB1.c5" || c.Bends[0] != (model.Point{X: 7, Y: 1.5}) || !c.Segments[1].Measured {
		t.Fatalf("cable inside the board: %+v", c)
	}
	c = cableNo(t, v, 2)
	if c.From != "BB1.d20" || c.To != "BB2.d20" || c.Segments[0].Measured || len(r.Notices) != 1 || !strings.Contains(r.Notices[0], "Cable 2") {
		t.Fatalf("stretched cable: %+v, notices %v", c, r.Notices)
	}
	// a cut cable moves along but cannot be stretched
	mustApply(t, s, id, human, Op{Op: OpUpdateCable, ID: in.ID, Cut: Ptr(true)})
	mustApply(t, s, id, human, Op{Op: OpUpdateBoard, ID: "BB1", X: f(0), Y: f(-10)})
	if c := cableNo(t, view(t, s, id), 1); c.Points[0].X != 5 || c.From != "BB1.c5" {
		t.Fatalf("cut route did not follow: %+v", c)
	}
	mustApply(t, s, id, human, Op{Op: OpUpdateCable, ID: out.ID, Cut: Ptr(true)})
	refuse(t, s, id, "marked as cut", Op{Op: OpUpdateBoard, ID: "BB1", X: f(1), Y: f(-10)})
}

func TestMoveBoardSharedPart(t *testing.T) {
	s, _, id := setup(t)
	mustApply(t, s, id, human, comp("esp32-devkitc-v4"), boardOp("830", 0, 0), boardOp("830", 0, 21),
		Op{Op: OpPlacePart, ID: "U1", X: f(10), Y: f(15)})
	refuse(t, s, id, "also sits on another board", Op{Op: OpUpdateBoard, ID: "BB2", X: f(0), Y: f(30)})
}

func TestCascades(t *testing.T) {
	s, _, id := setup(t)
	mustApply(t, s, id, human, comp("led"), comp("dc-motor-130"), comp("dc-motor-130"), boardOp("830", 0, 0), boardOp("170", 0, 30),
		Op{Op: OpPlacePart, ID: "D1", At: "BB1.a5"}, Op{Op: OpPlacePart, ID: "M1", Mode: "off-board"}, Op{Op: OpPlacePart, ID: "M2", Mode: "off-board"},
		ends("BB1.b5", "M1.+"), ends("BB1.b6", "M2.+"), ends("BB2.a1", "M2.-"), ends("BB2.a3", "BB2.a9"))
	if len(view(t, s, id).Checks) == 0 {
		t.Log("no checks") // the parts have no nets
	}
	mustApply(t, s, id, human, Op{Op: OpRemoveComponent, ID: "M1"})
	v := view(t, s, id)
	if len(v.Cables) != 3 || len(v.Parts) != 2 {
		t.Fatalf("after deleting the motor: %d cables, %d parts", len(v.Cables), len(v.Parts))
	}
	r := mustApply(t, s, id, human, Op{Op: OpRemoveBoard, ID: "BB1"})
	v = view(t, s, id)
	snap, _ := s.Get(context.Background(), id)
	if r.Revision != 3 || len(v.Boards) != 1 || len(v.Cables) != 2 || len(v.Parts) != 1 || len(v.Unplaced) != 1 || len(snap.Instances) != 2 {
		t.Fatalf("after removing the board: %+v", v)
	}
	if cableNo(t, v, 4).From != "BB2.a1" && cableNo(t, v, 4).From != "BB2.a3" {
		t.Fatal("numbers changed")
	}
	mustApply(t, s, id, human, Op{Op: OpUnplacePart, ID: "M2"})
	if v = view(t, s, id); len(v.Cables) != 1 || v.Cables[0].Number != 4 {
		t.Fatalf("after unplacing: %+v", v.Cables)
	}
	mustApply(t, s, id, human, Op{Op: OpRemoveCable, ID: v.Cables[0].ID}, ends("BB2.a3", "BB2.a9"))
	if n := view(t, s, id).Cables[0].Number; n != 5 {
		t.Fatalf("number %d was used before", n)
	}
}

func TestCableRules(t *testing.T) {
	s, _, id := setup(t)
	mustApply(t, s, id, human, boardOp("830", 0, 0), ends("BB1.e12", "BB1.a30"))
	refuse(t, s, id, "BB1.e12", ends("BB1.e12", "BB1.c1"))
	refuse(t, s, id, "two different ends", ends("BB1.c1", "BB1.c1"))
	refuse(t, s, id, "z9", ends("BB1.z9", "BB1.c1"))
	c := view(t, s, id).Cables[0]
	up := func(op Op) Op { op.Op, op.ID = OpUpdateCable, c.ID; return op }
	refuse(t, s, id, "changes nothing", up(Op{}))
	refuse(t, s, id, "at most 5000", up(Op{Measured: &[]float64{5001}}))
	refuse(t, s, id, "at most 5000", up(Op{Measured: &[]float64{-1}}))
	refuse(t, s, id, "segments", up(Op{Measured: &[]float64{1, 2, 3, 4, 5, 6, 7, 8, 9}}))
	refuse(t, s, id, "not found", Op{Op: OpRemoveCable, ID: "nope"})
	refuse(t, s, id, "between 0 and 50", Op{Op: OpUpdateCutSettings, SlackMM: f(-1)})
	refuse(t, s, id, "between 0 and 50", Op{Op: OpUpdateCutSettings, TipMM: f(51)})

	// typing a distance changes the length by the difference and fixes the bends
	before := c
	mm := make([]float64, len(c.Segments))
	mm[0] = before.Segments[0].MM + 160
	mustApply(t, s, id, human, up(Op{Measured: &mm}))
	c = view(t, s, id).Cables[0]
	if c.LengthMM != before.LengthMM+160 || !c.Fixed || !reflect.DeepEqual(c.Points, before.Points) {
		t.Fatalf("typed distance: %d from %d, fixed %v", c.LengthMM, before.LengthMM, c.Fixed)
	}
	mm[0] = 0
	mustApply(t, s, id, human, up(Op{Measured: &mm}))
	if got := view(t, s, id).Cables[0].LengthMM; got != before.LengthMM {
		t.Fatalf("cleared: %d", got)
	}
	// a cut cable is frozen
	mustApply(t, s, id, human, up(Op{Cut: Ptr(true)}))
	b, _ := ParseEndpoint("BB1.a31")
	refuse(t, s, id, "marked as cut", up(Op{B: &b}))
	refuse(t, s, id, "marked as cut", up(Op{Bends: &[]model.Point{}}))
	mustApply(t, s, id, human, Op{Op: OpUpdateCutSettings, SlackMM: f(30)}, up(Op{Color: Ptr("#ef4444")}))
	if got := view(t, s, id).Cables[0]; got.LengthMM != before.LengthMM || got.Color != "#ef4444" {
		t.Fatalf("cut cable changed: %+v", got)
	}
	mustApply(t, s, id, human, up(Op{Cut: Ptr(false), B: &b}))
	if got := view(t, s, id).Cables[0]; got.To != "BB1.a31" || got.Cut {
		t.Fatalf("after clearing the mark: %+v", got)
	}
}

func TestStaleLayoutWrite(t *testing.T) {
	s, _, id := setup(t)
	mustApply(t, s, id, human, boardOp("830", 0, 0), ends("BB1.a1", "BB1.a5"), ends("BB1.b1", "BB1.b5"))
	v := view(t, s, id)
	mustApply(t, s, id, agent, Op{Op: OpUpdateCable, ID: v.Cables[0].ID, Color: Ptr("#ef4444")})
	base := v.Revision
	if _, err := s.Apply(context.Background(), id, human, &base, []Op{{Op: OpUpdateCable, ID: v.Cables[1].ID, Label: Ptr("x")}}); err != nil {
		t.Fatalf("other cable: %v", err)
	}
	if _, err := s.Apply(context.Background(), id, human, &base, []Op{{Op: OpUpdateCable, ID: v.Cables[0].ID, Color: Ptr("#111827")}}); err == nil {
		t.Fatal("stale write accepted")
	}
}

func TestAutoWireKeepsUserAndCutCables(t *testing.T) {
	s, _, id := setup(t)
	mustApply(t, s, id, human, comp("resistor"), comp("resistor"), comp("resistor"), comp("resistor"),
		Connect("R1.2", "R2.1"), Connect("R2.2", "R3.1"), Connect("R3.2", "R4.1"),
		boardOp("830", 0, 0), Op{Op: OpPlacePart, ID: "R1", At: "BB1.a1", At2: "BB1.a5"}, Op{Op: OpPlacePart, ID: "R2", At: "BB1.a10", At2: "BB1.a14"},
		Op{Op: OpPlacePart, ID: "R3", At: "BB1.a20", At2: "BB1.a24"}, Op{Op: OpPlacePart, ID: "R4", At: "BB1.a30", At2: "BB1.a34"})
	r := mustApply(t, s, id, agent, Op{Op: OpAutoWire})
	v := view(t, s, id)
	if len(v.Cables) != 3 || len(v.Checks) != 0 || len(r.Notices) != 0 {
		t.Fatalf("%d cables, checks %+v, notices %v", len(v.Cables), v.Checks, r.Notices)
	}
	mustApply(t, s, id, human, Op{Op: OpUpdateCable, ID: v.Cables[0].ID, Color: Ptr("#a855f7")}, Op{Op: OpUpdateCable, ID: v.Cables[1].ID, Cut: Ptr(true)})
	mustApply(t, s, id, human, Op{Op: OpPlacePart, ID: "R4", At: "BB1.a40", At2: "BB1.a44"})
	mustApply(t, s, id, human, Op{Op: OpAutoWire})
	w := view(t, s, id)
	if len(w.Cables) != 3 || len(w.Checks) != 0 {
		t.Fatalf("%d cables, checks %+v", len(w.Cables), w.Checks)
	}
	for i := 0; i < 2; i++ {
		if w.Cables[i].ID != v.Cables[i].ID || w.Cables[i].Number != v.Cables[i].Number {
			t.Errorf("cable %d was replaced", i+1)
		}
	}
	if w.Cables[2].Number != 4 {
		t.Errorf("new cable has number %d", w.Cables[2].Number)
	}
}

func TestLayoutLeavesSchematicAlone(t *testing.T) {
	s, _, id := setup(t)
	mustApply(t, s, id, human, comp("led"), comp("resistor"), Connect("D1.K", "R1.1"))
	a, _ := s.Get(context.Background(), id)
	if v := view(t, s, id); len(v.Unplaced) != 2 {
		t.Fatalf("unplaced: %+v", v.Unplaced)
	}
	mustApply(t, s, id, human, boardOp("400", 0, 0), seatAt("D1", "BB1.a5"), seatAt("R1", "BB1.b12"), Op{Op: OpAutoWire})
	b, _ := s.Get(context.Background(), id)
	if !reflect.DeepEqual(a.Instances, b.Instances) || !reflect.DeepEqual(a.Wires, b.Wires) {
		t.Fatal("the schematic changed")
	}
}

func TestPreviewPlacement(t *testing.T) {
	s, _, id := setup(t)
	mustApply(t, s, id, human, comp("arduino-nano"), boardOp("830", 0, 0))
	for _, tc := range []struct {
		y  float64
		ok bool
	}{{5, true}, {2, false}} {
		p, err := s.PreviewPlacement(context.Background(), id, Op{ID: "U1", X: f(10), Y: f(tc.y)})
		if err != nil || p.OK != tc.ok || len(p.Pins) != 30 {
			t.Errorf("y=%g: %+v, %v", tc.y, p, err)
		}
	}
	if snap, _ := s.Get(context.Background(), id); len(snap.Placements) != 0 || snap.Revision != 1 {
		t.Error("a preview changed the workspace")
	}
}

func TestPreviewNewPart(t *testing.T) {
	s, _, id := setup(t)
	mustApply(t, s, id, human, boardOp("830", 0, 0))
	p, err := s.PreviewPlacement(context.Background(), id, Op{Type: "led", At: "BB1.a5"})
	if err != nil || !p.OK || len(p.Pins) != 2 {
		t.Fatalf("%+v, %v", p, err)
	}
	if _, err := s.PreviewPlacement(context.Background(), id, Op{Type: "nope", At: "BB1.a5"}); err == nil {
		t.Error("unknown type accepted")
	}
	if snap, _ := s.Get(context.Background(), id); len(snap.Instances) != 0 || snap.Revision != 1 {
		t.Error("a preview added the part")
	}
	refuse(t, s, id, "is not over a hole", Op{Op: OpAddComponent, Type: "led", Ref: "new"}, Op{Op: OpPlacePart, ID: "new", X: f(63), Y: f(15)})
}
