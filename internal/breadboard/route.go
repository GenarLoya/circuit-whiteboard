package breadboard

import (
	"math"
	"sort"

	"circuitwb/internal/model"
)

// The router works on a lattice of half pitches (1.27 mm), so that insulated
// strands of about 1 mm fit side by side. Costs are in half pitches.
const (
	costStep     = 1
	costBend     = 2
	costCrossing = 50   // 63.5 mm: worth a detour of 50 mm and some bends
	costOwnBody  = 4    // leaving the off-board part a cable ends at
	costBlocked  = 2000 // over a part: only when nothing else is possible
	margin       = 12   // half pitches of free space around the layout
	maxPasses    = 8
)

// Route is the path of one cable, in pitches, ends included.
type Route struct {
	Points []model.Point
	Over   []string // designators of the parts it passes over
}

type node struct{ x, y int } // half pitches

type router struct {
	x0, y0, w, h int
	blocked      []int16 // 0 free, >0 part index + 1, -1 a pin or cable end
	use          []int16 // cables through the node, ends excluded
	hUse, vUse   []int16 // cables along the edge to the right / downwards

	// search buffers, valid where stamp matches
	g     []int32
	prev  []int32
	stamp []int32
	low   []int32 // cheapest arrival at a node from any direction
	seen  []int32 // stamp for low
	cur   int32
	heap  []int64
}

func (r *router) idx(n node) int { return (n.y-r.y0)*r.w + n.x - r.x0 }
func (r *router) in(n node) bool {
	return n.x >= r.x0 && n.y >= r.y0 && n.x < r.x0+r.w && n.y < r.y0+r.h
}

var dirs = [4]node{{1, 0}, {-1, 0}, {0, 1}, {0, -1}}

// edge returns the usage counter of the edge from n in direction d.
func (r *router) edge(n node, d int) *int16 {
	switch d {
	case 0:
		return &r.hUse[r.idx(n)]
	case 1:
		return &r.hUse[r.idx(node{n.x - 1, n.y})]
	case 2:
		return &r.vUse[r.idx(n)]
	default:
		return &r.vUse[r.idx(node{n.x, n.y - 1})]
	}
}

func (l *Layout) newRouter() *router {
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	grow := func(x, y float64) {
		minX, minY, maxX, maxY = math.Min(minX, x), math.Min(minY, y), math.Max(maxX, x), math.Max(maxY, y)
	}
	for i := range l.s.Boards {
		b := &l.s.Boards[i]
		if t, ok := TemplateFor(b.Kind); ok {
			grow(float64(b.X), float64(b.Y))
			grow(float64(b.X+t.Columns), float64(b.Y+t.Height))
		}
	}
	for _, p := range l.parts {
		for _, pp := range p.pins {
			grow(float64(pp.At.X), float64(pp.At.Y))
		}
		if p.body != nil {
			for _, c := range p.body.corners() {
				grow(c.X, c.Y)
			}
		}
	}
	for i := range l.s.Cables {
		c := &l.s.Cables[i]
		for _, e := range []model.CableEnd{c.A, c.B} {
			if p, ok := l.EndPos(e); ok {
				grow(float64(p.X), float64(p.Y))
			}
		}
	}
	if math.IsInf(minX, 1) {
		grow(0, 0)
	}
	r := &router{x0: int(math.Floor(minX*2)) - margin, y0: int(math.Floor(minY*2)) - margin}
	r.w = int(math.Ceil(maxX*2)) + margin + 1 - r.x0
	r.h = int(math.Ceil(maxY*2)) + margin + 1 - r.y0
	n := r.w * r.h
	r.blocked, r.use = make([]int16, n), make([]int16, n)
	r.hUse, r.vUse = make([]int16, n), make([]int16, n)
	r.g, r.prev, r.stamp = make([]int32, n*4), make([]int32, n*4), make([]int32, n*4)
	r.low, r.seen = make([]int32, n), make([]int32, n)
	for i, p := range l.parts {
		if p.body == nil {
			continue
		}
		reach := math.Hypot(p.body.hw, p.body.hh)
		if p.body.leads {
			reach = math.Max(reach, math.Hypot(p.body.bx-p.body.ax, p.body.by-p.body.ay)/2+1)
		}
		for y := int((p.body.cy - reach) * 2); y <= int((p.body.cy+reach)*2)+1; y++ {
			for x := int((p.body.cx - reach) * 2); x <= int((p.body.cx+reach)*2)+1; x++ {
				if nd := (node{x, y}); r.in(nd) && p.body.contains(float64(x)/2, float64(y)/2) {
					r.blocked[r.idx(nd)] = int16(i + 1)
				}
			}
		}
	}
	for at := range l.pinAt {
		r.blocked[r.idx(node{at.X * 2, at.Y * 2})] = -1
	}
	for at := range l.endAt {
		if n := (node{at.X * 2, at.Y * 2}); r.in(n) {
			r.blocked[r.idx(n)] = -1
		}
	}
	return r
}

// add changes the usage of every edge and inner node of a path by delta.
func (r *router) add(path []node, delta int16) {
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		d := dirOf(a, b)
		if d < 0 {
			continue
		}
		for n := a; n != b; n = (node{n.x + dirs[d].x, n.y + dirs[d].y}) {
			if n != path[0] && r.in(n) {
				r.use[r.idx(n)] += delta
			}
			if m := (node{n.x + dirs[d].x, n.y + dirs[d].y}); r.in(n) && r.in(m) {
				*r.edge(n, d) += delta
			}
		}
	}
}

func dirOf(a, b node) int {
	switch {
	case a.y == b.y && b.x > a.x:
		return 0
	case a.y == b.y && b.x < a.x:
		return 1
	case a.x == b.x && b.y > a.y:
		return 2
	case a.x == b.x && b.y < a.y:
		return 3
	}
	return -1
}

// addFixed marks a path that may leave the lattice, such as a slanted segment.
func (r *router) addFixed(pts []model.Point) {
	seen := map[int]bool{}
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		na, nb := node{round(a.X * 2), round(a.Y * 2)}, node{round(b.X * 2), round(b.Y * 2)}
		if dirOf(na, nb) >= 0 {
			r.add([]node{na, nb}, 1)
			continue
		}
		steps := int(math.Hypot(b.X-a.X, b.Y-a.Y)*8) + 1
		for k := 1; k < steps; k++ {
			t := float64(k) / float64(steps)
			n := node{round((a.X + (b.X-a.X)*t) * 2), round((a.Y + (b.Y-a.Y)*t) * 2)}
			if r.in(n) && !seen[r.idx(n)] {
				seen[r.idx(n)] = true
				r.use[r.idx(n)]++
			}
		}
	}
}

// enter is the cost of a node besides length; own are parts the cable ends at.
func (r *router) enter(i int, own [2]int16) int32 {
	c := int32(r.use[i]) * costCrossing
	switch b := r.blocked[i]; {
	case b == 0:
	case b > 0 && (b == own[0] || b == own[1]):
		c += costOwnBody
	default:
		c += costBlocked
	}
	return c
}

func (r *router) push(v int64) {
	h := append(r.heap, v)
	i := len(h) - 1
	for i > 0 {
		p := (i - 1) / 2
		if h[p] <= h[i] {
			break
		}
		h[p], h[i] = h[i], h[p]
		i = p
	}
	r.heap = h
}

func (r *router) pop() int64 {
	h := r.heap
	top := h[0]
	n := len(h) - 1
	h[0] = h[n]
	h = h[:n]
	for i := 0; ; {
		c := 2*i + 1
		if c >= n {
			break
		}
		if c+1 < n && h[c+1] < h[c] {
			c++
		}
		if h[i] <= h[c] {
			break
		}
		h[i], h[c] = h[c], h[i]
		i = c
	}
	r.heap = h
	return top
}

// find returns the cheapest path between two nodes. share allows running
// along another cable, which is only a last resort.
func (r *router) find(a, b node, own [2]int16, share bool) ([]node, int32) {
	r.cur++
	r.heap = r.heap[:0]
	goal := r.idx(b)
	dist := func(n node) int32 { return int32(abs(n.x-b.x) + abs(n.y-b.y)) }
	visit := func(s int, g int32, prev int32, n node) {
		if r.stamp[s] == r.cur && r.g[s] <= g {
			return
		}
		// Arriving this late from another direction is no better than having
		// arrived first and turned here.
		if i := s / 4; r.seen[i] != r.cur || g < r.low[i] {
			r.seen[i], r.low[i] = r.cur, g
		} else if g >= r.low[i]+costBend {
			return
		}
		r.stamp[s], r.g[s], r.prev[s] = r.cur, g, prev
		r.push(int64(g+dist(n))<<32 | int64(s))
	}
	start := r.idx(a)
	for d := 0; d < 4; d++ {
		visit(start*4+d, 0, -1, a)
	}
	for len(r.heap) > 0 {
		v := r.pop()
		s := int(v & 0xffffffff)
		i, d := s/4, s%4
		n := node{i%r.w + r.x0, i/r.w + r.y0}
		g := r.g[s]
		if int32(v>>32) > g+dist(n) || (i != goal && g >= r.low[i]+costBend) {
			continue
		}
		if i == goal {
			var path []node
			for c := int32(s); c >= 0; c = r.prev[c] {
				i := int(c) / 4
				path = append(path, node{i%r.w + r.x0, i/r.w + r.y0})
			}
			for x, y := 0, len(path)-1; x < y; x, y = x+1, y-1 {
				path[x], path[y] = path[y], path[x]
			}
			return corners(path), g
		}
		for nd := 0; nd < 4; nd++ {
			if nd == d^1 {
				continue
			}
			m := node{n.x + dirs[nd].x, n.y + dirs[nd].y}
			if !r.in(m) {
				continue
			}
			used := *r.edge(n, nd) > 0
			if used && !share {
				continue
			}
			c := g + costStep
			if nd != d {
				c += costBend
			}
			if used {
				c += costCrossing
			}
			mi := r.idx(m)
			if mi != goal {
				c += r.enter(mi, own)
			}
			visit(mi*4+nd, c, int32(s), m)
		}
	}
	return nil, 0
}

// price is what find would charge for an existing path.
func (r *router) price(path []node, own [2]int16) int32 {
	var c int32
	last := -1
	for i := 1; i < len(path); i++ {
		d := dirOf(path[i-1], path[i])
		if last >= 0 && d != last {
			c += costBend
		}
		last = d
		for n := path[i-1]; n != path[i]; {
			if *r.edge(n, d) > 0 {
				c += costCrossing
			}
			n = node{n.x + dirs[d].x, n.y + dirs[d].y}
			c += costStep
			if n != path[len(path)-1] {
				c += r.enter(r.idx(n), own)
			}
		}
	}
	return c
}

func corners(path []node) []node {
	out := path[:0:0]
	for i, n := range path {
		if i > 0 && i < len(path)-1 && dirOf(path[i-1], n) == dirOf(n, path[i+1]) {
			continue
		}
		out = append(out, n)
	}
	return out
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// CablePoints returns the ends and bends of a cable whose path is stored.
func (l *Layout) CablePoints(c *model.Cable) ([]model.Point, bool) {
	if c.Cut && len(c.CutRoute) > 1 {
		return c.CutRoute, true
	}
	a, ok1 := l.EndPos(c.A)
	b, ok2 := l.EndPos(c.B)
	if !c.Fixed || !ok1 || !ok2 {
		return nil, false
	}
	pts := []model.Point{{X: float64(a.X), Y: float64(a.Y)}}
	pts = append(pts, c.Bends...)
	return append(pts, model.Point{X: float64(b.X), Y: float64(b.Y)}), true
}

// Routes returns the path of every cable, in the order of the snapshot.
//
// Stored paths come first. The other cables are routed one by one, shortest
// first, and then rerouted while that lowers the total cost. The cost only
// ever goes down, so this ends, and it does not depend on anything but the
// layout.
func (l *Layout) Routes() []Route {
	out := make([]Route, len(l.s.Cables))
	r := l.newRouter()
	type job struct {
		i    int
		a, b node
		own  [2]int16
		dist int
		path []node
		seen int // value of changes when last tried
	}
	var jobs []*job
	owner := func(e model.CableEnd) int16 {
		for i, p := range l.parts {
			if e.Instance != "" && p.in.ID == e.Instance {
				return int16(i + 1)
			}
		}
		return 0
	}
	for i := range l.s.Cables {
		c := &l.s.Cables[i]
		if pts, ok := l.CablePoints(c); ok {
			out[i].Points = pts
			r.addFixed(pts)
			continue
		}
		a, ok1 := l.EndPos(c.A)
		b, ok2 := l.EndPos(c.B)
		if !ok1 || !ok2 || a == b {
			continue
		}
		jobs = append(jobs, &job{i: i, a: node{a.X * 2, a.Y * 2}, b: node{b.X * 2, b.Y * 2},
			own: [2]int16{owner(c.A), owner(c.B)}, dist: abs(a.X-b.X) + abs(a.Y-b.Y)})
	}
	sort.SliceStable(jobs, func(x, y int) bool {
		if jobs[x].dist != jobs[y].dist {
			return jobs[x].dist < jobs[y].dist
		}
		return l.s.Cables[jobs[x].i].Number < l.s.Cables[jobs[y].i].Number
	})
	route := func(j *job) ([]node, int32) {
		p, c := r.find(j.a, j.b, j.own, false)
		if p == nil {
			p, c = r.find(j.a, j.b, j.own, true)
		}
		return p, c
	}
	for _, j := range jobs {
		j.path, _ = route(j)
		r.add(j.path, 1)
	}
	changes := 0
	for pass := 0; pass < maxPasses; pass++ {
		better := false
		for _, j := range jobs {
			if pass > 0 && j.seen == changes {
				continue // nothing moved since the last try
			}
			ideal := int32(j.dist*2) * costStep
			if j.a.x != j.b.x && j.a.y != j.b.y {
				ideal += costBend
			}
			r.add(j.path, -1)
			if now := r.price(j.path, j.own); now > ideal {
				if p, c := route(j); p != nil && c < now {
					j.path, better = p, true
					changes++
				}
			}
			r.add(j.path, 1)
			j.seen = changes
		}
		if !better {
			break
		}
	}
	for _, j := range jobs {
		for _, n := range j.path {
			out[j.i].Points = append(out[j.i].Points, model.Point{X: float64(n.x) / 2, Y: float64(n.y) / 2})
		}
	}
	for i := range out {
		out[i].Over = l.passesOver(&l.s.Cables[i], out[i].Points)
	}
	return out
}

// passesOver lists the parts a path crosses, other than those it ends at.
func (l *Layout) passesOver(c *model.Cable, pts []model.Point) []string {
	var out []string
	for _, p := range l.parts {
		if p.body == nil || p.in.ID == c.A.Instance || p.in.ID == c.B.Instance {
			continue
		}
		if crossesBody(p.body, pts) {
			out = append(out, p.in.Designator)
		}
	}
	return out
}

func crossesBody(b *body, pts []model.Point) bool {
	for i := 1; i < len(pts); i++ {
		steps := int(math.Hypot(pts[i].X-pts[i-1].X, pts[i].Y-pts[i-1].Y)*4) + 1
		for k := 0; k <= steps; k++ {
			t := float64(k) / float64(steps)
			if b.contains(pts[i-1].X+(pts[i].X-pts[i-1].X)*t, pts[i-1].Y+(pts[i].Y-pts[i-1].Y)*t) {
				return true
			}
		}
	}
	return false
}

// Crossing is a point where two cables meet.
type Crossing struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Cables [2]int  `json:"cables"` // the later number passes over
}

// crossings finds where paths meet, one point per place.
func crossings(cables []model.Cable, routes []Route) []Crossing {
	out := []Crossing{}
	for i := range routes {
		for j := i + 1; j < len(routes); j++ {
			seen := map[model.Point]bool{}
			for a := 1; a < len(routes[i].Points); a++ {
				for b := 1; b < len(routes[j].Points); b++ {
					p, ok := meet(routes[i].Points[a-1], routes[i].Points[a], routes[j].Points[b-1], routes[j].Points[b])
					p = model.Point{X: math.Round(p.X*1000) / 1000, Y: math.Round(p.Y*1000) / 1000}
					if !ok || seen[p] || isEnd(p, routes[i].Points) || isEnd(p, routes[j].Points) {
						continue
					}
					seen[p] = true
					n := [2]int{cables[i].Number, cables[j].Number}
					if n[0] > n[1] {
						n[0], n[1] = n[1], n[0]
					}
					out = append(out, Crossing{p.X, p.Y, n})
				}
			}
		}
	}
	return out
}

func isEnd(p model.Point, pts []model.Point) bool { return p == pts[0] || p == pts[len(pts)-1] }

// meet returns where two segments touch; for overlapping ones, the middle of
// the shared stretch.
func meet(a, b, c, d model.Point) (model.Point, bool) {
	const eps = 1e-9
	rx, ry, sx, sy := b.X-a.X, b.Y-a.Y, d.X-c.X, d.Y-c.Y
	den := rx*sy - ry*sx
	qx, qy := c.X-a.X, c.Y-a.Y
	if math.Abs(den) > eps {
		t, u := (qx*sy-qy*sx)/den, (qx*ry-qy*rx)/den
		if t < -eps || t > 1+eps || u < -eps || u > 1+eps {
			return model.Point{}, false
		}
		return model.Point{X: a.X + t*rx, Y: a.Y + t*ry}, true
	}
	l := rx*rx + ry*ry
	if l == 0 || math.Abs(qx*ry-qy*rx) > eps {
		return model.Point{}, false
	}
	t0, t1 := (qx*rx+qy*ry)/l, ((d.X-a.X)*rx+(d.Y-a.Y)*ry)/l
	lo, hi := math.Max(0, math.Min(t0, t1)), math.Min(1, math.Max(t0, t1))
	if hi-lo < eps {
		return model.Point{}, false
	}
	m := (lo + hi) / 2
	return model.Point{X: a.X + m*rx, Y: a.Y + m*ry}, true
}
