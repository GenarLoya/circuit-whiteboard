package library

import (
	"errors"
	"strings"
	"testing"
)

func validType() ComponentType {
	return ComponentType{
		ID: "bme280-breakout", Name: "BME280", Category: "sensor", Prefix: "U", Width: 80, Height: 80,
		Pins: []Pin{
			{ID: "VIN", Label: "VIN", Side: SideLeft, Offset: 20, Role: RolePowerIn, Voltage: 3.3},
			{ID: "GND", Label: "GND", Side: SideLeft, Offset: 40, Role: RoleGround},
			{ID: "SCL", Label: "SCL", Side: SideLeft, Offset: 60, Role: RoleDigitalIn, Caps: []string{"i2c-scl"}},
			{ID: "SDA", Label: "SDA", Side: SideRight, Offset: 20, Role: RoleDigitalIO, Caps: []string{"i2c-sda"}},
		},
	}
}

func TestValidateOK(t *testing.T) {
	ct := validType()
	if err := ct.Validate(); err != nil {
		t.Fatal(err)
	}
}

func validFootprint() *Footprint {
	return &Footprint{Body: FootprintBody{X: -2, Y: -2, Width: 20, Height: 15},
		Pins: []FootprintPin{{"VIN", 0, 0}, {"GND", 1, 0}, {"SCL", 2, 0}, {"SDA", 3, 0}}}
}

func TestFootprintValidation(t *testing.T) {
	two := func(c *ComponentType) {
		c.Pins = c.Pins[:2]
		c.Footprint.Pins = nil
		c.Footprint.Leads = &LeadSpan{Min: 3, Max: 20}
	}
	cases := []struct {
		name   string
		mutate func(*ComponentType)
		field  string // "" = valid
		msg    string
	}{
		{"no footprint", func(c *ComponentType) { c.Footprint = nil }, "", ""},
		{"rigid pins", func(c *ComponentType) {}, "", ""},
		{"flexible leads", two, "", ""},
		{"missing pin", func(c *ComponentType) { c.Footprint.Pins = c.Footprint.Pins[:3] }, "footprint.pins", `"SDA"`},
		{"unknown pin", func(c *ComponentType) { c.Footprint.Pins[0].Pin = "X" }, "footprint.pins[0]", `"X"`},
		{"repeated pin", func(c *ComponentType) { c.Footprint.Pins[1].Pin = "VIN" }, "footprint.pins[1]", "twice"},
		{"shared position", func(c *ComponentType) { c.Footprint.Pins[1].X = 0 }, "footprint.pins[1]", "share position"},
		{"empty body", func(c *ComponentType) { c.Footprint.Body.Width = 0 }, "footprint.body", "positive"},
		{"leads on four pins", func(c *ComponentType) { c.Footprint.Leads = &LeadSpan{1, 2} }, "footprint.leads", "two pins"},
		{"inverted span", func(c *ComponentType) { two(c); c.Footprint.Leads.Min = 30 }, "footprint.leads", "min"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ct := validType()
			ct.Footprint = validFootprint()
			tc.mutate(&ct)
			err := ct.Validate()
			if tc.field == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var ve *ValidationError
			if !errors.As(err, &ve) || ve.Field != tc.field || !strings.Contains(ve.Message, tc.msg) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestValidateRejections(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ComponentType)
		field  string
		msg    string
	}{
		{"bad id", func(c *ComponentType) { c.ID = "Bad ID" }, "id", "lowercase"},
		{"no name", func(c *ComponentType) { c.Name = "" }, "name", "required"},
		{"bad prefix", func(c *ComponentType) { c.Prefix = "r1" }, "prefix", ""},
		{"duplicate pin", func(c *ComponentType) { c.Pins[1].ID = "VIN" }, "pins[1].id", `duplicate pin id "VIN"`},
		{"unknown role", func(c *ComponentType) { c.Pins[0].Role = "magic" }, "pins[0].role", "unknown role"},
		{"unknown cap", func(c *ComponentType) { c.Pins[2].Caps = []string{"warp"} }, "pins[2].caps", "unknown capability"},
		{"bad side", func(c *ComponentType) { c.Pins[0].Side = "x" }, "pins[0].side", ""},
		{"offset out of bounds", func(c *ComponentType) { c.Pins[0].Offset = 80 }, "pins[0].offset", "outside"},
		{"no pins", func(c *ComponentType) { c.Pins = nil }, "pins", ""},
		{"enum without options", func(c *ComponentType) {
			c.Props = []Property{{Key: "mode", Label: "Mode", Type: PropEnum}}
		}, "props[0].options", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ct := validType()
			ct.Pins = append([]Pin(nil), ct.Pins...)
			tc.mutate(&ct)
			err := ct.Validate()
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("want ValidationError, got %v", err)
			}
			if ve.Field != tc.field || !strings.Contains(ve.Message, tc.msg) {
				t.Fatalf("got %s: %s", ve.Field, ve.Message)
			}
		})
	}
}
