package library

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"circuitwb/internal/db"
)

func TestBuiltinCatalog(t *testing.T) {
	b, err := LoadBuiltins()
	if err != nil {
		t.Fatal(err)
	}
	required := []string{"esp32-devkit-v1", "arduino-uno", "arduino-nano", "raspberry-pi-pico", "resistor",
		"capacitor", "led", "push-button", "potentiometer", "dht22", "hc-sr04", "ssd1306-oled", "sg90-servo",
		"relay-module-5v", "breadboard-power-rail", "usb-5v-supply", "battery-holder",
		// Keyestudio KS5011 kit parts.
		"rgb-led", "active-buzzer", "passive-buzzer", "tilt-switch", "photoresistor", "flame-sensor", "ic-74hc595",
		"seven-segment-1digit", "seven-segment-4digit", "led-matrix-8x8", "dht11", "lcd-128x32-i2c", "ir-receiver",
		"keypad-4x4", "dc-motor-130", "uln2003-driver", "stepper-28byj48", "joystick-module", "sound-sensor",
		"pir-sensor", "rfid-rc522-i2c", "lm35", "thermistor-10k", "breadboard-power-module", "transistor-s8050",
		"transistor-s8550",
		// Parts of the breadboard view.
		"esp32-devkitc-v4", "keyestudio-esp32-core", "led-matrix-8x8-i2c"}
	for _, id := range required {
		if _, ok := b[id]; !ok {
			t.Errorf("missing built-in %s", id)
		}
	}
	esp := b["esp32-devkit-v1"]
	if len(esp.Pins) != 30 || esp.Prefix != "U" || esp.Category != CategoryMicrocontroller {
		t.Fatalf("esp32: %d pins, prefix %s", len(esp.Pins), esp.Prefix)
	}
	for _, id := range []string{"GPIO34", "GPIO35", "GPIO36", "GPIO39"} {
		p, ok := esp.Pin(id)
		if !ok || !p.HasCap("input-only") || p.HasCap("pwm") || p.Role != RoleDigitalIn {
			t.Errorf("%s should be input-only: %+v", id, p)
		}
	}
	for _, p := range esp.Pins {
		if p.Role == RoleDigitalIO && p.Voltage != 3.3 {
			t.Errorf("esp32 %s voltage %.1f", p.ID, p.Voltage)
		}
	}
	if p, _ := esp.Pin("GPIO25"); !p.HasCap("dac") {
		t.Error("GPIO25 should have DAC")
	}
	if p, _ := esp.Pin("GPIO21"); !p.HasCap("i2c-sda") {
		t.Error("GPIO21 should be I2C SDA")
	}
	uno := b["arduino-uno"]
	for _, p := range uno.Pins {
		if p.Role == RoleDigitalIO && p.Voltage != 5 {
			t.Errorf("uno %s voltage %.1f, want 5", p.ID, p.Voltage)
		}
	}
	pwm := 0
	for _, p := range uno.Pins {
		if p.HasCap("pwm") {
			pwm++
		}
	}
	if pwm != 6 {
		t.Errorf("uno pwm pins = %d, want 6", pwm)
	}
	if pico := b["raspberry-pi-pico"]; len(pico.Pins) != 40 {
		t.Errorf("pico pins = %d, want 40", len(pico.Pins))
	}
	if nano := b["arduino-nano"]; len(nano.Pins) != 30 {
		t.Errorf("nano pins = %d, want 30", len(nano.Pins))
	}
}

type fakeUsage struct {
	workspaces []string
	wires      []string
}

func (f fakeUsage) WorkspacesUsingType(context.Context, string) ([]string, error) {
	return f.workspaces, nil
}
func (f fakeUsage) WiresOnPins(context.Context, string, []string) ([]string, error) {
	return f.wires, nil
}

func newStore(t *testing.T) (*Store, *db.DB) {
	t.Helper()
	d, err := db.OpenFile(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	s, err := NewStore(context.Background(), d.DB)
	if err != nil {
		t.Fatal(err)
	}
	return s, d
}

func TestSearch(t *testing.T) {
	s, _ := newStore(t)
	var ids []string
	for _, ct := range s.Search("temp") {
		ids = append(ids, ct.ID)
	}
	if !slices.Contains(ids, "dht22") || slices.Contains(ids, "resistor") {
		t.Fatalf("search temp = %v", ids)
	}
	if len(s.List()) < 43 {
		t.Fatal("list should include all built-ins")
	}
}

func TestBuiltinsReadOnly(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	led, _ := s.Get("led")
	if err := s.Delete(ctx, "led"); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("delete builtin: %v", err)
	}
	if _, err := s.Update(ctx, "led", *led); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("update builtin: %v", err)
	}
}

func TestCustomLifecycle(t *testing.T) {
	s, d := newStore(t)
	ctx := context.Background()
	ct := validType()
	if _, err := s.Create(ctx, ct); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, ct); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate create: %v", err)
	}
	// persisted
	s2, err := NewStore(ctx, d.DB)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := s2.Get("bme280-breakout"); !ok || got.Builtin || len(got.Pins) != 4 {
		t.Fatalf("reloaded: %+v", got)
	}

	s.SetUsage(fakeUsage{workspaces: []string{"Weather (abc)"}, wires: []string{"W1 U1.SDA–U2.GPIO21"}})
	err = s.Delete(ctx, "bme280-breakout")
	var iu *InUseError
	if !errors.As(err, &iu) || iu.Items[0] != "Weather (abc)" {
		t.Fatalf("delete in use: %v", err)
	}
	upd := validType()
	upd.Pins = upd.Pins[:3] // drop SDA
	if _, err := s.Update(ctx, "bme280-breakout", upd); !errors.As(err, &iu) {
		t.Fatalf("update removing wired pin: %v", err)
	}
	s.SetUsage(fakeUsage{})
	if _, err := s.Update(ctx, "bme280-breakout", upd); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "bme280-breakout"); err != nil {
		t.Fatal(err)
	}
}

func TestImportExport(t *testing.T) {
	src, _ := newStore(t)
	dst, _ := newStore(t)
	ctx := context.Background()
	withFP := validType()
	withFP.Footprint = validFootprint()
	if _, err := src.Create(ctx, withFP); err != nil {
		t.Fatal(err)
	}
	data, err := src.Export("bme280-breakout")
	if err != nil {
		t.Fatal(err)
	}
	got, err := dst.Import(ctx, data, false)
	if err != nil {
		t.Fatal(err)
	}
	orig, _ := src.Get("bme280-breakout")
	if len(got.Pins) != len(orig.Pins) || got.Width != orig.Width || got.Pins[3].Offset != orig.Pins[3].Offset {
		t.Fatal("round trip mismatch")
	}
	if !reflect.DeepEqual(got.Footprint, withFP.Footprint) {
		t.Fatalf("footprint after round trip: %+v", got.Footprint)
	}
	withFP.Footprint.Body.Width = 25
	if _, err := src.Update(ctx, withFP.ID, withFP); err != nil {
		t.Fatal(err)
	}
	if up, _ := src.Get(withFP.ID); up.Footprint.Body.Width != 25 {
		t.Fatal("update lost the footprint")
	}
	if _, err := dst.Import(ctx, data, false); !errors.Is(err, ErrExists) {
		t.Fatalf("collision without overwrite: %v", err)
	}
	if _, err := dst.Import(ctx, data, true); err != nil {
		t.Fatalf("overwrite custom: %v", err)
	}
	led, _ := dst.Export("led")
	if _, err := dst.Import(ctx, led, true); !errors.Is(err, ErrExists) {
		t.Fatalf("built-in must never be overwritten: %v", err)
	}
}

func TestSuggest(t *testing.T) {
	s, _ := newStore(t)
	got := s.Suggest("esp32", 3)
	if len(got) == 0 || got[0] != "esp32-devkit-v1" {
		t.Fatalf("suggest esp32 = %v", got)
	}
	if got := s.Suggest("resistr", 1); got[0] != "resistor" {
		t.Fatalf("suggest resistr = %v", got)
	}
}
