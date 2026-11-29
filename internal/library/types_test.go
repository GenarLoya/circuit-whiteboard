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
