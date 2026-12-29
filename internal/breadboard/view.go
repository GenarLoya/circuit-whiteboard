package breadboard

import (
	"encoding/csv"
	"fmt"
	"math"
	"sort"
	"strings"

	"circuitwb/internal/circuit"
	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

// Segment is one straight stretch of a cable.
type Segment struct {
	MM         float64 `json:"mm"` // the length that counts
	Calculated float64 `json:"calculatedMm"`
	Measured   bool    `json:"measured"` // typed by a user
}

// CableView is a cable with everything derived from the layout.
type CableView struct {
	model.Cable
	From      string        `json:"from"` // "BB1.a12", "M1.1"
	To        string        `json:"to"`
	Net       string        `json:"net,omitempty"`
	Points    []model.Point `json:"points"`
	Segments  []Segment     `json:"segments"`
	PathMM    float64       `json:"pathMm"`
	LengthMM  int           `json:"lengthMm"` // what to cut
	Estimated bool          `json:"estimated"`
	Over      []string      `json:"over,omitempty"`
}

// PinView is a pin of a placed part.
type PinView struct {
	Pin   string `json:"pin"`
	Label string `json:"label"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
	Net   string `json:"net,omitempty"`
	Hole  string `json:"hole,omitempty"`
}

// PartView is a placed part.
type PartView struct {
	model.Placement
	Designator string        `json:"designator"`
	Name       string        `json:"name"`
	Color      string        `json:"color,omitempty"`
	ToScale    bool          `json:"toScale"`
	Flexible   bool          `json:"flexible"` // two leads placed separately
	Pins       []PinView     `json:"pins"`
	Body       []model.Point `json:"body,omitempty"`
}

// Unplaced is a schematic part that is not on the layout yet.
type Unplaced struct {
	Instance   string `json:"instance"`
	Designator string `json:"designator"`
	Name       string `json:"name"`
	Color      string `json:"color,omitempty"`
	CanSeat    bool   `json:"canSeat"`
	Rail       bool   `json:"rail"`
	LeadSpan   int    `json:"leadSpan,omitempty"` // default span of flexible leads
}

// View is the derived breadboard layout of a revision.
type View struct {
	Revision  int64             `json:"revision"`
	Boards    []model.Board     `json:"boards"`
	Parts     []PartView        `json:"placements"`
	Unplaced  []Unplaced        `json:"unplaced"`
	Cables    []CableView       `json:"cables"`
	Crossings []Crossing        `json:"crossings"`
	Checks    []Check           `json:"checks"`
	Cutting   model.Cutting     `json:"cutting"`
	StripNets map[string]string `json:"stripNets"` // "BB1:a-e12" -> net
}

// Derive computes the view of a snapshot.
func Derive(s *model.Snapshot, types circuit.Types) *View {
	l := New(s, types)
	v := &View{Revision: s.Revision, Boards: append([]model.Board{}, s.Boards...), Parts: []PartView{}, Unplaced: []Unplaced{},
		Cables: []CableView{}, Cutting: s.Cutting, StripNets: map[string]string{}}
	nl := l.netlist()
	for _, p := range l.parts {
		pv := PartView{Placement: *p.p, Designator: p.in.Designator, Name: p.in.TypeID, ToScale: p.toScale, Pins: []PinView{}}
		if p.t != nil {
			pv.Name, pv.Color = p.t.Name, p.t.Color
			pv.Flexible = p.t.Footprint != nil && p.t.Footprint.Leads != nil
		}
		for _, pp := range p.pins {
			pin := PinView{Pin: pp.Pin, Label: pp.Pin, X: pp.At.X, Y: pp.At.Y, Net: nl.NetOf(p.in.ID, pp.Pin)}
			if d, ok := pinDef(p.t, pp.Pin); ok {
				pin.Label = d.Label
			}
			if h, ok := l.holes[pp.At]; ok {
				pin.Hole = h.ref()
			}
			pv.Pins = append(pv.Pins, pin)
		}
		if p.body != nil {
			pv.Body = p.body.corners()
		}
		v.Parts = append(v.Parts, pv)
	}
	for i := range s.Instances {
		in := &s.Instances[i]
		if l.byID[in.ID] != nil {
			continue
		}
		u := Unplaced{Instance: in.ID, Designator: in.Designator, Name: in.TypeID, Rail: in.TypeID == RailType}
		if t, ok := types.Get(in.TypeID); ok {
			u.Name, u.Color, u.CanSeat = t.Name, t.Color, CanSeat(t)
			u.LeadSpan = DefaultSpan(t)
		}
		v.Unplaced = append(v.Unplaced, u)
	}

	d := l.connect(true)
	nets := l.rootNets(d)
	for id := range l.strip {
		if n := nets[d.find(stripKey(id))]; n != "" {
			v.StripNets[id] = n
		}
	}
	routes := l.Routes()
	for i := range s.Cables {
		cv := l.cableView(&s.Cables[i], routes[i])
		if k, ok := l.endKey(cv.A); ok {
			cv.Net = nets[d.find(k)]
		}
		v.Cables = append(v.Cables, cv)
	}
	v.Crossings = crossings(s.Cables, routes)
	v.Checks = l.Checks()
	for _, c := range v.Cables {
		if len(c.Points) == 0 {
			v.Checks = append(v.Checks, Check{Kind: CheckUnseated, Cables: []int{c.Number},
				Message: fmt.Sprintf("Cable %d ends at a pin that no longer exists; remove it or move its end", c.Number)})
		}
		if len(c.Over) > 0 {
			v.Checks = append(v.Checks, Check{Kind: CheckOverPart, Cables: []int{c.Number},
				Message: fmt.Sprintf("Cable %d passes over %s", c.Number, strings.Join(c.Over, ", "))})
		}
	}
	return v
}

// DefaultSpan is a comfortable distance between flexible leads.
func DefaultSpan(t *library.ComponentType) int {
	if t.Footprint == nil || t.Footprint.Leads == nil {
		return 0
	}
	body := int(math.Ceil(t.Footprint.Body.Width/PitchMM)) + 1
	return min(max(body, t.Footprint.Leads.Min), t.Footprint.Leads.Max)
}

// rootNets names each connected set after the first net found in it.
func (l *Layout) rootNets(d dsu) map[string]string {
	out := map[string]string{}
	for i := range l.netlist().Nets {
		n := &l.nl.Nets[i]
		for _, p := range n.Pins {
			if l.placed(p) {
				if r := d.find(pinKey(p.InstanceID, p.Pin)); out[r] == "" {
					out[r] = n.Name
				}
			}
		}
	}
	return out
}

func (l *Layout) cableView(c *model.Cable, rt Route) CableView {
	cv := CableView{Cable: c.Clone(), From: l.EndRef(c.A), To: l.EndRef(c.B), Points: rt.Points, Segments: []Segment{}, Over: rt.Over}
	if cv.Points == nil {
		cv.Points = []model.Point{}
	}
	for i := 1; i < len(cv.Points); i++ {
		a, b := cv.Points[i-1], cv.Points[i]
		s := Segment{Calculated: math.Hypot(b.X-a.X, b.Y-a.Y) * PitchMM}
		s.MM = s.Calculated
		if i-1 < len(c.Measured) && c.Measured[i-1] > 0 {
			s.MM, s.Measured = c.Measured[i-1], true
		}
		cv.PathMM += s.MM
		cv.Segments = append(cv.Segments, s)
	}
	cv.PathMM = math.Round(cv.PathMM*100) / 100
	cv.LengthMM = CutLength(cv.PathMM, l.s.Cutting)
	if c.Cut {
		cv.LengthMM = c.CutMM
	}
	loose := func(e model.CableEnd, seg int) bool {
		p := l.byID[e.Instance]
		return p != nil && !p.toScale && len(cv.Segments) > 0 && !cv.Segments[seg].Measured
	}
	cv.Estimated = loose(c.A, 0) || loose(c.B, len(cv.Segments)-1)
	return cv
}

// CutLength adds two tips and the slack to a path and rounds up to whole mm.
func CutLength(pathMM float64, c model.Cutting) int {
	return int(math.Ceil(pathMM + 2*c.TipMM + c.SlackMM - 1e-6))
}

// Row is one line of the cut list.
type Row struct {
	Number    int    `json:"number"`
	ID        string `json:"id"`
	Color     string `json:"color"`
	Label     string `json:"label,omitempty"`
	From      string `json:"from"`
	To        string `json:"to"`
	Net       string `json:"net,omitempty"`
	LengthMM  int    `json:"lengthMm"`
	Estimated bool   `json:"estimated"`
	Cut       bool   `json:"cut"`
}

// Total sums the cables of one color.
type Total struct {
	Color       string `json:"color"`
	Cables      int    `json:"cables"`
	TotalMM     int    `json:"totalMm"`
	RemainingMM int    `json:"remainingMm"` // not marked as cut yet
}

// CutList tells what to cut.
type CutList struct {
	Revision    int64         `json:"revision"`
	Cutting     model.Cutting `json:"cutting"`
	Rows        []Row         `json:"rows"`
	Colors      []Total       `json:"colors"`
	TotalMM     int           `json:"totalMm"`
	RemainingMM int           `json:"remainingMm"`
}

// CutList builds the cut list of a view, ordered by cable number.
func (v *View) CutList() *CutList {
	cl := &CutList{Revision: v.Revision, Cutting: v.Cutting, Rows: []Row{}, Colors: []Total{}}
	for _, c := range v.Cables {
		cl.Rows = append(cl.Rows, Row{c.Number, c.ID, c.Color, c.Label, c.From, c.To, c.Net, c.LengthMM, c.Estimated, c.Cut})
	}
	sort.Slice(cl.Rows, func(i, j int) bool { return cl.Rows[i].Number < cl.Rows[j].Number })
	idx := map[string]int{}
	for _, r := range cl.Rows {
		i, ok := idx[r.Color]
		if !ok {
			i = len(cl.Colors)
			idx[r.Color] = i
			cl.Colors = append(cl.Colors, Total{Color: r.Color})
		}
		t := &cl.Colors[i]
		t.Cables++
		t.TotalMM += r.LengthMM
		cl.TotalMM += r.LengthMM
		if !r.Cut {
			t.RemainingMM += r.LengthMM
			cl.RemainingMM += r.LengthMM
		}
	}
	return cl
}

// ColorName names the colors the app offers; others are returned as they are.
func ColorName(c string) string {
	if c == "" {
		return "no color"
	}
	if n := circuit.ColorName(c); n != "" {
		return n
	}
	return c
}

// CSV renders the rows for a spreadsheet.
func (cl *CutList) CSV() string {
	var b strings.Builder
	w := csv.NewWriter(&b)
	w.Write([]string{"number", "color", "from", "to", "net", "label", "length_mm", "estimated", "cut"})
	yes := map[bool]string{true: "yes", false: "no"}
	for _, r := range cl.Rows {
		w.Write([]string{fmt.Sprint(r.Number), cell(ColorName(r.Color)), cell(r.From), cell(r.To), cell(r.Net), cell(r.Label),
			fmt.Sprint(r.LengthMM), yes[r.Estimated], yes[r.Cut]})
	}
	w.Flush()
	return b.String()
}

// cell keeps user text from being read as a formula by spreadsheets.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// Text renders the cut list for people and agents.
func (cl *CutList) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Cut list at revision %d (tips %g mm each, slack %g mm)\n", cl.Revision, cl.Cutting.TipMM, cl.Cutting.SlackMM)
	if len(cl.Rows) == 0 {
		b.WriteString("  no cables yet\n")
	}
	for _, r := range cl.Rows {
		fmt.Fprintf(&b, "  %d. %d mm %s: %s to %s", r.Number, r.LengthMM, ColorName(r.Color), r.From, r.To)
		if r.Net != "" {
			fmt.Fprintf(&b, " (net %s)", r.Net)
		}
		if r.Estimated {
			b.WriteString(" [estimated: measure before cutting]")
		}
		if r.Cut {
			b.WriteString(" [already cut]")
		}
		b.WriteString("\n")
	}
	for _, t := range cl.Colors {
		fmt.Fprintf(&b, "Total %s: %d mm in %d cables, %d mm still to cut\n", ColorName(t.Color), t.TotalMM, t.Cables, t.RemainingMM)
	}
	fmt.Fprintf(&b, "Total: %d mm, %d mm still to cut\n", cl.TotalMM, cl.RemainingMM)
	return b.String()
}

// Text describes the layout for agents.
func (v *View) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Breadboard layout at revision %d (positions in hole pitches of 2.54 mm)\nBoards:\n", v.Revision)
	for _, bd := range v.Boards {
		fmt.Fprintf(&b, "  %s: %s points at (%d, %d)\n", bd.ID, bd.Kind, bd.X, bd.Y)
	}
	if len(v.Boards) == 0 {
		b.WriteString("  none\n")
	}
	b.WriteString("Parts:\n")
	for _, p := range v.Parts {
		fmt.Fprintf(&b, "  %s (%s) %s", p.Designator, p.Name, p.Mode)
		if p.Mode == model.PlaceRail {
			fmt.Fprintf(&b, " %s %s", p.Board, p.Side)
		}
		var pins []string
		for _, pin := range p.Pins {
			at := pin.Hole
			if at == "" {
				at = fmt.Sprintf("(%d, %d)", pin.X, pin.Y)
			}
			pins = append(pins, pin.Pin+"="+at)
		}
		fmt.Fprintf(&b, ": %s\n", strings.Join(pins, " "))
	}
	for _, u := range v.Unplaced {
		fmt.Fprintf(&b, "  %s (%s) not placed", u.Designator, u.Name)
		if !u.CanSeat && !u.Rail {
			b.WriteString(", off-board only")
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "Cables: %d, crossings: %d\n", len(v.Cables), len(v.Crossings))
	for _, c := range v.Cables {
		fmt.Fprintf(&b, "  %d [%s] %s to %s, %d mm\n", c.Number, c.ID, c.From, c.To, c.LengthMM)
	}
	b.WriteString("Checks:\n")
	for _, c := range v.Checks {
		fmt.Fprintf(&b, "  %s\n", c.Message)
	}
	if len(v.Checks) == 0 {
		b.WriteString("  all fine\n")
	}
	return b.String()
}
