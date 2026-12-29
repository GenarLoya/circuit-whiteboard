package library

import "testing"

// rows returns the pin ids of a two-row footprint ordered along x.
func rows(t *testing.T, ct *ComponentType) (near, far []string, spacing int) {
	t.Helper()
	at := map[[2]int]string{}
	maxX := 0
	for _, p := range ct.Footprint.Pins {
		at[[2]int{p.X, p.Y}] = p.Pin
		maxX, spacing = max(maxX, p.X), max(spacing, p.Y)
	}
	for x := 0; x <= maxX; x++ {
		near = append(near, at[[2]int{x, spacing}])
		far = append(far, at[[2]int{x, 0}])
	}
	return near, far, spacing
}

func TestBuiltinFootprints(t *testing.T) {
	b, err := LoadBuiltins()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"arduino-nano", "esp32-devkit-v1", "esp32-devkitc-v4", "keyestudio-esp32-core", "raspberry-pi-pico",
		"resistor", "capacitor", "led", "rgb-led", "push-button", "potentiometer", "photoresistor", "ic-74hc595", "dht22",
		"ssd1306-oled", "lcd-128x32-i2c", "led-matrix-8x8-i2c", "sound-sensor", "transistor-s8050", "transistor-s8550"} {
		ct := b[id]
		if ct == nil || ct.Footprint == nil || ct.Footprint.OffBoard {
			t.Errorf("%s has no board footprint", id)
		} else if ct.Source == "" {
			t.Errorf("%s does not name the source of its footprint", id)
		}
	}
	for id, want := range map[string][2]int{"arduino-nano": {15, 6}, "raspberry-pi-pico": {20, 7}, "esp32-devkit-v1": {15, 10},
		"esp32-devkitc-v4": {19, 10}, "keyestudio-esp32-core": {19, 9}, "ic-74hc595": {8, 3}} {
		near, far, spacing := rows(t, b[id])
		if len(near) != want[0] || len(far) != want[0] || spacing != want[1] {
			t.Errorf("%s: rows of %d and %d pins, %d pitches apart, want %v", id, len(near), len(far), spacing, want)
		}
	}
}

func TestESP32With38Pins(t *testing.T) {
	b, err := LoadBuiltins()
	if err != nil {
		t.Fatal(err)
	}
	left := []string{"3V3", "EN", "GPIO36", "GPIO39", "GPIO34", "GPIO35", "GPIO32", "GPIO33", "GPIO25", "GPIO26", "GPIO27",
		"GPIO14", "GPIO12", "GND1", "GPIO13", "GPIO9", "GPIO10", "GPIO11", "VIN"}
	right := []string{"GND2", "GPIO23", "GPIO22", "GPIO1", "GPIO3", "GPIO21", "GND3", "GPIO19", "GPIO18", "GPIO5", "GPIO17",
		"GPIO16", "GPIO4", "GPIO0", "GPIO2", "GPIO15", "GPIO8", "GPIO7", "GPIO6"}
	for _, id := range []string{"esp32-devkitc-v4", "keyestudio-esp32-core"} {
		ct := b[id]
		if len(ct.Pins) != 38 {
			t.Fatalf("%s has %d pins", id, len(ct.Pins))
		}
		near, far, _ := rows(t, ct)
		for i := range left {
			if near[i] != left[i] || far[i] != right[i] {
				t.Errorf("%s position %d: %s and %s, want %s and %s", id, i, near[i], far[i], left[i], right[i])
			}
		}
		for _, flash := range []string{"GPIO6", "GPIO7", "GPIO8", "GPIO9", "GPIO10", "GPIO11"} {
			if p, _ := ct.Pin(flash); p.Role != RoleNC {
				t.Errorf("%s %s should be reserved, role %s", id, flash, p.Role)
			}
		}
	}
	m := b["led-matrix-8x8-i2c"]
	for i, want := range []string{"GND", "VCC", "SDA", "SCL"} {
		if m.Pins[i].ID != want {
			t.Errorf("matrix pin %d = %s, want %s", i, m.Pins[i].ID, want)
		}
	}
}
