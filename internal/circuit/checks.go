package circuit

import (
	"fmt"
	"sort"
	"strings"

	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

// Rule ids.
const (
	RuleUnconnected      = "unconnected_required_pin"
	RuleShort            = "short_circuit"
	RuleVoltageMismatch  = "voltage_mismatch"
	RuleMultipleSupplies = "multiple_supplies"
)

// Warning is an advisory electrical-check result.
type Warning struct {
	Rule    string   `json:"rule"`
	Message string   `json:"message"`
	Net     string   `json:"net,omitempty"`
	Pins    []string `json:"pins"` // "U1.GPIO4"
}

// Check runs the advisory electrical rules. It never fails; an empty slice
// means no problems were found.
func Check(s *model.Snapshot, types Types) []Warning {
	nl := Build(s, types)
	out := []Warning{}

	// unconnected required pins
	sorted := append([]model.Instance(nil), s.Instances...)
	sort.Slice(sorted, func(i, j int) bool { return lessDesignator(sorted[i].Designator, sorted[j].Designator) })
	for _, in := range sorted {
		t, ok := types.Get(in.TypeID)
		if !ok {
			continue
		}
		for _, p := range t.Pins {
			if p.Required && nl.NetOf(in.ID, p.ID) == "" {
				out = append(out, Warning{Rule: RuleUnconnected,
					Message: fmt.Sprintf("%s (%s) pin %s is not connected", in.Designator, t.Name, p.Label),
					Pins:    []string{in.Designator + "." + p.ID}})
			}
		}
	}

	for _, net := range nl.Nets {
		var grounds, powers, high, low, supplies []NetPin
		supplyOwners := map[string]bool{}
		for _, p := range net.Pins {
			switch p.Role {
			case library.RoleGround:
				grounds = append(grounds, p)
			case library.RolePowerIn, library.RolePowerOut:
				powers = append(powers, p)
			}
			if p.Role == library.RolePowerOut && !supplyOwners[p.InstanceID] {
				supplyOwners[p.InstanceID] = true
				supplies = append(supplies, p)
			}
			drives := p.Role == library.RolePowerOut || p.Role == library.RoleDigitalOut || p.Role == library.RoleDigitalIO
			if drives && p.Voltage >= 4.5 {
				high = append(high, p)
			}
			if p.Voltage > 0 && p.Voltage <= 3.6 && !tolerant(types, p) {
				switch p.Role {
				case library.RoleDigitalIO, library.RoleDigitalIn, library.RoleAnalogIn, library.RoleControl, library.RolePowerIn:
					low = append(low, p)
				}
			}
		}
		if len(grounds) > 0 && len(powers) > 0 {
			out = append(out, Warning{Rule: RuleShort, Net: net.Name,
				Message: fmt.Sprintf("Short circuit on net %s: power pin %s is connected directly to ground %s",
					net.Name, describe(powers[0]), describe(grounds[0])),
				Pins: refs(append(append([]NetPin{}, powers...), grounds...))})
		}
		for _, h := range high {
			for _, l := range low {
				if h.InstanceID == l.InstanceID {
					continue
				}
				out = append(out, Warning{Rule: RuleVoltageMismatch, Net: net.Name,
					Message: fmt.Sprintf("Voltage level mismatch on net %s: %s (%gV) drives %s, which is a %gV pin and not 5V tolerant — use a level shifter or divider",
						net.Name, describe(h), h.Voltage, describe(l), l.Voltage),
					Pins: []string{h.Ref(), l.Ref()}})
			}
		}
		if len(supplies) > 1 {
			var names []string
			for _, p := range supplies {
				names = append(names, describe(p))
			}
			out = append(out, Warning{Rule: RuleMultipleSupplies, Net: net.Name,
				Message: fmt.Sprintf("Net %s has more than one power supply output: %s", net.Name, strings.Join(names, ", ")),
				Pins:    refs(supplies)})
		}
	}
	return out
}

func tolerant(types Types, p NetPin) bool {
	t, ok := types.Get(p.Type)
	if !ok {
		return false
	}
	pin, ok := t.Pin(p.Pin)
	return ok && pin.Tolerant5V
}

func describe(p NetPin) string { return fmt.Sprintf("%s %s (%s)", p.Component, p.Label, p.TypeName) }

func refs(ps []NetPin) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Ref()
	}
	return out
}
