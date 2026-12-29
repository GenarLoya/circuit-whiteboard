// Package library defines component types (the parts that can be placed on a
// workspace), the built-in catalog and the store for custom types.
package library

import (
	"fmt"
	"regexp"
	"strings"
)

// Pin electrical roles.
const (
	RolePowerIn    = "power-in"  // consumes a supply (e.g. VCC of a sensor)
	RolePowerOut   = "power-out" // provides a supply (e.g. 3V3 regulator out, USB 5V)
	RoleGround     = "ground"
	RoleDigitalIO  = "digital-io"
	RoleDigitalIn  = "digital-in"  // input only
	RoleDigitalOut = "digital-out" // output only
	RoleAnalogIn   = "analog-in"
	RoleAnalogOut  = "analog-out"
	RolePassive    = "passive" // resistor/capacitor/LED/button terminals
	RoleNC         = "nc"      // not connected / reserved
	RoleControl    = "control" // EN, RESET, BOOT
)

var knownRoles = map[string]bool{
	RolePowerIn: true, RolePowerOut: true, RoleGround: true, RoleDigitalIO: true,
	RoleDigitalIn: true, RoleDigitalOut: true, RoleAnalogIn: true, RoleAnalogOut: true,
	RolePassive: true, RoleNC: true, RoleControl: true,
}

// Pin capabilities.
var knownCaps = map[string]bool{
	"pwm": true, "adc": true, "dac": true, "touch": true,
	"i2c-sda": true, "i2c-scl": true,
	"spi-mosi": true, "spi-miso": true, "spi-sck": true, "spi-cs": true,
	"uart-tx": true, "uart-rx": true,
	"input-only": true, "strapping": true, "interrupt": true,
	"anode": true, "cathode": true, "signal": true,
}

// Pin sides on the symbol rectangle.
const (
	SideLeft   = "l"
	SideRight  = "r"
	SideTop    = "t"
	SideBottom = "b"
)

// Property types.
const (
	PropString = "string"
	PropNumber = "number"
	PropEnum   = "enum"
)

// Categories. "microcontroller" is special: it drives the MCU pin map.
const CategoryMicrocontroller = "microcontroller"

// Pin is one connection point on a component.
type Pin struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Side     string   `json:"side"`   // l|r|t|b
	Offset   int      `json:"offset"` // distance along the side from top/left, in canvas units
	Role     string   `json:"role"`
	Caps     []string `json:"caps,omitempty"`
	Voltage  float64  `json:"voltage,omitempty"` // logic or supply level in volts (0 = unspecified)
	Required bool     `json:"required,omitempty"`
	// InternalNet groups pins that are connected inside the part (e.g. multiple GND pins).
	InternalNet string `json:"internalNet,omitempty"`
	// Tolerant5V marks a 3.3 V input that is 5 V tolerant (suppresses the voltage warning).
	Tolerant5V bool `json:"tolerant5v,omitempty"`
}

// Property is a configurable value on an instance (e.g. resistance).
type Property struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Type    string   `json:"type"` // string|number|enum
	Default string   `json:"default,omitempty"`
	Unit    string   `json:"unit,omitempty"`
	Options []string `json:"options,omitempty"` // for enum
}

// ComponentType is the definition of a placeable part.
type ComponentType struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Category    string     `json:"category"`
	Tags        []string   `json:"tags,omitempty"`
	Description string     `json:"description,omitempty"`
	Prefix      string     `json:"prefix"` // designator prefix: R, D, U, ...
	Builtin     bool       `json:"builtin"`
	Width       int        `json:"width"`
	Height      int        `json:"height"`
	Color       string     `json:"color,omitempty"` // symbol body color hint
	Props       []Property `json:"props,omitempty"`
	Pins        []Pin      `json:"pins"`
	Source      string     `json:"source,omitempty"` // datasheet / board revision reference
	Footprint   *Footprint `json:"footprint,omitempty"`
}

// Pin returns the pin with the given id.
func (t *ComponentType) Pin(id string) (*Pin, bool) {
	for i := range t.Pins {
		if t.Pins[i].ID == id {
			return &t.Pins[i], true
		}
	}
	return nil, false
}

// Prop returns the property definition with the given key.
func (t *ComponentType) Prop(key string) (*Property, bool) {
	for i := range t.Props {
		if t.Props[i].Key == key {
			return &t.Props[i], true
		}
	}
	return nil, false
}

// HasCap reports whether the pin has capability c.
func (p *Pin) HasCap(c string) bool {
	for _, x := range p.Caps {
		if x == c {
			return true
		}
	}
	return false
}

// ValidationError describes why a definition was rejected.
type ValidationError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Message }

var (
	typeIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	pinIDRe  = regexp.MustCompile(`^[A-Za-z0-9_+\-.]{1,32}$`)
	prefixRe = regexp.MustCompile(`^[A-Z]{1,4}$`)
)

// Validate checks a definition. It returns the first problem found.
func (t *ComponentType) Validate() error {
	bad := func(field, format string, a ...any) error {
		return &ValidationError{Field: field, Message: fmt.Sprintf(format, a...)}
	}
	if !typeIDRe.MatchString(t.ID) {
		return bad("id", "must be lowercase letters, digits and dashes (1-64 chars), got %q", t.ID)
	}
	if strings.TrimSpace(t.Name) == "" {
		return bad("name", "is required")
	}
	if strings.TrimSpace(t.Category) == "" {
		return bad("category", "is required")
	}
	if !prefixRe.MatchString(t.Prefix) {
		return bad("prefix", "must be 1-4 uppercase letters, got %q", t.Prefix)
	}
	if t.Width < 20 || t.Width > 2000 || t.Height < 20 || t.Height > 2000 {
		return bad("size", "width and height must be between 20 and 2000, got %dx%d", t.Width, t.Height)
	}
	if len(t.Pins) == 0 {
		return bad("pins", "at least one pin is required")
	}
	seen := map[string]bool{}
	for i, p := range t.Pins {
		f := fmt.Sprintf("pins[%d]", i)
		if !pinIDRe.MatchString(p.ID) {
			return bad(f+".id", "invalid pin id %q", p.ID)
		}
		if seen[p.ID] {
			return bad(f+".id", "duplicate pin id %q", p.ID)
		}
		seen[p.ID] = true
		if strings.TrimSpace(p.Label) == "" {
			return bad(f+".label", "pin %q needs a label", p.ID)
		}
		if !knownRoles[p.Role] {
			return bad(f+".role", "pin %q has unknown role %q", p.ID, p.Role)
		}
		for _, c := range p.Caps {
			if !knownCaps[c] {
				return bad(f+".caps", "pin %q has unknown capability %q", p.ID, c)
			}
		}
		var length int
		switch p.Side {
		case SideLeft, SideRight:
			length = t.Height
		case SideTop, SideBottom:
			length = t.Width
		default:
			return bad(f+".side", "pin %q side must be l, r, t or b, got %q", p.ID, p.Side)
		}
		if p.Offset <= 0 || p.Offset >= length {
			return bad(f+".offset", "pin %q offset %d is outside the symbol edge (0..%d)", p.ID, p.Offset, length)
		}
		if p.Voltage < 0 || p.Voltage > 48 {
			return bad(f+".voltage", "pin %q voltage %.2f out of range", p.ID, p.Voltage)
		}
	}
	pseen := map[string]bool{}
	for i, pr := range t.Props {
		f := fmt.Sprintf("props[%d]", i)
		if pr.Key == "" || pseen[pr.Key] {
			return bad(f+".key", "missing or duplicate property key %q", pr.Key)
		}
		pseen[pr.Key] = true
		switch pr.Type {
		case PropString, PropNumber:
		case PropEnum:
			if len(pr.Options) == 0 {
				return bad(f+".options", "enum property %q needs options", pr.Key)
			}
		default:
			return bad(f+".type", "property %q has unknown type %q", pr.Key, pr.Type)
		}
	}
	if t.Footprint != nil {
		return t.Footprint.validate(t)
	}
	return nil
}

// KnownRoles returns the list of valid pin roles (for UIs and docs).
func KnownRoles() []string {
	return []string{RolePowerIn, RolePowerOut, RoleGround, RoleDigitalIO, RoleDigitalIn, RoleDigitalOut,
		RoleAnalogIn, RoleAnalogOut, RolePassive, RoleControl, RoleNC}
}

// KnownCaps returns the list of valid pin capabilities.
func KnownCaps() []string {
	return []string{"pwm", "adc", "dac", "touch", "i2c-sda", "i2c-scl", "spi-mosi", "spi-miso", "spi-sck",
		"spi-cs", "uart-tx", "uart-rx", "input-only", "strapping", "interrupt", "anode", "cathode", "signal"}
}
