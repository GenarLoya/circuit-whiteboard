package breadboard

import (
	"fmt"
	"sort"
	"strings"

	"circuitwb/internal/circuit"
	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

// Check kinds.
const (
	CheckMissing     = "missing-connection"
	CheckShort       = "short"
	CheckUnplaced    = "unplaced"
	CheckUnreachable = "unreachable-pin"
	CheckOverPart    = "cable-over-part"
	CheckUnseated    = "pin-without-hole"
)

// Check is one advisory finding about the layout.
type Check struct {
	Kind    string   `json:"kind"`
	Message string   `json:"message"`
	Nets    []string `json:"nets,omitempty"`
	Pins    []string `json:"pins,omitempty"`   // "U1.GPIO4"
	Cables  []int    `json:"cables,omitempty"` // cable numbers
}

type dsu map[string]string

func (d dsu) find(x string) string {
	if _, ok := d[x]; !ok {
		d[x] = x
	}
	for d[x] != x {
		d[x] = d[d[x]]
		x = d[x]
	}
	return x
}
func (d dsu) union(a, b string) { d[d.find(a)] = d.find(b) }

func pinKey(instance, pin string) string { return "p:" + instance + "." + pin }
func stripKey(strip string) string       { return "s:" + strip }

// endKey is the connectivity node a cable end belongs to.
func (l *Layout) endKey(e model.CableEnd) (string, bool) {
	if e.Instance != "" {
		return pinKey(e.Instance, e.Pin), l.byID[e.Instance] != nil
	}
	h, ok := l.holes[Pt{e.X, e.Y}]
	return stripKey(h.strip), ok
}

// connect derives physical connectivity from strips, parts and, optionally, cables.
func (l *Layout) connect(cables bool) dsu {
	d := dsu{}
	for _, p := range l.parts {
		for _, pp := range p.pins {
			if p.p.Mode == model.PlaceSeated {
				if h, ok := l.holes[pp.At]; ok {
					d.union(pinKey(p.in.ID, pp.Pin), stripKey(h.strip))
				}
			}
		}
		if p.t == nil {
			continue
		}
		if p.p.Mode == model.PlaceRail {
			l.joinRail(d, p)
		}
		first := map[string]string{}
		for _, pin := range p.t.Pins {
			if pin.InternalNet == "" {
				continue
			}
			k := pinKey(p.in.ID, pin.ID)
			if f, ok := first[pin.InternalNet]; ok {
				d.union(f, k)
			} else {
				first[pin.InternalNet] = k
			}
		}
	}
	if cables {
		for i := range l.s.Cables {
			a, ok1 := l.endKey(l.s.Cables[i].A)
			b, ok2 := l.endKey(l.s.Cables[i].B)
			if ok1 && ok2 {
				d.union(a, b)
			}
		}
	}
	return d
}

// joinRail puts the pins of a rail part on the rails it stands for. With
// split rails the part stands for the first half.
func (l *Layout) joinRail(d dsu, p *part) {
	b, _ := l.s.Board(p.p.Board)
	if b == nil {
		return
	}
	for _, pin := range p.t.Pins {
		sign := pin.InternalNet
		if sign != "+" && sign != "-" {
			continue
		}
		d.union(pinKey(p.in.ID, pin.ID), stripKey(stripID(b, p.p.Side+sign+"L")))
	}
}

// group is a set of physically connected pins of one net.
type group struct {
	root string
	pins []circuit.NetPin
}

// placed reports whether the pin takes part in the layout.
func (l *Layout) placed(p circuit.NetPin) bool { return l.byID[p.InstanceID] != nil }

// groups splits a net's placed pins by physical connection, in pin order.
func (l *Layout) groups(d dsu, n *circuit.Net) []group {
	var out []group
	idx := map[string]int{}
	for _, p := range n.Pins {
		if !l.placed(p) {
			continue
		}
		r := d.find(pinKey(p.InstanceID, p.Pin))
		i, ok := idx[r]
		if !ok {
			i = len(out)
			idx[r] = i
			out = append(out, group{root: r})
		}
		out[i].pins = append(out[i].pins, p)
	}
	return out
}

// stripsByRoot lists the strips of every connected set, in a stable order.
func (l *Layout) stripsByRoot(d dsu) map[string][]string {
	ids := make([]string, 0, len(l.strip))
	for id := range l.strip {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := map[string][]string{}
	for _, id := range ids {
		r := d.find(stripKey(id))
		out[r] = append(out[r], id)
	}
	return out
}

// freeHole reports whether a strip has a hole left for a cable.
func (l *Layout) freeHole(strip string) bool {
	for _, h := range l.strip[strip] {
		if l.free(h.at) {
			return true
		}
	}
	return false
}

func refs(pins []circuit.NetPin) []string {
	out := make([]string, len(pins))
	for i, p := range pins {
		out[i] = p.Ref()
	}
	return out
}

// Checks compares the layout with the schematic, except for cable routes.
func (l *Layout) Checks() []Check {
	out := []Check{}
	nl := l.netlist()
	all := l.connect(true)

	// different nets joined, or a net joined to a pin the schematic leaves open
	type member struct{ ref, net string }
	sets := map[string][]member{}
	var roots []string
	for _, p := range l.parts {
		if p.t == nil {
			continue
		}
		for _, pin := range p.t.Pins {
			r := all.find(pinKey(p.in.ID, pin.ID))
			if _, ok := sets[r]; !ok {
				roots = append(roots, r)
			}
			sets[r] = append(sets[r], member{p.in.Designator + "." + pin.ID, nl.NetOf(p.in.ID, pin.ID)})
		}
	}
	strips := l.stripsByRoot(all)
	for _, r := range roots {
		var nets, open, pins []string
		seen := map[string]bool{}
		for _, m := range sets[r] {
			pins = append(pins, m.ref)
			if m.net == "" {
				open = append(open, m.ref)
			} else if !seen[m.net] {
				seen[m.net] = true
				nets = append(nets, m.net)
			}
		}
		where := l.sharedStrip(strips[r])
		switch {
		case len(nets) > 1:
			out = append(out, Check{Kind: CheckShort, Nets: nets, Pins: pins,
				Message: fmt.Sprintf("Nets %s are joined%s, but the schematic keeps them apart (%s)", strings.Join(nets, " and "), where, strings.Join(pins, ", "))})
		case len(nets) == 1 && len(open) > 0:
			out = append(out, Check{Kind: CheckShort, Nets: nets, Pins: open,
				Message: fmt.Sprintf("%s %s joined to net %s%s, but the schematic does not connect %s", strings.Join(open, ", "), isAre(len(open)), nets[0], where, itThem(len(open)))})
		}
	}

	for i := range nl.Nets {
		n := &nl.Nets[i]
		gs := l.groups(all, n)
		if len(gs) < 2 {
			continue
		}
		var parts, pins []string
		for _, g := range gs {
			parts = append(parts, strings.Join(refs(g.pins), "+"))
			pins = append(pins, refs(g.pins)...)
		}
		out = append(out, Check{Kind: CheckMissing, Nets: []string{n.Name}, Pins: pins,
			Message: fmt.Sprintf("Net %s is not complete: %s still need connecting", n.Name, strings.Join(parts, " | "))})
	}
	out = append(out, l.unreachable()...)

	for _, p := range l.parts {
		if p.p.Mode != model.PlaceSeated {
			continue
		}
		for _, pp := range p.pins {
			if _, ok := l.holes[pp.At]; !ok {
				ref := p.in.Designator + "." + pp.Pin
				out = append(out, Check{Kind: CheckUnseated, Pins: []string{ref}, Message: ref + " is not in a hole; place the part again"})
			}
		}
	}
	for i := range l.s.Instances {
		if in := &l.s.Instances[i]; l.byID[in.ID] == nil {
			out = append(out, Check{Kind: CheckUnplaced, Message: in.Designator + " is not placed yet"})
		}
	}
	return out
}

// sharedStrip names the strip where pins of a set meet, if it is only one.
func (l *Layout) sharedStrip(strips []string) string {
	var names []string
	for _, s := range strips {
		n := 0
		for _, h := range l.strip[s] {
			if _, ok := l.pinAt[h.at]; ok {
				n++
			}
		}
		if n > 1 {
			names = append(names, StripName(s))
		}
	}
	if len(names) == 0 {
		return ""
	}
	return " in " + strings.Join(names, ", ")
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func itThem(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

// unreachable finds pins that need a cable but whose strips have no hole for one.
func (l *Layout) unreachable() []Check {
	var out []Check
	bare := l.connect(false)
	strips := l.stripsByRoot(bare)
	for i := range l.netlist().Nets {
		n := &l.nl.Nets[i]
		gs := l.groups(bare, n)
		if len(gs) < 2 {
			continue
		}
		for _, g := range gs {
			if l.reachable(g, strips[g.root]) {
				continue
			}
			var pins []string
			for _, p := range g.pins {
				if l.byID[p.InstanceID].p.Mode == model.PlaceSeated {
					pins = append(pins, p.Ref())
				}
			}
			out = append(out, Check{Kind: CheckUnreachable, Nets: []string{n.Name}, Pins: pins,
				Message: fmt.Sprintf("%s (net %s) needs a cable but has no reachable free hole; shift the part or use another pin", strings.Join(pins, ", "), n.Name)})
		}
	}
	return out
}

func (l *Layout) reachable(g group, strips []string) bool {
	for _, p := range g.pins {
		if l.byID[p.InstanceID].p.Mode == model.PlaceOffBoard {
			return true
		}
	}
	for _, s := range strips {
		if l.freeHole(s) {
			return true
		}
		for _, h := range l.strip[s] {
			if _, ok := l.endAt[h.at]; ok {
				return true
			}
		}
	}
	return false
}

// SeatPin is what a placement would do to one pin.
type SeatPin struct {
	Pin       string `json:"pin"`
	Label     string `json:"label"`
	X         int    `json:"x"`
	Y         int    `json:"y"`
	Hole      string `json:"hole,omitempty"`
	Problem   string `json:"problem,omitempty"`
	Reachable bool   `json:"reachable"` // a cable can still reach the pin's strip
	Used      bool   `json:"used"`      // the schematic connects this pin
}

// SeatPreview is the answer to "what if this part went there".
type SeatPreview struct {
	OK    bool          `json:"ok"`
	Error string        `json:"error,omitempty"`
	Pins  []SeatPin     `json:"pins"`
	Body  []model.Point `json:"body,omitempty"`
}

// Preview evaluates a placement without applying it.
func (l *Layout) Preview(pl model.Placement) SeatPreview {
	out := SeatPreview{OK: true, Pins: []SeatPin{}}
	err := l.CheckPlacement(pl)
	bad := ""
	if err != nil {
		out.OK, out.Error = false, err.Error()
		if pe, ok := err.(*PlacementError); ok {
			bad = pe.Pin
		}
	}
	in, _ := l.s.Instance(pl.Instance)
	if in == nil {
		return out
	}
	// the same snapshot with the part moved there
	s := *l.s
	s.Placements = append([]model.Placement(nil), l.s.Placements...)
	if _, i := s.Placement(pl.Instance); i >= 0 {
		s.Placements[i] = pl
	} else {
		s.Placements = append(s.Placements, pl)
	}
	after := New(&s, l.types)
	p := after.byID[in.ID]
	if p.body != nil {
		out.Body = p.body.corners()
	}
	for _, pp := range p.pins {
		sp := SeatPin{Pin: pp.Pin, Label: pp.Pin, X: pp.At.X, Y: pp.At.Y, Used: l.netlist().NetOf(in.ID, pp.Pin) != ""}
		if def, ok := pinDef(p.t, pp.Pin); ok {
			sp.Label = def.Label
		}
		if h, ok := after.holes[pp.At]; ok && pl.Mode == model.PlaceSeated {
			sp.Hole = h.ref()
			sp.Reachable = after.freeHole(h.strip)
		} else {
			sp.Reachable = pl.Mode == model.PlaceOffBoard
		}
		if pp.Pin == bad {
			sp.Problem = err.Error()
		} else if pl.Mode == model.PlaceSeated && sp.Hole == "" {
			sp.Problem = "no hole"
		}
		out.Pins = append(out.Pins, sp)
	}
	return out
}

func pinDef(t *library.ComponentType, id string) (*library.Pin, bool) {
	if t == nil {
		return nil, false
	}
	return t.Pin(id)
}
