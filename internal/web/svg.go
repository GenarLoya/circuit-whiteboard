package web

import (
	"fmt"
	"html"
	"html/template"
	"strings"
	"unicode/utf8"

	"circuitwb/internal/library"
)

// SymbolSVG renders a component type the same way the canvas does (see
// static/canvas.js renderComp). Used for the component editor preview.
//
// The body is an exact, transparent rect carrying data-sketch-id and
// data-color; static/common.js draws the hand-drawn body under it with the
// same seeded sketch code as the canvas, in the viewer's theme.
func SymbolSVG(t *library.ComponentType) template.HTML {
	w, h := t.Width, t.Height
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 60
	}
	// leave room for the centered handwritten title (about 8 units per
	// character at 16px) so long names are not clipped
	pad := 70
	if half := (utf8.RuneCountInString(t.Prefix+"1 · "+t.Name)*8 - w) / 2; half+10 > pad {
		pad = half + 10
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="symbol-preview" viewBox="%d %d %d %d" width="100%%" role="img" aria-label="Preview of %s">`,
		-pad, -pad+10, w+2*pad, h+2*pad-10, html.EscapeString(t.Name))
	color := t.Color
	if color == "" {
		color = "#64748b" // same default as the canvas
	}
	sketchID := t.ID
	if sketchID == "" {
		sketchID = "new-component"
	}
	fmt.Fprintf(&b, `<rect class="body" x="0" y="0" width="%d" height="%d" data-sketch-id="%s" data-color="%s"/>`,
		w, h, html.EscapeString(sketchID), html.EscapeString(color))
	fmt.Fprintf(&b, `<text class="title" x="%d" y="-8" text-anchor="middle">%s1 · %s</text>`, w/2,
		html.EscapeString(t.Prefix), html.EscapeString(t.Name))
	for _, p := range t.Pins {
		var x, y, lx, ly int
		anchor := "start"
		switch p.Side {
		case library.SideLeft:
			x, y, lx, ly = 0, p.Offset, 8, p.Offset+4
		case library.SideRight:
			x, y, lx, ly = w, p.Offset, w-8, p.Offset+4
			anchor = "end"
		case library.SideTop:
			x, y, lx, ly = p.Offset, 0, p.Offset, 16
			anchor = "middle"
		default:
			x, y, lx, ly = p.Offset, h, p.Offset, h-8
			anchor = "middle"
		}
		fmt.Fprintf(&b, `<circle class="pin role-%s" cx="%d" cy="%d" r="4"/>`, html.EscapeString(p.Role), x, y)
		label := p.Label
		if label == "" {
			label = p.ID
		}
		if len(label) > 14 {
			label = label[:13] + "…"
		}
		fmt.Fprintf(&b, `<text class="pin-label" x="%d" y="%d" text-anchor="%s">%s</text>`, lx, ly, anchor, html.EscapeString(label))
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}
