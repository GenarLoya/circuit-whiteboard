package circuit

import (
	"strings"
	"testing"

	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

type lib map[string]*library.ComponentType

func (l lib) Get(id string) (*library.ComponentType, bool) { t, ok := l[id]; return t, ok }

func builtins(t *testing.T) lib {
	t.Helper()
	b, err := library.LoadBuiltins()
	if err != nil {
		t.Fatal(err)
	}
	return lib(b)
}

func inst(id, typ, des string, x, y float64) model.Instance {
	return model.Instance{ID: id, TypeID: typ, Designator: des, X: x, Y: y, Props: map[string]string{}}
}

func wire(id, a, b string) model.Wire {
	ai, ap, _ := strings.Cut(a, ".")
	bi, bp, _ := strings.Cut(b, ".")
	return model.Wire{ID: id, A: model.Endpoint{Instance: ai, Pin: ap}, B: model.Endpoint{Instance: bi, Pin: bp}}
}

// esp32 → R1 → LED, LED cathode to GND
func blinky() *model.Snapshot {
	r := inst("r", "resistor", "R1", 0, 0)
	r.Props["resistance"] = "220Ω"
	d := inst("d", "led", "D1", 0, 0)
	d.Props["color"] = "red"
	return &model.Snapshot{
		Workspace: model.Workspace{Revision: 3},
		Instances: []model.Instance{inst("u", "esp32-devkit-v1", "U1", 0, 0), r, d},
		Wires: []model.Wire{
			wire("w1", "u.GPIO2", "r.1"),
			wire("w2", "r.2", "d.A"),
			wire("w3", "u.GND1", "d.K"),
		},
	}
}

func TestTransitiveNet(t *testing.T) {
	types := builtins(t)
	s := &model.Snapshot{
		Instances: []model.Instance{inst("u", "esp32-devkit-v1", "U1", 0, 0), inst("r", "resistor", "R1", 0, 0), inst("j", "push-button", "SW1", 0, 0)},
		Wires:     []model.Wire{wire("w1", "u.GPIO4", "r.1"), wire("w2", "r.1", "j.1a")},
	}
	nl := Build(s, types)
	if len(nl.Nets) != 1 {
		t.Fatalf("nets: %+v", nl.Nets)
	}
	var refs []string
	for _, p := range nl.Nets[0].Pins {
		refs = append(refs, p.Ref())
	}
	if strings.Join(refs, ",") != "R1.1,SW1.1a,U1.GPIO4" {
		t.Fatalf("pins %v", refs)
	}
	// internal net: SW1.1b resolves to the same net without a wire
	if nl.NetOf("j", "1b") != nl.Nets[0].Name {
		t.Fatal("internal net sibling not on net")
	}
}

func TestNetNamingAndPinMap(t *testing.T) {
	types := builtins(t)
	nl := Build(blinky(), types)
	names := map[string]bool{}
	for _, n := range nl.Nets {
		names[n.Name] = true
	}
	if !names["GND"] || len(nl.Nets) != 3 {
		t.Fatalf("nets: %+v", names)
	}
	if nl.NetOf("u", "GND2") != "GND" {
		t.Fatal("GND2 should be on GND via the internal net")
	}
	if len(nl.Microcontrollers) != 1 {
		t.Fatal("want one MCU")
	}
	m := nl.Microcontrollers[0]
	var gpio2 *MCUPin
	for i := range m.Pins {
		if m.Pins[i].Pin == "GPIO2" {
			gpio2 = &m.Pins[i]
		}
	}
	if gpio2 == nil || gpio2.Connections[0].Ref() != "R1.1" || len(gpio2.Via) != 1 ||
		gpio2.Via[0].Component != "R1" || gpio2.Via[0].Value != "220Ω" || gpio2.Via[0].Pins[0].Ref() != "D1.A" {
		t.Fatalf("GPIO2 pin map: %+v", gpio2)
	}
	if !strings.Contains(strings.Join(gpio2.Caps, ","), "pwm") {
		t.Fatal("caps missing")
	}
	txt := nl.Text()
	if !strings.Contains(txt, "GPIO2") || !strings.Contains(txt, "through R1 (Resistor 220Ω) to D1.A anode (+) (LED)") {
		t.Fatalf("text:\n%s", txt)
	}
}

func rules(ws []Warning) map[string]int {
	m := map[string]int{}
	for _, w := range ws {
		m[w.Rule]++
	}
	return m
}

func TestChecks(t *testing.T) {
	types := builtins(t)
	if ws := Check(blinky(), types); len(ws) != 0 {
		t.Fatalf("clean circuit has warnings: %+v", ws)
	}

	short := &model.Snapshot{Instances: []model.Instance{inst("u", "esp32-devkit-v1", "U1", 0, 0)},
		Wires: []model.Wire{wire("w", "u.3V3", "u.GND1")}}
	ws := Check(short, types)
	if rules(ws)[RuleShort] != 1 || !strings.Contains(ws[0].Message, "3V3") {
		t.Fatalf("short: %+v", ws)
	}

	mismatch := &model.Snapshot{Instances: []model.Instance{inst("a", "arduino-uno", "U1", 0, 0), inst("e", "esp32-devkit-v1", "U2", 0, 0)},
		Wires: []model.Wire{wire("w", "a.5V", "e.GPIO4")}}
	ws = Check(mismatch, types)
	if rules(ws)[RuleVoltageMismatch] != 1 || !strings.Contains(ws[0].Message, "U1 5V") || !strings.Contains(ws[0].Message, "U2 GPIO4") {
		t.Fatalf("mismatch: %+v", ws)
	}

	unconnected := &model.Snapshot{Instances: []model.Instance{inst("d", "dht22", "U1", 0, 0)}}
	if rules(Check(unconnected, types))[RuleUnconnected] != 3 {
		t.Fatalf("unconnected: %+v", Check(unconnected, types))
	}

	supplies := &model.Snapshot{Instances: []model.Instance{inst("u", "usb-5v-supply", "J1", 0, 0), inst("a", "arduino-uno", "U1", 0, 0)},
		Wires: []model.Wire{wire("w", "u.5V", "a.5V")}}
	if rules(Check(supplies, types))[RuleMultipleSupplies] != 1 {
		t.Fatalf("supplies: %+v", Check(supplies, types))
	}

	// 5V-tolerant input does not warn: HC-SR04 TRIG is driven fine from 3.3V, but
	// ECHO (5V out) into an ESP32 input must warn.
	sonar := &model.Snapshot{Instances: []model.Instance{inst("e", "esp32-devkit-v1", "U1", 0, 0), inst("s", "hc-sr04", "U2", 0, 0)},
		Wires: []model.Wire{wire("w1", "e.GPIO5", "s.TRIG"), wire("w2", "e.GPIO18", "s.ECHO")}}
	r := rules(Check(sonar, types))
	if r[RuleVoltageMismatch] != 1 {
		t.Fatalf("sonar: %+v", Check(sonar, types))
	}
}

func TestGuide(t *testing.T) {
	types := builtins(t)
	s := blinky()
	steps := Guide(s, types)
	if len(steps) != 3 {
		t.Fatalf("steps %+v", steps)
	}
	if steps[0].Kind != StepGround || steps[0].Text != "Connect U1 (ESP32 DevKit V1) GND to D1 (LED red) cathode (−)" {
		t.Fatalf("first step: %q", steps[0].Text)
	}
	if steps[1].Text != "Connect U1 (ESP32 DevKit V1) GPIO2 (LED) to R1 (Resistor 220Ω) pin 1" {
		t.Fatalf("second step: %q", steps[1].Text)
	}
	if !strings.Contains(GuideText(steps), "Ground:\n  1.") {
		t.Fatal(GuideText(steps))
	}
}

func TestLayout(t *testing.T) {
	types := builtins(t)
	s := &model.Snapshot{
		Instances: []model.Instance{
			inst("u", "esp32-devkit-v1", "U1", 0, 0),
			inst("dht", "dht22", "U2", 0, 0),          // GPIO15 (right side)
			inst("oled", "ssd1306-oled", "U3", 0, 0),  // GPIO21/22 (right side)
			inst("pot", "potentiometer", "RV1", 0, 0), // GPIO34 (left side)
			inst("btn", "push-button", "SW1", 0, 0),   // GPIO27 (left side)
		},
		Wires: []model.Wire{
			wire("1", "u.GPIO15", "dht.DATA"),
			wire("2", "u.GPIO21", "oled.SDA"), wire("3", "u.GPIO22", "oled.SCL"),
			wire("4", "u.GPIO34", "pot.W"),
			wire("5", "u.GPIO27", "btn.1a"),
		},
	}
	Layout(s, types, []string{"u", "dht", "oled", "pot", "btn"})
	var rs []rect
	pos := map[string]model.Instance{}
	for _, in := range s.Instances {
		ct, _ := types.Get(in.TypeID)
		w, h := Size(ct, in.Rotation)
		r := rect{in.X, in.Y, w, h}
		for _, o := range rs {
			if r.x < o.x+o.w && o.x < r.x+r.w && r.y < o.y+o.h && o.y < r.y+r.h {
				t.Fatalf("%s overlaps another part: %+v", in.Designator, s.Instances)
			}
		}
		rs = append(rs, r)
		pos[in.ID] = in
		if int(in.X)%Grid != 0 || int(in.Y)%Grid != 0 {
			t.Fatalf("%s not on grid", in.Designator)
		}
	}
	u := pos["u"]
	for _, id := range []string{"dht", "oled"} {
		if pos[id].X <= u.X+160 {
			t.Errorf("%s should be right of the MCU: %+v vs %+v", id, pos[id], u)
		}
	}
	for _, id := range []string{"pot", "btn"} {
		if pos[id].X >= u.X {
			t.Errorf("%s should be left of the MCU: %+v vs %+v", id, pos[id], u)
		}
	}
	// existing placed parts are not moved, new ones avoid them
	s.Instances = append(s.Instances, inst("led", "led", "D1", 0, 0))
	Layout(s, types, []string{"led"})
	if s.Instances[0].X != u.X || s.Instances[0].Y != u.Y {
		t.Fatal("placed part moved")
	}
}

func TestGuideColorNames(t *testing.T) {
	s := blinky()
	s.Wires[2].Color = "#111827"
	steps := Guide(s, builtins(t))
	if !strings.HasSuffix(steps[0].Text, "(black wire)") {
		t.Fatalf("got %q", steps[0].Text)
	}
}
