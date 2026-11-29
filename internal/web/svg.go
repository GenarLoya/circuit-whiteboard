package web

import (
	"fmt"
	"html"
	"html/template"
	"strings"

	"circuitwb/internal/library"
)

// SymbolSVG renders a component type the same way the canvas does (see
// static/canvas.js drawComponent). Used for the component editor preview.
func SymbolSVG(t *library.ComponentType) template.HTML {
	const pad = 70
	w, h := t.Width, t.Height
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 60
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="symbol-preview" viewBox="%d %d %d %d" width="100%%" role="img" aria-label="Preview of %s">`,
		-pad, -pad+10, w+2*pad, h+2*pad-10, html.EscapeString(t.Name))
	color := t.Color
	if color == "" {
		color = "#334155"
	}
	fmt.Fprintf(&b, `<rect class="body" x="0" y="0" width="%d" height="%d" rx="6" fill="%s"/>`, w, h, html.EscapeString(color))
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
