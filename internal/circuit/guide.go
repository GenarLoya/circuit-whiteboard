package circuit

import (
	"fmt"
	"sort"
	"strings"

	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

// Step kinds.
const (
	StepGround = "ground"
	StepPower  = "power"
	StepSignal = "signal"
)

// GuideEnd is one endpoint of a wiring step.
type GuideEnd struct {
	Component string `json:"component"`
	TypeName  string `json:"typeName"`
	Pin       string `json:"pin"`
	Label     string `json:"label"`
}

// Step is one wiring instruction.
type Step struct {
	N      int      `json:"n"`
	Kind   string   `json:"kind"`
	Text   string   `json:"text"`
	WireID string   `json:"wireId"`
	From   GuideEnd `json:"from"`
	To     GuideEnd `json:"to"`
	Color  string   `json:"color,omitempty"`
	Label  string   `json:"label,omitempty"`
}

// Guide produces ordered, human-readable wiring steps: ground first, then
// power, then signals ordered by microcontroller pin.
func Guide(s *model.Snapshot, types Types) []Step {
	type item struct {
		step     Step
		rank     int
		mcuOrder int
		key      string
	}
	inst := map[string]*model.Instance{}
	for i := range s.Instances {
		inst[s.Instances[i].ID] = &s.Instances[i]
	}
	type endInfo struct {
		end   GuideEnd
		role  string
		isMCU bool
		order int
	}
	info := func(e model.Endpoint) endInfo {
		in := inst[e.Instance]
		if in == nil {
			return endInfo{end: GuideEnd{Component: e.Instance, Pin: e.Pin, Label: e.Pin}, order: 1 << 20}
		}
		ei := endInfo{end: GuideEnd{Component: in.Designator, Pin: e.Pin, Label: e.Pin}, order: 1 << 20}
		if t, ok := types.Get(in.TypeID); ok {
			ei.end.TypeName = t.Name
			if v := value(t, in); v != "" && t.Category != library.CategoryMicrocontroller {
				ei.end.TypeName += " " + v
			}
			ei.isMCU = t.Category == library.CategoryMicrocontroller
			for i, p := range t.Pins {
				if p.ID == e.Pin {
					ei.end.Label, ei.role, ei.order = p.Label, p.Role, i
				}
			}
		}
		return ei
	}
	items := make([]item, 0, len(s.Wires))
	for _, w := range s.Wires {
		a, b := info(w.A), info(w.B)
		if !a.isMCU && b.isMCU {
			a, b = b, a
		}
		kind, rank := StepSignal, 2
		switch {
		case a.role == library.RoleGround || b.role == library.RoleGround:
			kind, rank = StepGround, 0
		case isPowerRole(a.role) || isPowerRole(b.role):
			kind, rank = StepPower, 1
		}
		st := Step{Kind: kind, WireID: w.ID, From: a.end, To: b.end, Color: w.Color, Label: w.Label}
		st.Text = fmt.Sprintf("Connect %s to %s", endText(a.end), endText(b.end))
		var extra []string
		if w.Color != "" {
			extra = append(extra, ColorName(w.Color)+" wire")
		}
		if w.Label != "" {
			extra = append(extra, "label "+w.Label)
		}
		if len(extra) > 0 {
			st.Text += " (" + strings.Join(extra, ", ") + ")"
		}
		mo := 1 << 20
		if a.isMCU {
			mo = a.order
		}
		items = append(items, item{step: st, rank: rank, mcuOrder: mo, key: a.end.Component + "." + a.end.Pin + ">" + b.end.Component})
	}
	sort.SliceStable(items, func(i, j int) bool {
		x, y := items[i], items[j]
		if x.rank != y.rank {
			return x.rank < y.rank
		}
		if x.mcuOrder != y.mcuOrder {
			return x.mcuOrder < y.mcuOrder
		}
		if x.step.From.Component != y.step.From.Component {
			return lessDesignator(x.step.From.Component, y.step.From.Component)
		}
		return x.key < y.key
	})
	out := make([]Step, len(items))
	for i, it := range items {
		it.step.N = i + 1
		out[i] = it.step
	}
	return out
}

// ColorName returns a human name for the editor's wire palette colors.
func ColorName(c string) string {
	names := map[string]string{"#ef4444": "red", "#111827": "black", "#f97316": "orange", "#facc15": "yellow",
		"#22c55e": "green", "#3b82f6": "blue", "#a855f7": "purple", "#f8fafc": "white"}
	if n, ok := names[strings.ToLower(c)]; ok {
		return n
	}
	return c
}

func endText(e GuideEnd) string {
	label := e.Label
	if len(label) <= 2 && label == e.Pin && strings.Trim(label, "0123456789") == "" {
		label = "pin " + label
	}
	if e.TypeName == "" {
		return e.Component + " " + label
	}
	return fmt.Sprintf("%s (%s) %s", e.Component, e.TypeName, label)
}

// GuideText renders steps as numbered lines.
func GuideText(steps []Step) string {
	if len(steps) == 0 {
		return "No wires yet.\n"
	}
	var b strings.Builder
	last := ""
	for _, st := range steps {
		if st.Kind != last {
			fmt.Fprintf(&b, "%s:\n", map[string]string{StepGround: "Ground", StepPower: "Power", StepSignal: "Signals"}[st.Kind])
			last = st.Kind
		}
		fmt.Fprintf(&b, "  %d. %s\n", st.N, st.Text)
	}
	return b.String()
}
