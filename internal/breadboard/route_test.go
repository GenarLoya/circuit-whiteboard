package breadboard

import (
	"encoding/csv"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"circuitwb/internal/model"
)

func (w *world) view() *View { return Derive(w.s, w.types) }

func pathLen(pts []model.Point) float64 {
	sum := 0.0
	for i := 1; i < len(pts); i++ {
		sum += math.Hypot(pts[i].X-pts[i-1].X, pts[i].Y-pts[i-1].Y)
	}
	return sum
}

func square(t *testing.T, v *View) {
	t.Helper()
	for _, c := range v.Cables {
		for i := 1; i < len(c.Points); i++ {
			if c.Points[i].X != c.Points[i-1].X && c.Points[i].Y != c.Points[i-1].Y {
				t.Errorf("cable %d has a slanted segment: %v", c.Number, c.Points)
			}
		}
	}
}

func TestRouteAroundPart(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).part("U1", "ic-74hc595").seat("U1", "BB1.f20", 0).cable("BB1.e15", "BB1.e32")
	v := w.view()
	square(t, v)
	if c := v.Cables[0]; len(c.Over) != 0 || pathLen(c.Points) <= 17 {
		t.Fatalf("cable goes over the chip: %v", c.Points)
	}
}

func TestParallelCables(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).cable("BB1.c10", "BB1.c30").cable("BB1.c9", "BB1.c31")
	v := w.view()
	square(t, v)
	if len(v.Crossings) != 0 {
		t.Fatalf("crossings: %v", v.Crossings)
	}
	if c := v.Cables[1]; pathLen(c.Points) != 23 {
		t.Errorf("the outer cable should run half a pitch beside the inner one: %v", c.Points)
	}
}

func TestDetourInsteadOfCrossing(t *testing.T) {
	// cable 1 is a wall of 5 pitches; going around its end adds 6 pitches (15 mm)
	w := newWorld(t).board("BB1", "830", 0, 0).cable("BB1.j20", "BB1.e20").cable("BB1.h17", "BB1.h23")
	w.s.Cables[0].Fixed = true
	v := w.view()
	square(t, v)
	c := v.Cables[1]
	if len(v.Crossings) != 0 {
		t.Fatalf("crosses although a short detour exists: %v", c.Points)
	}
	if extra := (pathLen(c.Points) - 6) * PitchMM; extra <= 0 || extra > 50 {
		t.Errorf("detour of %.1f mm: %v", extra, c.Points)
	}
}

func TestCrossingWhenDetourIsTooLong(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).cable("BB1.top-3", "BB1.bottom-3").cable("BB1.c30", "BB1.c34")
	w.s.Cables[0].Fixed = true
	// a wall 60 pitches long between the ends
	w.s.Cables[0].A = model.CableEnd{X: 32, Y: 0}
	w.s.Cables[0].B = model.CableEnd{X: 32, Y: 19}
	w.s.Cables[0].Bends = []model.Point{{X: 32, Y: -30}, {X: 32.5, Y: -30}, {X: 32.5, Y: 50}, {X: 32, Y: 50}}
	v := w.view()
	if len(v.Crossings) == 0 {
		t.Fatal("expected a crossing")
	}
	if got := pathLen(v.Cables[1].Points); got != 4 {
		t.Errorf("should go straight across, length %g", got)
	}
}

func TestUnavoidableCrossing(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).cable("BB1.a20", "BB1.a22").cable("BB1.c21", "BB1.c40")
	w.s.Cables[0].Fixed = true // a closed ring around c21
	w.s.Cables[0].Bends = []model.Point{{X: 20, Y: 11.5}, {X: 22, Y: 11.5}, {X: 22, Y: 14.5}, {X: 20.5, Y: 14.5}, {X: 20.5, Y: 15}}
	v := w.view()
	if len(v.Crossings) != 1 || v.Crossings[0].Cables != [2]int{1, 2} {
		t.Fatalf("crossings: %+v", v.Crossings)
	}
}

func TestPassingOverPartIsReported(t *testing.T) {
	// a cable drawn by hand straight across a resistor
	w := newWorld(t).board("BB1", "830", 0, 0).part("R1", "resistor").leads("R1", "BB1.c10", "BB1.c16").cable("BB1.a13", "BB1.e13")
	w.s.Cables[0].Fixed = true
	v := w.view()
	found := false
	for _, c := range v.Checks {
		found = found || c.Kind == CheckOverPart && strings.Contains(c.Message, "R1")
	}
	if !found {
		t.Fatalf("not reported: %+v", v.Checks)
	}
}

func TestFixedBendsAndDeterminism(t *testing.T) {
	w := busy(t, 40)
	w.s.Cables[0].Fixed = true
	w.s.Cables[0].Bends = []model.Point{{X: 5, Y: 21}, {X: 9.5, Y: 22}}
	a := w.view()
	if got := a.Cables[0].Points[1:3]; !reflect.DeepEqual(got, w.s.Cables[0].Bends) {
		t.Fatalf("bends changed: %v", got)
	}
	for i := 0; i < 3; i++ {
		if b := w.view(); !reflect.DeepEqual(a.Cables, b.Cables) {
			t.Fatal("same layout, different routes")
		}
	}
}

// busy puts n cables on two 830 boards.
func busy(t testing.TB, n int) *world {
	w := newWorld(t).board("BB1", "830", 0, 0).board("BB2", "830", 0, 22).part("U1", "keyestudio-esp32-core").seat("U1", "BB1.i20", 0)
	l := w.l()
	free := func(b, row string, c int) bool { p, _ := l.FindHole(b, fmt.Sprintf("%s%d", row, c)); return l.free(p) }
	rows := "abcdefghij"
	for i := 0; len(w.s.Cables) < n; i++ {
		ra, rb := string(rows[i*7%10]), string(rows[i*3%10])
		ba, bb := "BB1", "BB1"
		if i%3 == 1 {
			ba, bb = "BB2", "BB2"
		} else if i%6 == 2 {
			bb = "BB2"
		}
		ca, cb := i*11%63+1, i*17%63+1
		if !free(ba, ra, ca) || !free(bb, rb, cb) || ba == bb && ra == rb && ca == cb {
			continue
		}
		w.cable(fmt.Sprintf("%s.%s%d", ba, ra, ca), fmt.Sprintf("%s.%s%d", bb, rb, cb))
		l = w.l()
	}
	return w
}

func BenchmarkRoute100Cables(b *testing.B) {
	w := busy(b, 100)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.l().Routes()
	}
}

func TestCutLengths(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).cable("BB1.c10", "BB1.c20").cable("BB1.a30", "BB1.f42")
	w.s.Cables[1].Fixed = true
	w.s.Cables[1].B = model.CableEnd{X: 40, Y: 10}
	w.s.Cables[1].Bends = []model.Point{{X: 40, Y: 15}}
	v := w.view()
	if c := v.Cables[0]; c.PathMM != 25.4 || c.LengthMM != 43 {
		t.Errorf("straight: path %g, cut %d", c.PathMM, c.LengthMM)
	}
	if c := v.Cables[1]; c.PathMM != 38.1 || c.LengthMM != 56 || len(c.Segments) != 2 {
		t.Errorf("one bend: path %g, cut %d", c.PathMM, c.LengthMM)
	}
	w.s.Cables[1].Measured = []float64{0, 112.7}
	if c := w.view().Cables[1]; c.LengthMM != 156 || !c.Segments[1].Measured || c.Segments[0].Measured {
		t.Errorf("measured: %+v", c.Segments)
	}
	w.s.Cutting.TipMM = 8
	if c := w.view().Cables[0]; c.LengthMM != 45 {
		t.Errorf("tip 8 mm: %d", c.LengthMM)
	}
}

func TestEstimatedLength(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).part("X1", "mystery").part("DS1", "lcd-128x32-i2c").aside("X1", 70, 4).aside("DS1", 70, 12).
		cable("BB1.a60", "X1.a").cable("BB1.b60", "DS1.SDA")
	v := w.view()
	if !v.Cables[0].Estimated || v.Cables[1].Estimated {
		t.Fatalf("estimated: %v %v", v.Cables[0].Estimated, v.Cables[1].Estimated)
	}
	w.s.Cables[0].Fixed = true
	w.s.Cables[0].Measured = []float64{120}
	if w.view().Cables[0].Estimated {
		t.Error("still estimated after measuring")
	}
}

func TestCutCableStaysFrozen(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).cable("BB1.c10", "BB1.c20")
	before := w.view().Cables[0]
	w.s.Cables[0].Cut, w.s.Cables[0].CutMM, w.s.Cables[0].CutRoute = true, before.LengthMM, before.Points
	w.part("R1", "resistor").leads("R1", "BB1.a14", "BB1.e14").cable("BB1.d10", "BB1.d20")
	w.s.Cutting.SlackMM = 20
	after := w.view().Cables[0]
	if after.LengthMM != 43 || !reflect.DeepEqual(after.Points, before.Points) {
		t.Fatalf("cut cable changed: %d mm, %v", after.LengthMM, after.Points)
	}
}

func TestCutList(t *testing.T) {
	v := &View{Cables: []CableView{
		{Cable: model.Cable{Number: 4, Color: "#ef4444"}, From: "BB1.a1", To: "BB1.a5", LengthMM: 30},
		{Cable: model.Cable{Number: 1, Color: "#ef4444", Cut: true}, LengthMM: 43},
		{Cable: model.Cable{Number: 2, Color: "#ef4444", Label: "=HYPERLINK(1)"}, LengthMM: 56, Estimated: true},
		{Cable: model.Cable{Number: 3, Color: "blue"}, LengthMM: 10},
	}}
	cl := v.CutList()
	if cl.Rows[0].Number != 1 || cl.Rows[3].Number != 4 {
		t.Fatalf("order: %+v", cl.Rows)
	}
	red := cl.Colors[0]
	if red.TotalMM != 129 || red.RemainingMM != 86 || red.Cables != 3 || cl.TotalMM != 139 || cl.RemainingMM != 96 {
		t.Fatalf("totals: %+v, %d, %d", cl.Colors, cl.TotalMM, cl.RemainingMM)
	}
	recs, err := csv.NewReader(strings.NewReader(cl.CSV())).ReadAll()
	if err != nil || len(recs) != 5 {
		t.Fatalf("csv: %v, %v", recs, err)
	}
	if recs[2][5] != "'=HYPERLINK(1)" || recs[2][7] != "yes" || recs[1][1] != "red" || recs[1][8] != "yes" {
		t.Fatalf("csv rows: %v", recs)
	}
}

// wireUp applies auto-wire the way the service does.
func (w *world) wireUp() []string {
	links, notes := AutoWire(w.s, w.types)
	for _, k := range links {
		n := w.s.Cutting.NextCable
		w.s.Cables = append(w.s.Cables, model.Cable{ID: fmt.Sprint("k", n), Number: n, A: k.A, B: k.B, Color: k.Color, Origin: model.CableAuto})
		w.s.Cutting.NextCable++
	}
	return notes
}

// deskCircuit is an ESP32 on an 830 board and three modules on a mini board,
// wired from the pins on the 3V3 side.
func deskCircuit(t *testing.T, esp, origin string) *world {
	return newWorld(t).board("BB1", "830", 0, 0).board("BB2", "170", 20, 24).
		part("U1", esp).part("DS1", "lcd-128x32-i2c").part("DS2", "led-matrix-8x8-i2c").part("U2", "sound-sensor").
		wire("U1.3V3", "DS1.VCC").wire("U1.3V3", "DS2.VCC").wire("U1.3V3", "U2.VCC").
		wire("U1.GND1", "DS1.GND").wire("U1.GND1", "DS2.GND").wire("U1.GND1", "U2.GND").
		wire("U1.GPIO33", "DS1.SDA").wire("U1.GPIO33", "DS2.SDA").wire("U1.GPIO32", "DS1.SCL").wire("U1.GPIO32", "DS2.SCL").
		wire("U1.GPIO34", "U2.OUT").
		seat("U1", origin, 0).seat("DS2", "BB2.a2", 0).seat("U2", "BB2.a12", 0).seat("DS1", "BB2.j9", 180)
}

func TestAutoWireDeskCircuit(t *testing.T) {
	for _, tc := range [][2]string{{"esp32-devkitc-v4", "BB1.j20"}, {"keyestudio-esp32-core", "BB1.i20"}} {
		w := deskCircuit(t, tc[0], tc[1])
		if notes := w.wireUp(); len(notes) > 0 {
			t.Fatalf("%s: %v", tc[0], notes)
		}
		v := w.view()
		if len(v.Checks) != 0 {
			t.Errorf("%s: %+v", tc[0], v.Checks)
		}
		square(t, v)
		l := w.l()
		for _, c := range w.s.Cables {
			for _, e := range []model.CableEnd{c.A, c.B} {
				if p := l.coveredBy(Pt{e.X, e.Y}, ""); p != nil {
					t.Errorf("cable %d ends under %s", c.Number, p.in.Designator)
				}
			}
		}
		rail := false
		for id, net := range v.StripNets {
			rail = rail || net == "GND" && (id == "BB1:top-" || id == "BB1:bottom-")
		}
		if !rail {
			t.Errorf("%s: ground does not use a − rail: %v", tc[0], v.StripNets)
		}
		t.Logf("%s: %d cables, %d crossings, %d mm", tc[0], len(v.Cables), len(v.Crossings), v.CutList().TotalMM)
		if again, _ := AutoWire(w.s, w.types); len(again) != 0 {
			t.Errorf("a complete layout gets %d more cables", len(again))
		}
	}
}

func TestAutoWireSkipsJoinedPins(t *testing.T) {
	w := newWorld(t).board("BB1", "830", 0, 0).part("D1", "led").part("R1", "resistor").wire("D1.K", "R1.1").
		leads("D1", "BB1.a11", "BB1.a12").leads("R1", "BB1.d12", "BB1.d18")
	if links, notes := AutoWire(w.s, w.types); len(links) != 0 || len(notes) != 0 {
		t.Fatalf("links %v notes %v", links, notes)
	}
}

func TestAutoWireReportsMissingHoles(t *testing.T) {
	// GPIO34 is in column a: every hole of its strip is under the module
	w := newWorld(t).board("BB1", "830", 0, 0).part("U1", "esp32-devkitc-v4").part("R1", "resistor").part("R2", "resistor").
		wire("U1.GPIO34", "R1.1").wire("R1.2", "R2.1").
		seat("U1", "BB1.i20", 0).leads("R1", "BB1.a5", "BB1.a10").leads("R2", "BB1.a45", "BB1.a50")
	notes := w.wireUp()
	if len(notes) != 1 || !strings.Contains(notes[0], "U1.GPIO34") {
		t.Fatalf("notes: %v", notes)
	}
	if len(w.s.Cables) != 1 {
		t.Fatalf("%d cables, want the one that is possible", len(w.s.Cables))
	}
	if k := w.kinds(); !strings.Contains(k, CheckMissing) || !strings.Contains(k, CheckUnreachable) {
		t.Fatalf("checks: %s", k)
	}
}
