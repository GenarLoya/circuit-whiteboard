package workspace

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"circuitwb/internal/breadboard"
	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

// Limits of the breadboard layout. They bound the area the router searches.
const (
	maxBoards = 8
	maxCables = 300
	maxPitch  = 200 // about half a meter from the origin
	maxTipMM  = 50
	maxSegMM  = 5000
)

type viewEntry struct {
	rev   int64
	types []*library.ComponentType
	view  *breadboard.View
}

// Breadboard returns the derived breadboard layout, cached per revision.
// Callers must not modify it.
func (s *Service) Breadboard(ctx context.Context, id string) (*breadboard.View, error) {
	snap, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	// a custom type can change without a new revision
	types := make([]*library.ComponentType, len(snap.Instances))
	for i := range snap.Instances {
		types[i], _ = s.types.Get(snap.Instances[i].TypeID)
	}
	s.mu.Lock()
	e := s.views[id]
	s.mu.Unlock()
	if e != nil && e.rev == snap.Revision && sameTypes(e.types, types) {
		return e.view, nil
	}
	v := breadboard.Derive(snap, s.types)
	s.mu.Lock()
	if _, live := s.cache[id]; live {
		s.views[id] = &viewEntry{snap.Revision, types, v}
	}
	s.mu.Unlock()
	return v, nil
}

func sameTypes(a, b []*library.ComponentType) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// PreviewPlacement evaluates a place_part operation without applying it. With
// op.Type set, it is for a new part of that type instead of an existing one.
func (s *Service) PreviewPlacement(ctx context.Context, id string, op Op) (*breadboard.SeatPreview, error) {
	snap, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	a := &applier{svc: s, orig: snap, work: snap, refs: map[string]string{}, changes: map[string]*model.Change{}}
	if op.Type != "" {
		a.work = snap.Clone()
		if err := a.apply(Op{Op: OpAddComponent, Type: op.Type, Ref: "new"}, 0); err != nil {
			return nil, err
		}
		op.ID = "new"
	}
	pl, err := a.placementOf(op)
	if err != nil {
		return nil, err
	}
	p := a.layout().Preview(pl)
	return &p, nil
}

func (a *applier) layout() *breadboard.Layout { return breadboard.New(a.work, a.svc.types) }

// applyLayout runs a breadboard operation. known is false for other ops.
func (a *applier) applyLayout(op Op) (known bool, err error) {
	switch op.Op {
	case OpAddBoard:
		err = a.moving(func() error { return a.addBoard(op) })
	case OpUpdateBoard:
		err = a.moving(func() error { return a.updateBoard(op) })
	case OpRemoveBoard:
		err = a.moving(func() error { return a.removeBoard(op) })
	case OpPlacePart:
		err = a.moving(func() error { return a.placePart(op) })
	case OpUnplacePart:
		var in *model.Instance
		if in, err = a.resolveInstance(op.ID); err == nil {
			if p, _ := a.work.Placement(in.ID); p == nil {
				err = errf(CodeValidation, "%s is not placed on the breadboard layout", in.Designator)
			} else {
				a.unplace(in.ID)
			}
		}
	case OpAddCable:
		err = a.addCable(op)
	case OpUpdateCable:
		err = a.updateCable(op)
	case OpRemoveCable:
		if c, _ := a.work.Cable(op.ID); c == nil {
			err = errf(CodeNotFound, "cable %q not found", op.ID)
		} else {
			a.dropCable(c.ID)
		}
	case OpAutoWire:
		err = a.autoWire()
	case OpUpdateCutSettings:
		err = a.updateCutting(op)
	default:
		return false, nil
	}
	return true, err
}

// pitch reads a whole number of pitches.
func pitch(name string, v float64) (int, error) {
	if v != math.Trunc(v) || math.Abs(v) > maxPitch {
		return 0, errf(CodeValidation, "%s must be a whole number of hole pitches within ±%d", name, maxPitch)
	}
	return int(v), nil
}

func (a *applier) pitchXY(op Op) (int, int, error) {
	if op.X == nil || op.Y == nil {
		return 0, 0, errf(CodeValidation, "give both x and y")
	}
	x, err := pitch("x", *op.X)
	if err != nil {
		return 0, 0, err
	}
	y, err := pitch("y", *op.Y)
	return x, y, err
}

// ---- boards ----

func (a *applier) addBoard(op Op) error {
	t, ok := breadboard.TemplateFor(op.Kind)
	if !ok {
		return errf(CodeValidation, "unknown board kind %q (want %s)", op.Kind, strings.Join(breadboard.Kinds, ", "))
	}
	if len(a.work.Boards) >= maxBoards {
		return errf(CodeValidation, "a layout holds at most %d boards", maxBoards)
	}
	b := model.Board{ID: a.nextBoardID(), Kind: op.Kind}
	if op.SplitRails != nil {
		b.SplitRails = *op.SplitRails && t.Rails
	}
	auto := op.X == nil && op.Y == nil
	if !auto {
		x, y, err := a.pitchXY(op)
		if err != nil {
			return err
		}
		b.X, b.Y = x, y
	}
	a.work.Boards = append(a.work.Boards, b)
	a.record(model.ChangeAdd, model.EntityBoard, b.ID)
	if op.Ref != "" {
		a.refs[op.Ref] = b.ID
	}
	nb := &a.work.Boards[len(a.work.Boards)-1]
	if auto {
		// below the other boards, further down if a part lies there
		for _, o := range a.work.Boards[:len(a.work.Boards)-1] {
			ot, _ := breadboard.TemplateFor(o.Kind)
			nb.Y = max(nb.Y, o.Y+ot.Height+5)
		}
		for a.layout().CheckBoards() != nil && nb.Y < maxPitch {
			nb.Y++
		}
	}
	return validation(a.layout().CheckBoards())
}

func (a *applier) nextBoardID() string {
	n := 0
	for _, b := range a.work.Boards {
		if v, err := strconv.Atoi(strings.TrimPrefix(b.ID, "BB")); err == nil {
			n = max(n, v)
		}
	}
	for {
		n++
		id := fmt.Sprintf("BB%d", n)
		if a.work.InstanceByDesignator(id) == nil {
			return id
		}
	}
}

func (a *applier) resolveBoard(ref string) (*model.Board, error) {
	if id, ok := a.refs[ref]; ok {
		ref = id
	}
	for i := range a.work.Boards {
		if strings.EqualFold(a.work.Boards[i].ID, ref) {
			return &a.work.Boards[i], nil
		}
	}
	return nil, errf(CodeNotFound, "board %q not found", ref)
}

func (a *applier) updateBoard(op Op) error {
	b, err := a.resolveBoard(op.ID)
	if err != nil {
		return err
	}
	var fields []string
	if op.SplitRails != nil {
		if t, _ := breadboard.TemplateFor(b.Kind); *op.SplitRails && !t.Rails {
			return errf(CodeValidation, "board %s has no rails", b.ID)
		}
		b.SplitRails = *op.SplitRails
		fields = append(fields, "splitRails")
	}
	if op.X != nil || op.Y != nil {
		x, y, err := a.pitchXY(op)
		if err != nil {
			return err
		}
		l := a.layout()
		whole, shared := l.PartsOn(b.ID)
		if len(shared) > 0 {
			return errf(CodeValidation, "board %s cannot move: %s also sits on another board", b.ID, l.Designator(shared[0]))
		}
		dx, dy := x-b.X, y-b.Y
		// cable ends move with the board, found before anything changes
		for i := range a.work.Cables {
			c := &a.work.Cables[i]
			ea, eb := l.EndOnBoard(c.A, b.ID), l.EndOnBoard(c.B, b.ID)
			if ea {
				c.A.X, c.A.Y = c.A.X+dx, c.A.Y+dy
			}
			if eb {
				c.B.X, c.B.Y = c.B.X+dx, c.B.Y+dy
			}
			if ea || eb {
				a.record(model.ChangeUpdate, model.EntityCable, c.ID, "ends")
			}
		}
		for _, id := range whole {
			p, _ := a.work.Placement(id)
			if p.Mode == model.PlaceRail {
				continue
			}
			p.X, p.Y, p.X2, p.Y2 = p.X+dx, p.Y+dy, p.X2+dx, p.Y2+dy
			a.record(model.ChangeUpdate, model.EntityPlacement, id, "position")
		}
		b.X, b.Y = x, y
		fields = append(fields, "position")
	}
	if len(fields) == 0 {
		return errf(CodeBadRequest, "update_board changes nothing (give x and y, or splitRails)")
	}
	a.record(model.ChangeUpdate, model.EntityBoard, b.ID, fields...)
	return validation(a.layout().CheckBoards())
}

func (a *applier) removeBoard(op Op) error {
	b, err := a.resolveBoard(op.ID)
	if err != nil {
		return err
	}
	l := a.layout()
	whole, shared := l.PartsOn(b.ID)
	var cables []string
	for _, c := range a.work.Cables {
		if l.EndOnBoard(c.A, b.ID) || l.EndOnBoard(c.B, b.ID) {
			cables = append(cables, c.ID)
		}
	}
	for _, id := range cables {
		a.dropCable(id)
	}
	for _, id := range append(whole, shared...) {
		a.unplace(id)
	}
	id := b.ID
	a.record(model.ChangeDelete, model.EntityBoard, id)
	if c, ok := a.changes[key(model.EntityBoard, id)]; ok {
		cp := *b
		c.Board = &cp
	}
	_, i := a.work.Board(id)
	a.work.Boards = append(a.work.Boards[:i], a.work.Boards[i+1:]...)
	return nil
}

// ---- parts ----

// placementOf turns a place_part operation into a placement.
func (a *applier) placementOf(op Op) (model.Placement, error) {
	in, err := a.resolveInstance(op.ID)
	if err != nil {
		return model.Placement{}, err
	}
	pl := model.Placement{Instance: in.ID, Mode: op.Mode}
	t := a.typeOf(in)
	if t == nil {
		return pl, errf(CodeUnknownType, "component type %q is no longer in the library", in.TypeID)
	}
	if pl.Mode == "" {
		pl.Mode = model.PlaceSeated
		if t.ID == breadboard.RailType {
			pl.Mode = model.PlaceRail
		}
	}
	if op.Rotation != nil {
		if pl.Rotation, err = normRotation(*op.Rotation); err != nil {
			return pl, err
		}
	}
	hole := func(ref string) (breadboard.Pt, error) {
		board, name, ok := strings.Cut(ref, ".")
		if !ok {
			return breadboard.Pt{}, errf(CodeValidation, "hole %q must look like BB1.a12", ref)
		}
		b, err := a.resolveBoard(board)
		if err != nil {
			return breadboard.Pt{}, err
		}
		p, err := a.layout().FindHole(b.ID, name)
		return p, validation(err)
	}
	switch pl.Mode {
	case model.PlaceRail:
		board, side, _ := strings.Cut(op.At, ".")
		b, err := a.resolveBoard(board)
		if err != nil {
			return pl, err
		}
		pl.Board, pl.Side, pl.Rotation = b.ID, strings.ToLower(side), 0
		return pl, nil
	case model.PlaceOffBoard:
		if op.X == nil && op.Y == nil {
			return a.layout().FreeSpot(pl), nil
		}
		pl.X, pl.Y, err = a.pitchXY(op)
		return pl, err
	case model.PlaceSeated:
	default:
		return pl, errf(CodeValidation, "unknown mode %q (want seated, off-board or rail)", pl.Mode)
	}
	if op.At != "" {
		p, err := hole(op.At)
		if err != nil {
			return pl, err
		}
		o := breadboard.SeatOrigin(t, p, pl.Rotation)
		pl.X, pl.Y = o.X, o.Y
	} else if pl.X, pl.Y, err = a.pitchXY(op); err != nil {
		return pl, err
	}
	if t.Footprint != nil && t.Footprint.Leads != nil {
		switch {
		case op.At2 != "":
			p, err := hole(op.At2)
			if err != nil {
				return pl, err
			}
			pl.X2, pl.Y2 = p.X, p.Y
		case op.X2 != nil && op.Y2 != nil:
			if pl.X2, err = pitch("x2", *op.X2); err != nil {
				return pl, err
			}
			if pl.Y2, err = pitch("y2", *op.Y2); err != nil {
				return pl, err
			}
		default:
			p := breadboard.SecondLead(t, breadboard.Pt{X: pl.X, Y: pl.Y}, pl.Rotation)
			pl.X2, pl.Y2 = p.X, p.Y
		}
		pl.Rotation = 0
	}
	return pl, nil
}

func (a *applier) placePart(op Op) error {
	pl, err := a.placementOf(op)
	if err != nil {
		return err
	}
	if err := a.layout().CheckPlacement(pl); err != nil {
		return validation(err)
	}
	cur, _ := a.work.Placement(pl.Instance)
	if cur == nil {
		a.work.Placements = append(a.work.Placements, pl)
		a.record(model.ChangeAdd, model.EntityPlacement, pl.Instance)
		return nil
	}
	if cur.Mode == model.PlaceOffBoard && pl.Mode != model.PlaceOffBoard {
		a.dropCablesOf(pl.Instance) // its pins are no longer cable ends
	}
	cur, _ = a.work.Placement(pl.Instance)
	pl.LastRev = cur.LastRev
	*cur = pl
	a.record(model.ChangeUpdate, model.EntityPlacement, pl.Instance, "position")
	return nil
}

// unplace takes a part off the layout, with the cables on its own pins.
func (a *applier) unplace(instance string) {
	p, i := a.work.Placement(instance)
	if p == nil {
		return
	}
	a.dropCablesOf(instance)
	a.record(model.ChangeDelete, model.EntityPlacement, instance)
	if c, ok := a.changes[key(model.EntityPlacement, instance)]; ok {
		cp := *p
		c.Placement = &cp
	}
	a.work.Placements = append(a.work.Placements[:i], a.work.Placements[i+1:]...)
}

// ---- cables ----

func (a *applier) dropCablesOf(instance string) {
	var ids []string
	for _, c := range a.work.Cables {
		if c.A.Instance == instance || c.B.Instance == instance {
			ids = append(ids, c.ID)
		}
	}
	for _, id := range ids {
		a.dropCable(id)
	}
}

func (a *applier) dropCable(id string) {
	c, i := a.work.Cable(id)
	a.record(model.ChangeDelete, model.EntityCable, id)
	if ch, ok := a.changes[key(model.EntityCable, id)]; ok {
		cp := c.Clone()
		ch.Cable = &cp
	}
	a.work.Cables = append(a.work.Cables[:i], a.work.Cables[i+1:]...)
}

// cableEnd resolves "BB1.a12" or "M1.1".
func (a *applier) cableEnd(e *EndpointRef, which string) (model.CableEnd, error) {
	if e == nil {
		return model.CableEnd{}, errf(CodeInvalidEndpoint, "a cable needs end %q", which)
	}
	if b, err := a.resolveBoard(e.Instance); err == nil {
		p, err := a.layout().FindHole(b.ID, e.Pin)
		if err != nil {
			return model.CableEnd{}, errf(CodeInvalidEndpoint, "%s", err)
		}
		return model.CableEnd{X: p.X, Y: p.Y}, nil
	}
	ep, err := a.resolveEndpoint(e, which)
	return model.CableEnd{Instance: ep.Instance, Pin: ep.Pin}, err
}

func checkBends(ps []model.Point) error {
	if len(ps) > 50 {
		return errf(CodeValidation, "at most 50 bends per cable")
	}
	for _, p := range ps {
		if math.IsNaN(p.X) || math.IsNaN(p.Y) || math.Abs(p.X) > maxPitch || math.Abs(p.Y) > maxPitch {
			return errf(CodeValidation, "bends must be within ±%d hole pitches", maxPitch)
		}
	}
	return nil
}

func (a *applier) addCable(op Op) error {
	if len(a.work.Cables) >= maxCables {
		return errf(CodeValidation, "a layout holds at most %d cables", maxCables)
	}
	c := model.Cable{ID: shortID("k"), Origin: model.CableUser}
	var err error
	if c.A, err = a.cableEnd(op.A, "a"); err != nil {
		return err
	}
	if c.B, err = a.cableEnd(op.B, "b"); err != nil {
		return err
	}
	if c.A == c.B {
		return errf(CodeValidation, "a cable needs two different ends")
	}
	l := a.layout()
	for _, e := range []model.CableEnd{c.A, c.B} {
		if err := l.CheckEnd(e, 0); err != nil {
			return errf(CodeInvalidEndpoint, "%s", err)
		}
	}
	if op.Bends != nil {
		if err := checkBends(*op.Bends); err != nil {
			return err
		}
		c.Fixed, c.Bends = true, *op.Bends
	}
	if op.Color != nil {
		if err := validColor(*op.Color); err != nil {
			return err
		}
		c.Color = *op.Color
	} else {
		colors := l.NetColors()
		if c.Color = colors[l.EndNet(c.A)]; c.Color == "" {
			c.Color = colors[l.EndNet(c.B)]
		}
	}
	if op.Label != nil {
		c.Label = strings.TrimSpace(*op.Label)
	}
	a.insertCable(c)
	return nil
}

func (a *applier) insertCable(c model.Cable) {
	c.Number = a.work.Cutting.NextCable
	a.work.Cutting.NextCable++
	a.work.Cables = append(a.work.Cables, c)
	a.record(model.ChangeAdd, model.EntityCable, c.ID)
}

// viewOf derives the route and length of one cable as things stand.
func (a *applier) viewOf(id string) *breadboard.CableView {
	for _, v := range a.layout().CableViews() {
		if v.ID == id {
			return &v
		}
	}
	return nil
}

func (a *applier) updateCable(op Op) error {
	c, _ := a.work.Cable(op.ID)
	if c == nil {
		return errf(CodeNotFound, "cable %q not found", op.ID)
	}
	var fields []string
	if op.Cut != nil && !*op.Cut {
		c.Cut, c.CutMM, c.CutRoute = false, 0, nil
		fields = append(fields, "cut")
	}
	route := op.A != nil || op.B != nil || op.Bends != nil || op.Auto != nil || op.Measured != nil
	if c.Cut && route {
		return errf(CodeValidation, "cable %d is marked as cut; clear the mark to change its ends, bends or distances", c.Number)
	}
	edited := false
	if route {
		before, _ := a.layout().CablePoints(c)
		typed := c.Measured
		if op.A != nil || op.B != nil {
			var err error
			if op.A != nil {
				if c.A, err = a.cableEnd(op.A, "a"); err != nil {
					return err
				}
			}
			if op.B != nil {
				if c.B, err = a.cableEnd(op.B, "b"); err != nil {
					return err
				}
			}
			if c.A == c.B {
				return errf(CodeValidation, "a cable needs two different ends")
			}
			l := a.layout()
			for _, e := range []model.CableEnd{c.A, c.B} {
				if err := l.CheckEnd(e, c.Number); err != nil {
					return errf(CodeInvalidEndpoint, "%s", err)
				}
			}
			fields = append(fields, "ends")
		}
		if op.Bends != nil {
			if err := checkBends(*op.Bends); err != nil {
				return err
			}
			c.Fixed, c.Bends = true, append([]model.Point(nil), *op.Bends...)
			fields = append(fields, "bends")
		} else if op.Auto != nil && *op.Auto {
			c.Fixed, c.Bends = false, nil
			fields = append(fields, "bends")
		}
		c.Measured = nil
		if op.Measured != nil {
			if err := a.setMeasured(c, *op.Measured); err != nil {
				return err
			}
			fields = append(fields, "measured")
		} else if len(typed) > 0 {
			after, _ := a.layout().CablePoints(c)
			a.keepMeasured(c, typed, before, after, sameSegment)
		}
		edited = true
	}
	if op.Color != nil {
		if err := validColor(*op.Color); err != nil {
			return err
		}
		c.Color = *op.Color
		fields, edited = append(fields, "color"), true
	}
	if op.Label != nil {
		c.Label = strings.TrimSpace(*op.Label)
		fields, edited = append(fields, "label"), true
	}
	if op.Cut != nil && *op.Cut && !c.Cut {
		v := a.viewOf(c.ID)
		if v == nil || len(v.Points) < 2 {
			return errf(CodeValidation, "cable %d has no route to cut", c.Number)
		}
		c.CutMM, c.CutRoute, c.Cut = v.LengthMM, v.Points, true
		fields = append(fields, "cut")
	}
	if len(fields) == 0 {
		return errf(CodeBadRequest, "update_cable changes nothing (give a, b, bends, auto, measured, color, label or cut)")
	}
	if edited {
		c.Origin = model.CableUser
	}
	a.record(model.ChangeUpdate, model.EntityCable, c.ID, fields...)
	return nil
}

// setMeasured stores typed distances and fixes the bends they belong to.
func (a *applier) setMeasured(c *model.Cable, mm []float64) error {
	any := false
	for _, v := range mm {
		if math.IsNaN(v) || v < 0 || v > maxSegMM {
			return errf(CodeValidation, "a measured distance must be more than 0 and at most %d mm (0 clears it)", maxSegMM)
		}
		any = any || v > 0
	}
	v := a.viewOf(c.ID)
	if v == nil || len(mm) > len(v.Segments) {
		return errf(CodeValidation, "cable %d has %d segments, got %d distances", c.Number, len(v.Segments), len(mm))
	}
	if !any {
		return nil
	}
	if !c.Fixed {
		c.Fixed, c.Bends = true, append([]model.Point(nil), v.Points[1:len(v.Points)-1]...)
	}
	c.Measured = append(append([]float64(nil), mm...), make([]float64, len(v.Segments)-len(mm))...)
	return nil
}

type segment [2]model.Point

func sameSegment(a, b segment) bool { return a == b }
func sameShape(a, b segment) bool {
	return a[1].X-a[0].X == b[1].X-b[0].X && a[1].Y-a[0].Y == b[1].Y-b[0].Y
}

// keepMeasured carries typed distances over to the segments that did not
// change and tells about the ones it drops.
func (a *applier) keepMeasured(c *model.Cable, typed []float64, before, after []model.Point, same func(a, b segment) bool) {
	c.Measured = make([]float64, max(len(after)-1, 0))
	kept, lost, from := false, 0, 0
	for i, mm := range typed {
		if mm == 0 || i+1 >= len(before) {
			continue
		}
		found := false
		for j := from; j+1 < len(after); j++ {
			if same(segment{before[i], before[i+1]}, segment{after[j], after[j+1]}) {
				c.Measured[j], from, found, kept = mm, j+1, true, true
				break
			}
		}
		if !found {
			lost++
		}
	}
	if !kept {
		c.Measured = nil
	}
	if lost > 0 {
		a.notices = append(a.notices, fmt.Sprintf("Cable %d changed: %d typed distance(s) no longer apply and were discarded", c.Number, lost))
	}
}

// moving runs a change of boards or parts and then settles the cables that
// have a stored path: one that moved as a whole keeps its shape, a cut one
// may not be bent, and typed distances of stretched segments are dropped.
func (a *applier) moving(change func() error) error {
	type state struct {
		pts    []model.Point
		ea, eb breadboard.Pt
	}
	before := map[string]state{}
	l := a.layout()
	for i := range a.work.Cables {
		c := &a.work.Cables[i]
		if pts, ok := l.CablePoints(c); ok {
			ea, _ := l.EndPos(c.A)
			eb, _ := l.EndPos(c.B)
			before[c.ID] = state{append([]model.Point(nil), pts...), ea, eb}
		}
	}
	if err := change(); err != nil {
		return err
	}
	if len(before) == 0 {
		return nil
	}
	l = a.layout()
	for i := range a.work.Cables {
		c := &a.work.Cables[i]
		old, ok := before[c.ID]
		if !ok {
			continue
		}
		ea, ok1 := l.EndPos(c.A)
		eb, ok2 := l.EndPos(c.B)
		if ok1 && ok2 && ea == old.ea && eb == old.eb {
			continue
		}
		dx, dy := float64(ea.X-old.ea.X), float64(ea.Y-old.ea.Y)
		if ok1 && ok2 && eb.X-old.eb.X == ea.X-old.ea.X && eb.Y-old.eb.Y == ea.Y-old.ea.Y {
			shift(c.Bends, dx, dy)
			shift(c.CutRoute, dx, dy)
		} else if c.Cut {
			return errf(CodeValidation, "cable %d is marked as cut and would no longer fit; clear the mark or remove the cable first", c.Number)
		}
		if len(c.Measured) > 0 && !c.Cut {
			after, _ := l.CablePoints(c)
			a.keepMeasured(c, c.Measured, old.pts, after, sameShape)
		}
		a.record(model.ChangeUpdate, model.EntityCable, c.ID, "ends")
	}
	return nil
}

func shift(ps []model.Point, dx, dy float64) {
	for i := range ps {
		ps[i].X += dx
		ps[i].Y += dy
	}
}

func (a *applier) autoWire() error {
	if len(a.work.Placements) == 0 {
		return errf(CodeValidation, "place parts on the breadboard layout before wiring it")
	}
	var old []model.Cable
	kept := []model.Cable{}
	for _, c := range a.work.Cables {
		if c.Origin == model.CableAuto && !c.Cut {
			old = append(old, c)
		} else {
			kept = append(kept, c)
		}
	}
	base := *a.work
	base.Cables = kept
	links, notes := breadboard.AutoWire(&base, a.svc.types)
	a.notices = append(a.notices, notes...)
	// cables the plan still wants keep their identity and number
	var add []breadboard.Link
	for _, l := range links {
		found := false
		for i, c := range old {
			if (c.A == l.A && c.B == l.B) || (c.A == l.B && c.B == l.A) {
				old = append(old[:i], old[i+1:]...)
				found = true
				break
			}
		}
		if !found {
			add = append(add, l)
		}
	}
	for _, c := range old {
		a.dropCable(c.ID)
	}
	if len(a.work.Cables)+len(add) > maxCables {
		return errf(CodeValidation, "a layout holds at most %d cables", maxCables)
	}
	for _, l := range add {
		a.insertCable(model.Cable{ID: shortID("k"), A: l.A, B: l.B, Color: l.Color, Origin: model.CableAuto})
	}
	return nil
}

func (a *applier) updateCutting(op Op) error {
	var fields []string
	for _, f := range []struct {
		name string
		src  *float64
		dst  *float64
	}{{"tipMm", op.TipMM, &a.work.Cutting.TipMM}, {"slackMm", op.SlackMM, &a.work.Cutting.SlackMM}} {
		if f.src == nil {
			continue
		}
		if math.IsNaN(*f.src) || *f.src < 0 || *f.src > maxTipMM {
			return errf(CodeValidation, "%s must be between 0 and %d mm", f.name, maxTipMM)
		}
		*f.dst = *f.src
		fields = append(fields, f.name)
	}
	if len(fields) == 0 {
		return errf(CodeBadRequest, "update_cut_settings needs tipMm or slackMm")
	}
	a.record(model.ChangeUpdate, model.EntityCutting, "cutting", fields...)
	return nil
}

// ---- bookkeeping ----

func validation(err error) error {
	if err == nil {
		return nil
	}
	return errf(CodeValidation, "%s", err)
}

// finishLayoutChange stamps the new revision and stores the state in c.
func (a *applier) finishLayoutChange(c *model.Change, rev int64) {
	if c.Entity == model.EntityCutting {
		cp := a.work.Cutting
		c.Cutting = &cp
		return
	}
	if c.Kind == model.ChangeDelete {
		return
	}
	switch c.Entity {
	case model.EntityBoard:
		b, _ := a.work.Board(c.ID)
		b.LastRev = rev
		cp := *b
		c.Board = &cp
	case model.EntityPlacement:
		p, _ := a.work.Placement(c.ID)
		p.LastRev = rev
		cp := *p
		c.Placement = &cp
	case model.EntityCable:
		k, _ := a.work.Cable(c.ID)
		k.LastRev = rev
		cp := k.Clone()
		c.Cable = &cp
	}
}

// layoutRev returns when an entity last changed, for the base-revision guard.
func (a *applier) layoutRev(entity, id string) (int64, any) {
	switch entity {
	case model.EntityBoard:
		if b, _ := a.orig.Board(id); b != nil {
			return b.LastRev, b
		}
	case model.EntityPlacement:
		if p, _ := a.orig.Placement(id); p != nil {
			return p.LastRev, p
		}
	case model.EntityCable:
		if c, _ := a.orig.Cable(id); c != nil {
			return c.LastRev, c
		}
	}
	return 0, nil
}
