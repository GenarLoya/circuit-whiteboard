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

// Link is a cable auto-wire wants.
type Link struct {
	A, B  model.CableEnd
	Color string
}

// Colors for auto-wired cables: fixed ones for ground and power, the others
// in turn, one per net.
const (
	colorGround = "#111827"
	colorPower  = "#ef4444"
)

var signalColors = []string{"#f97316", "#22c55e", "#3b82f6", "#facc15", "#a855f7"}

type terminal struct {
	end model.CableEnd
	at  Pt
}

// island is a connected set of pins with the places where a cable can join it.
type island struct {
	name  string
	terms []terminal
	board map[string]bool // boards its strips are on
	rail  bool
}

// AutoWire plans the cables that complete the nets of the placed parts, on
// top of the cables already in the snapshot. Notes tell what it could not do.
func AutoWire(s *model.Snapshot, types circuit.Types) (links []Link, notes []string) {
	l := New(s, types)
	nl := l.netlist()
	d := l.connect(true)
	strips := l.stripsByRoot(d)
	colors := l.NetColors()

	// ground and power first: they get the rails
	order := make([]int, len(nl.Nets))
	for i := range order {
		order[i] = i
	}
	rank := func(n *circuit.Net) int {
		switch netKind(n) {
		case library.RoleGround:
			return 0
		case library.RolePowerOut:
			return 1
		}
		return 2
	}
	sort.SliceStable(order, func(a, b int) bool { return rank(&nl.Nets[order[a]]) < rank(&nl.Nets[order[b]]) })

	usedRail := map[string]bool{}
	for _, i := range order {
		n := &nl.Nets[i]
		var isl []*island
		hasRail := false
		for _, g := range l.groups(d, n) {
			is := l.island(g, strips[g.root])
			hasRail = hasRail || is.rail
			isl = append(isl, is)
		}
		if len(isl) < 2 {
			continue
		}
		if sign := map[string]string{library.RoleGround: "-", library.RolePowerOut: "+"}[netKind(n)]; sign != "" && !hasRail && len(isl) >= 3 {
			if r := l.pickRail(sign, isl, usedRail); r != nil {
				isl = append(isl, r)
			}
		}
		for _, p := range join(isl, func(a, b *island) {
			notes = append(notes, fmt.Sprintf("Net %s: could not connect %s to %s, no reachable free hole", n.Name, a.name, b.name))
		}) {
			links = append(links, Link{p[0].end, p[1].end, colors[n.Name]})
		}
	}
	return links, notes
}

// netKind classifies a net as ground, power (RolePowerOut) or neither ("").
func netKind(n *circuit.Net) string {
	kind := ""
	for _, p := range n.Pins {
		switch p.Role {
		case library.RoleGround:
			return library.RoleGround
		case library.RolePowerIn, library.RolePowerOut:
			kind = library.RolePowerOut
		}
	}
	return kind
}

// NetColors picks a cable color per net: the schematic's if it has one.
func (l *Layout) NetColors() map[string]string {
	drawn := map[string]string{}
	for _, w := range l.s.Wires {
		drawn[w.ID] = w.Color
	}
	out := map[string]string{}
	next := 0
	for i := range l.netlist().Nets {
		n := &l.nl.Nets[i]
		c := ""
		for _, id := range n.Wires {
			if c == "" {
				c = drawn[id]
			}
		}
		if c == "" {
			switch netKind(n) {
			case library.RoleGround:
				c = colorGround
			case library.RolePowerOut:
				c = colorPower
			default:
				c = signalColors[next%len(signalColors)]
				next++
			}
		}
		out[n.Name] = c
	}
	return out
}

// EndNet returns the net a cable end is on, "" if none.
func (l *Layout) EndNet(e model.CableEnd) string {
	k, ok := l.endKey(e)
	if !ok {
		return ""
	}
	d := l.connect(true)
	return l.rootNets(d)[d.find(k)]
}

func (l *Layout) stripTerms(is *island, strip string) {
	for _, h := range l.strip[strip] {
		is.board[h.board] = true
		if l.free(h.at) {
			is.terms = append(is.terms, terminal{model.CableEnd{X: h.at.X, Y: h.at.Y}, h.at})
		}
	}
}

func (l *Layout) island(g group, strips []string) *island {
	is := &island{name: strings.Join(refs(g.pins), "+"), board: map[string]bool{}}
	taken := map[string]bool{}
	for i := range l.s.Cables {
		for _, e := range []model.CableEnd{l.s.Cables[i].A, l.s.Cables[i].B} {
			taken[e.Instance+"."+e.Pin] = true
		}
	}
	for _, p := range g.pins {
		part := l.byID[p.InstanceID]
		if part.p.Mode != model.PlaceOffBoard || taken[p.InstanceID+"."+p.Pin] {
			continue
		}
		if at, ok := part.pinAt(p.Pin); ok {
			is.terms = append(is.terms, terminal{model.CableEnd{Instance: p.InstanceID, Pin: p.Pin}, at})
		}
	}
	for _, s := range strips {
		l.stripTerms(is, s)
		_, local, _ := strings.Cut(s, ":")
		is.rail = is.rail || isRail(local)
	}
	return is
}

// pickRail returns the unused rail of a polarity closest to the islands.
func (l *Layout) pickRail(sign string, isl []*island, used map[string]bool) *island {
	ids := make([]string, 0, len(l.strip))
	for id := range l.strip {
		_, local, _ := strings.Cut(id, ":")
		if isRail(local) && strings.Contains(local, sign) && !used[id] && !l.railTaken(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var best *island
	bestID, bestD := "", math.MaxInt
	for _, id := range ids {
		is := &island{name: StripName(id), board: map[string]bool{}, rail: true}
		l.stripTerms(is, id)
		if len(is.terms) == 0 {
			continue
		}
		sum := 0
		for _, o := range isl {
			if _, _, d := closest(is, o); d < math.MaxInt {
				sum += d
			}
		}
		if sum < bestD {
			best, bestID, bestD = is, id, sum
		}
	}
	if best != nil {
		used[bestID] = true
	}
	return best
}

// railTaken reports whether anything is connected to a rail already.
func (l *Layout) railTaken(id string) bool {
	for _, h := range l.strip[id] {
		if _, ok := l.pinAt[h.at]; ok {
			return true
		}
		if _, ok := l.endAt[h.at]; ok {
			return true
		}
	}
	for _, p := range l.parts {
		if p.p.Mode == model.PlaceRail && strings.HasPrefix(id, p.p.Board+":"+p.p.Side) {
			return true
		}
	}
	return false
}

func closest(a, b *island) (terminal, terminal, int) {
	var ta, tb terminal
	best := math.MaxInt
	for _, x := range a.terms {
		for _, y := range b.terms {
			if d := abs(x.at.X-y.at.X) + abs(x.at.Y-y.at.Y); d < best {
				ta, tb, best = x, y, d
			}
		}
	}
	return ta, tb, best
}

// join connects the islands with a minimum spanning tree by distance. Every
// place takes one cable, so a merge must leave a place for the next one. With
// a rail, islands on its board go to the rail rather than to each other.
func join(isl []*island, failed func(a, b *island)) [][2]terminal {
	const detour = 10000
	hub := map[string]bool{}
	for _, is := range isl {
		if is.rail {
			for b := range is.board {
				hub[b] = true
			}
		}
	}
	onHub := func(is *island) bool {
		for b := range is.board {
			if hub[b] {
				return true
			}
		}
		return false
	}
	var out [][2]terminal
	for len(isl) > 1 {
		bi, bj, best := -1, -1, math.MaxInt
		var ta, tb terminal
		for i := range isl {
			for j := i + 1; j < len(isl); j++ {
				a, b := isl[i], isl[j]
				if len(a.terms)+len(b.terms)-2 < 1 && len(isl) > 2 {
					continue
				}
				x, y, d := closest(a, b)
				if d == math.MaxInt {
					continue
				}
				if !a.rail && !b.rail && (onHub(a) || onHub(b)) {
					d += detour
				}
				if d < best {
					bi, bj, best, ta, tb = i, j, d, x, y
				}
			}
		}
		if bi < 0 {
			// nothing can be joined without cutting off the rest: join what
			// is left in pairs, then report the gaps
			if i, j, x, y, ok := anyPair(isl); ok {
				bi, bj, ta, tb = i, j, x, y
			} else {
				for _, is := range isl[1:] {
					failed(isl[0], is)
				}
				return out
			}
		}
		out = append(out, [2]terminal{ta, tb})
		a, b := isl[bi], isl[bj]
		m := &island{name: a.name, board: map[string]bool{}, rail: a.rail || b.rail}
		if a.rail {
			m.name = b.name
		}
		for _, is := range []*island{a, b} {
			for k := range is.board {
				m.board[k] = true
			}
			for _, t := range is.terms {
				if t != ta && t != tb {
					m.terms = append(m.terms, t)
				}
			}
		}
		isl[bi] = m
		isl = append(isl[:bj:bj], isl[bj+1:]...)
	}
	return out
}

func anyPair(isl []*island) (int, int, terminal, terminal, bool) {
	for i := range isl {
		for j := i + 1; j < len(isl); j++ {
			if x, y, d := closest(isl[i], isl[j]); d < math.MaxInt {
				return i, j, x, y, true
			}
		}
	}
	return 0, 0, terminal{}, terminal{}, false
}
