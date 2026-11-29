// Package circuit derives nets, microcontroller pin maps, electrical warnings,
// wiring guides and automatic layouts from a workspace snapshot. All
// functions are pure.
package circuit

import (
	"fmt"
	"sort"
	"strings"

	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

// Types resolves component types.
type Types interface {
	Get(id string) (*library.ComponentType, bool)
}

// NetPin is one pin on a net.
type NetPin struct {
	Component  string   `json:"component"` // designator
	InstanceID string   `json:"instanceId"`
	Pin        string   `json:"pin"`
	Label      string   `json:"label"`
	Role       string   `json:"role"`
	Caps       []string `json:"caps,omitempty"`
	Voltage    float64  `json:"voltage,omitempty"`
	Type       string   `json:"type"`
	TypeName   string   `json:"typeName"`
}

// Ref returns "U1.GPIO4".
func (p NetPin) Ref() string { return p.Component + "." + p.Pin }

// Net is a set of electrically connected pins.
type Net struct {
	Name  string   `json:"name"`
	Pins  []NetPin `json:"pins"`
	Wires []string `json:"wires"`
}

// Via describes a two-terminal passive part between an MCU pin and the parts
// beyond it (e.g. GPIO2 → R1 → LED anode).
type Via struct {
	Component string   `json:"component"`
	TypeName  string   `json:"typeName"`
	Value     string   `json:"value,omitempty"`
	Net       string   `json:"net"`
	Pins      []NetPin `json:"pins"` // pins on the far side
}

// MCUPin is one connected pin of a microcontroller.
type MCUPin struct {
	Pin         string   `json:"pin"`
	Label       string   `json:"label"`
	Role        string   `json:"role"`
	Caps        []string `json:"caps,omitempty"`
	Voltage     float64  `json:"voltage,omitempty"`
	Net         string   `json:"net"`
	Connections []NetPin `json:"connections"`
	Via         []Via    `json:"via,omitempty"`
}

// MCUPinMap lists the connected pins of one microcontroller.
type MCUPinMap struct {
	Component string   `json:"component"`
	Type      string   `json:"type"`
	TypeName  string   `json:"typeName"`
	Pins      []MCUPin `json:"pins"`
}

// ComponentInfo summarises an instance.
type ComponentInfo struct {
	Component string            `json:"component"`
	ID        string            `json:"id"`
	Type      string            `json:"type"`
	TypeName  string            `json:"typeName"`
	Category  string            `json:"category"`
	Props     map[string]string `json:"props,omitempty"`
}

// Netlist is the derived connectivity of a workspace.
type Netlist struct {
	Revision         int64           `json:"revision"`
	Components       []ComponentInfo `json:"components"`
	Nets             []Net           `json:"nets"`
	Microcontrollers []MCUPinMap     `json:"microcontrollers"`

	byPin map[string]int // "instID.pin" -> net index
}

// NetOf returns the net name of a pin ("" if unconnected).
func (n *Netlist) NetOf(instanceID, pin string) string {
	if i, ok := n.byPin[instanceID+"."+pin]; ok {
		return n.Nets[i].Name
	}
	return ""
}

type uf struct{ parent map[string]string }

func (u *uf) find(x string) string {
	if _, ok := u.parent[x]; !ok {
		u.parent[x] = x
	}
	for u.parent[x] != x {
		u.parent[x] = u.parent[u.parent[x]]
		x = u.parent[x]
	}
	return x
}
func (u *uf) union(a, b string) { u.parent[u.find(a)] = u.find(b) }

// value returns the main property value of a part, e.g. "220Ω".
func value(t *library.ComponentType, in *model.Instance) string {
	for _, k := range []string{"resistance", "capacitance", "color", "voltage"} {
		if v := in.Props[k]; v != "" {
			if _, ok := t.Prop(k); ok {
				return v
			}
		}
	}
	return ""
}

// Build derives the netlist.
func Build(s *model.Snapshot, types Types) *Netlist {
	nl := &Netlist{Revision: s.Revision, Components: []ComponentInfo{}, Nets: []Net{}, Microcontrollers: []MCUPinMap{},
		byPin: map[string]int{}}
	inst := map[string]*model.Instance{}
	typ := map[string]*library.ComponentType{}
	for i := range s.Instances {
		in := &s.Instances[i]
		inst[in.ID] = in
		if t, ok := types.Get(in.TypeID); ok {
			typ[in.ID] = t
		}
	}
	sorted := append([]model.Instance(nil), s.Instances...)
	sort.Slice(sorted, func(i, j int) bool { return lessDesignator(sorted[i].Designator, sorted[j].Designator) })
	for _, in := range sorted {
		ci := ComponentInfo{Component: in.Designator, ID: in.ID, Type: in.TypeID, Props: in.Props}
		if t := typ[in.ID]; t != nil {
			ci.TypeName, ci.Category = t.Name, t.Category
		}
		nl.Components = append(nl.Components, ci)
	}

	u := &uf{parent: map[string]string{}}
	wired := map[string]bool{}
	for _, w := range s.Wires {
		a, b := w.A.String(), w.B.String()
		wired[a], wired[b] = true, true
		u.union(a, b)
	}
	// internal nets: union all sibling pins of instances with any wired pin
	for id, t := range typ {
		groups := map[string][]string{}
		for _, p := range t.Pins {
			if p.InternalNet != "" {
				groups[p.InternalNet] = append(groups[p.InternalNet], id+"."+p.ID)
			}
		}
		for _, g := range groups {
			for _, k := range g[1:] {
				u.union(g[0], k)
			}
		}
	}

	pinInfo := func(key string) (NetPin, bool) {
		id, pid, _ := strings.Cut(key, ".")
		in, t := inst[id], typ[id]
		if in == nil {
			return NetPin{}, false
		}
		np := NetPin{Component: in.Designator, InstanceID: id, Pin: pid, Label: pid, Type: in.TypeID}
		if t != nil {
			np.TypeName = t.Name
			if p, ok := t.Pin(pid); ok {
				np.Label, np.Role, np.Caps, np.Voltage = p.Label, p.Role, p.Caps, p.Voltage
			}
		}
		return np, true
	}

	groups := map[string]*Net{}
	var roots []string
	for key := range wired {
		r := u.find(key)
		n, ok := groups[r]
		if !ok {
			n = &Net{}
			groups[r] = n
			roots = append(roots, r)
		}
		if np, ok := pinInfo(key); ok {
			n.Pins = append(n.Pins, np)
		}
	}
	for _, w := range s.Wires {
		if n := groups[u.find(w.A.String())]; n != nil {
			n.Wires = append(n.Wires, w.ID)
		}
	}
	for _, n := range groups {
		sort.Slice(n.Pins, func(i, j int) bool {
			if n.Pins[i].Component != n.Pins[j].Component {
				return lessDesignator(n.Pins[i].Component, n.Pins[j].Component)
			}
			return n.Pins[i].Pin < n.Pins[j].Pin
		})
	}
	// deterministic order: by first pin
	sort.Slice(roots, func(i, j int) bool {
		a, b := groups[roots[i]].Pins, groups[roots[j]].Pins
		if len(a) == 0 || len(b) == 0 {
			return len(a) > len(b)
		}
		if a[0].Component != b[0].Component {
			return lessDesignator(a[0].Component, b[0].Component)
		}
		return a[0].Pin < b[0].Pin
	})
	labels := map[string]string{}
	for _, w := range s.Wires {
		if w.Label != "" {
			labels[u.find(w.A.String())] = w.Label
		}
	}
	used := map[string]int{}
	unique := func(name string) string {
		used[name]++
		if used[name] == 1 {
			return name
		}
		return fmt.Sprintf("%s_%d", name, used[name])
	}
	auto := 0
	for _, r := range roots {
		n := groups[r]
		name := netName(n, labels[r])
		if name == "" {
			auto++
			name = fmt.Sprintf("N%03d", auto)
		}
		n.Name = unique(name)
		nl.Nets = append(nl.Nets, *n)
	}
	for i, n := range nl.Nets {
		for _, p := range n.Pins {
			nl.byPin[p.InstanceID+"."+p.Pin] = i
		}
	}
	// unwired internal-net siblings also resolve to the net
	for id, t := range typ {
		for _, p := range t.Pins {
			key := id + "." + p.ID
			if _, ok := nl.byPin[key]; ok || p.InternalNet == "" {
				continue
			}
			r := u.find(key)
			for i, root := range roots {
				if root == r {
					nl.byPin[key] = i
				}
			}
		}
	}

	// MCU pin maps
	for _, in := range sorted {
		t := typ[in.ID]
		if t == nil || t.Category != library.CategoryMicrocontroller {
			continue
		}
		m := MCUPinMap{Component: in.Designator, Type: t.ID, TypeName: t.Name, Pins: []MCUPin{}}
		for _, p := range t.Pins {
			key := in.ID + "." + p.ID
			if !wired[key] {
				continue
			}
			ni := nl.byPin[key]
			net := nl.Nets[ni]
			mp := MCUPin{Pin: p.ID, Label: p.Label, Role: p.Role, Caps: p.Caps, Voltage: p.Voltage, Net: net.Name, Connections: []NetPin{}}
			for _, o := range net.Pins {
				if o.InstanceID == in.ID {
					continue
				}
				mp.Connections = append(mp.Connections, o)
				ot := typ[o.InstanceID]
				if ot == nil || !isTwoTerminal(ot) || p.Role == library.RoleGround || isPowerRole(p.Role) {
					continue
				}
				// follow through the passive to its other terminal
				var far string
				for _, op := range ot.Pins {
					if op.ID != o.Pin {
						far = o.InstanceID + "." + op.ID
					}
				}
				fi, ok := nl.byPin[far]
				if !ok {
					continue
				}
				v := Via{Component: o.Component, TypeName: ot.Name, Value: value(ot, inst[o.InstanceID]), Net: nl.Nets[fi].Name}
				for _, fp := range nl.Nets[fi].Pins {
					if fp.InstanceID != o.InstanceID {
						v.Pins = append(v.Pins, fp)
					}
				}
				mp.Via = append(mp.Via, v)
			}
			m.Pins = append(m.Pins, mp)
		}
		nl.Microcontrollers = append(nl.Microcontrollers, m)
	}
	return nl
}

func isTwoTerminal(t *library.ComponentType) bool {
	if len(t.Pins) != 2 {
		return false
	}
	return t.Pins[0].Role == library.RolePassive && t.Pins[1].Role == library.RolePassive
}

func isPowerRole(r string) bool { return r == library.RolePowerIn || r == library.RolePowerOut }

func netName(n *Net, label string) string {
	var powerOut, powerIn *NetPin
	for i := range n.Pins {
		p := &n.Pins[i]
		switch p.Role {
		case library.RoleGround:
			return "GND"
		case library.RolePowerOut:
			if powerOut == nil {
				powerOut = p
			}
		case library.RolePowerIn:
			if powerIn == nil {
				powerIn = p
			}
		}
	}
	supply := powerOut
	if supply == nil {
		supply = powerIn
	}
	if supply != nil {
		switch {
		case supply.Voltage == 3.3:
			return "3V3"
		case supply.Voltage == 5:
			return "5V"
		case supply.Voltage > 0:
			return strings.ReplaceAll(fmt.Sprintf("%gV", supply.Voltage), ".", "V")
		}
		if label != "" {
			return label
		}
		return strings.ToUpper(firstWord(supply.Label))
	}
	return label
}

func firstWord(s string) string {
	if i := strings.IndexAny(s, " ("); i > 0 {
		return s[:i]
	}
	return s
}

// lessDesignator orders U2 before U10.
func lessDesignator(a, b string) bool {
	pa, na := splitDesignator(a)
	pb, nb := splitDesignator(b)
	if pa != pb {
		return pa < pb
	}
	if na != nb {
		return na < nb
	}
	return a < b
}

func splitDesignator(d string) (string, int) {
	i := len(d)
	for i > 0 && d[i-1] >= '0' && d[i-1] <= '9' {
		i--
	}
	n := 0
	fmt.Sscanf(d[i:], "%d", &n)
	return d[:i], n
}

// Text renders the netlist for humans and agents.
func (n *Netlist) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Revision %d — %d components, %d nets\n", n.Revision, len(n.Components), len(n.Nets))
	b.WriteString("\nComponents:\n")
	for _, c := range n.Components {
		fmt.Fprintf(&b, "  %s: %s (%s)", c.Component, c.TypeName, c.Type)
		if len(c.Props) > 0 {
			keys := make([]string, 0, len(c.Props))
			for k := range c.Props {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			var kv []string
			for _, k := range keys {
				kv = append(kv, k+"="+c.Props[k])
			}
			fmt.Fprintf(&b, " [%s]", strings.Join(kv, ", "))
		}
		b.WriteString("\n")
	}
	for _, m := range n.Microcontrollers {
		fmt.Fprintf(&b, "\nPin map for %s (%s):\n", m.Component, m.TypeName)
		if len(m.Pins) == 0 {
			b.WriteString("  (no pins connected)\n")
		}
		for _, p := range m.Pins {
			fmt.Fprintf(&b, "  %s", p.Pin)
			if p.Label != p.Pin {
				fmt.Fprintf(&b, " \"%s\"", p.Label)
			}
			if len(p.Caps) > 0 {
				fmt.Fprintf(&b, " [%s]", strings.Join(p.Caps, ", "))
			}
			fmt.Fprintf(&b, " — net %s:", p.Net)
			var parts []string
			for _, c := range p.Connections {
				parts = append(parts, fmt.Sprintf("%s %s (%s)", c.Ref(), c.Label, c.TypeName))
			}
			b.WriteString(" " + strings.Join(parts, ", "))
			for _, v := range p.Via {
				var far []string
				for _, fp := range v.Pins {
					far = append(far, fmt.Sprintf("%s %s (%s)", fp.Ref(), fp.Label, fp.TypeName))
				}
				val := ""
				if v.Value != "" {
					val = " " + v.Value
				}
				fmt.Fprintf(&b, "; through %s (%s%s) to %s", v.Component, v.TypeName, val, strings.Join(far, ", "))
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\nNets:\n")
	for _, net := range n.Nets {
		var refs []string
		for _, p := range net.Pins {
			refs = append(refs, p.Ref())
		}
		fmt.Fprintf(&b, "  %s: %s\n", net.Name, strings.Join(refs, ", "))
	}
	return b.String()
}
