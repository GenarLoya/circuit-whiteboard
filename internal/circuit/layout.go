package circuit

import (
	"math"

	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

// Layout parameters (canvas units; the editor grid is 20).
const (
	Grid      = 20
	layoutGap = 100 // horizontal space between a microcontroller and its peripherals
	margin    = 20  // minimum horizontal free space around every part
	marginY   = 50  // vertical free space: titles sit above and values below each part
	originX   = 100
	originY   = 100
	mcuX      = 600
	mcuY      = 120
)

type rect struct{ x, y, w, h float64 }

func (r rect) overlaps(o rect) bool {
	return r.x < o.x+o.w+margin && o.x < r.x+r.w+margin && r.y < o.y+o.h+marginY && o.y < r.y+r.h+marginY
}

// Size returns the bounding box size of an instance, honoring rotation.
func Size(t *library.ComponentType, rotation int) (float64, float64) {
	w, h := float64(t.Width), float64(t.Height)
	if rotation == 90 || rotation == 270 {
		return h, w
	}
	return w, h
}

// PinPosition returns the absolute canvas position of a pin, honoring rotation
// around the symbol's top-left origin box (the same math the editor uses).
func PinPosition(t *library.ComponentType, in *model.Instance, p *library.Pin) model.Point {
	w, h := float64(t.Width), float64(t.Height)
	var x, y float64
	switch p.Side {
	case library.SideLeft:
		x, y = 0, float64(p.Offset)
	case library.SideRight:
		x, y = w, float64(p.Offset)
	case library.SideTop:
		x, y = float64(p.Offset), 0
	default:
		x, y = float64(p.Offset), h
	}
	// rotate around the center, then translate so the rotated box starts at (in.X, in.Y)
	cx, cy := w/2, h/2
	dx, dy := x-cx, y-cy
	switch in.Rotation {
	case 90:
		dx, dy = -dy, dx
	case 180:
		dx, dy = -dx, -dy
	case 270:
		dx, dy = dy, -dx
	}
	bw, bh := Size(t, in.Rotation)
	return model.Point{X: in.X + bw/2 + dx, Y: in.Y + bh/2 + dy}
}

func snap(v float64) float64 { return math.Round(v/Grid) * Grid }

// Layout assigns positions to the instances listed in unplaced (ids), leaving
// all other instances where they are. Microcontrollers go in a center column;
// each other part goes beside the part it is wired to, on the side where the
// connected pins are, without overlapping anything.
func Layout(s *model.Snapshot, types Types, unplaced []string) {
	todo := map[string]bool{}
	for _, id := range unplaced {
		todo[id] = true
	}
	var placed []rect
	byID := map[string]*model.Instance{}
	tOf := map[string]*library.ComponentType{}
	for i := range s.Instances {
		in := &s.Instances[i]
		byID[in.ID] = in
		t, ok := types.Get(in.TypeID)
		if !ok {
			t = &library.ComponentType{Width: 80, Height: 60}
		}
		tOf[in.ID] = t
		if !todo[in.ID] {
			w, h := Size(t, in.Rotation)
			placed = append(placed, rect{in.X, in.Y, w, h})
		}
	}
	free := func(r rect) bool {
		for _, p := range placed {
			if r.overlaps(p) {
				return false
			}
		}
		return true
	}
	put := func(in *model.Instance, x, y float64) {
		in.X, in.Y = snap(x), snap(y)
		w, h := Size(tOf[in.ID], in.Rotation)
		placed = append(placed, rect{in.X, in.Y, w, h})
		delete(todo, in.ID)
	}
	// search near (x,y) moving vertically, then step outward horizontally by dir.
	near := func(in *model.Instance, x, y float64, dir float64) {
		w, h := Size(tOf[in.ID], in.Rotation)
		x, y = snap(x), snap(y)
		for col := 0; col < 20; col++ {
			cx := x + dir*float64(col)*(w+margin*2)
			for k := 0; k < 60; k++ {
				dy := float64((k+1)/2) * Grid
				if k%2 == 1 {
					dy = -dy
				}
				if y+dy < 0 {
					continue
				}
				if free(rect{cx, y + dy, w, h}) {
					put(in, cx, y+dy)
					return
				}
			}
		}
		fallback(in, w, h, free, put)
	}

	// adjacency: instance -> list of (neighbor instance, my pin, neighbor pin)
	type link struct{ other, mine, theirs string }
	adj := map[string][]link{}
	for _, w := range s.Wires {
		adj[w.A.Instance] = append(adj[w.A.Instance], link{w.B.Instance, w.A.Pin, w.B.Pin})
		adj[w.B.Instance] = append(adj[w.B.Instance], link{w.A.Instance, w.B.Pin, w.A.Pin})
	}

	// 1. microcontrollers: center column, stacked to the right of existing ones
	for _, id := range unplaced {
		in := byID[id]
		if in == nil || !todo[id] || tOf[id].Category != library.CategoryMicrocontroller {
			continue
		}
		near(in, mcuX, mcuY, 1)
	}

	// 2. parts wired to something already placed, breadth-first
	for progress := true; progress; {
		progress = false
		for _, id := range unplaced {
			in := byID[id]
			if in == nil || !todo[id] {
				continue
			}
			// pick the placed neighbor with most links (prefer microcontrollers)
			best, bestScore := "", 0
			for _, l := range adj[id] {
				if todo[l.other] || byID[l.other] == nil {
					continue
				}
				score := 1
				if tOf[l.other].Category == library.CategoryMicrocontroller {
					score = 10
				}
				for _, l2 := range adj[id] {
					if l2.other == l.other {
						score++
					}
				}
				if score > bestScore {
					best, bestScore = l.other, score
				}
			}
			if best == "" {
				continue
			}
			anchor := byID[best]
			at := tOf[best]
			aw, ah := Size(at, anchor.Rotation)
			// average position of the anchor pins we connect to
			var sx, sy float64
			n := 0
			for _, l := range adj[id] {
				if l.other != best {
					continue
				}
				if p, ok := at.Pin(l.theirs); ok {
					pp := PinPosition(at, anchor, p)
					sx += pp.X
					sy += pp.Y
					n++
				}
			}
			px, py := sx/float64(n), sy/float64(n)
			w, h := Size(tOf[id], in.Rotation)
			// side of the anchor where the pins are
			cx, cy := anchor.X+aw/2, anchor.Y+ah/2
			relX, relY := (px-cx)/math.Max(aw, 1), (py-cy)/math.Max(ah, 1)
			switch {
			case math.Abs(relX) >= math.Abs(relY) && relX < 0:
				near(in, anchor.X-layoutGap-w, py-h/2, -1)
			case math.Abs(relX) >= math.Abs(relY):
				near(in, anchor.X+aw+layoutGap, py-h/2, 1)
			case relY < 0:
				near(in, px-w/2, anchor.Y-layoutGap-h, 1)
			default:
				near(in, px-w/2, anchor.Y+ah+layoutGap, 1)
			}
			progress = true
		}
	}

	// 3. everything else: first free grid slot, right then down
	for _, id := range unplaced {
		in := byID[id]
		if in == nil || !todo[id] {
			continue
		}
		w, h := Size(tOf[id], in.Rotation)
		fallback(in, w, h, free, put)
	}
}

func fallback(in *model.Instance, w, h float64, free func(rect) bool, put func(*model.Instance, float64, float64)) {
	for y := float64(originY); y < 20000; y += 4 * Grid {
		for x := float64(originX); x < 1600; x += 4 * Grid {
			if free(rect{x, y, w, h}) {
				put(in, x, y)
				return
			}
		}
	}
	put(in, originX, 20000)
}
