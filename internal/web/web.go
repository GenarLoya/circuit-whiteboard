// Package web serves the browser UI: server-rendered pages and htmx
// fragments, plus static assets (htmx, canvas.js, CSS).
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"

	"circuitwb/internal/api"
	"circuitwb/internal/circuit"
	"circuitwb/internal/library"
	"circuitwb/internal/model"
	"circuitwb/internal/server"
	"circuitwb/internal/workspace"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Web holds the UI handlers.
type Web struct {
	app *server.App
	tpl *template.Template
	log *slog.Logger
}

type sideOpt struct{ V, L string }

func funcs() template.FuncMap {
	return template.FuncMap{
		"join":      strings.Join,
		"footprint": footprintJSON,
		"sides":     func() []sideOpt { return []sideOpt{{"l", "left"}, {"r", "right"}, {"t", "top"}, {"b", "bottom"}} },
		"propTypes": func() []string { return []string{library.PropString, library.PropNumber, library.PropEnum} },
		"pinRow": func(p library.Pin, roles []string) map[string]any {
			return map[string]any{"Pin": p, "Roles": roles}
		},
	}
}

// Mount registers the UI routes.
func Mount(app *server.App, mux *http.ServeMux) {
	tpl := template.Must(template.New("").Funcs(funcs()).ParseFS(templateFS, "templates/*.html"))
	w := &Web{app: app, tpl: tpl, log: app.Log}
	static, _ := fs.Sub(staticFS, "static")
	fileServer := http.FileServer(http.FS(static))
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Cache-Control", "public, max-age=3600")
		fileServer.ServeHTTP(rw, r)
	})))
	mux.HandleFunc("GET /{$}", w.home)
	mux.HandleFunc("GET /fragments/workspaces", w.workspaceList)
	mux.HandleFunc("POST /workspaces", w.createWorkspace)
	mux.HandleFunc("DELETE /workspaces/{id}", w.deleteWorkspace)
	mux.HandleFunc("GET /whiteboard/{uuid}", w.editor)
	mux.HandleFunc("GET /whiteboard/{uuid}/panel/palette", w.palette)
	mux.HandleFunc("GET /whiteboard/{uuid}/panel/props", w.props)
	mux.HandleFunc("POST /whiteboard/{uuid}/panel/props", w.saveProps)
	mux.HandleFunc("POST /whiteboard/{uuid}/panel/rename", w.rename)
	mux.HandleFunc("GET /whiteboard/{uuid}/panel/netlist", w.netlistPanel)
	mux.HandleFunc("GET /whiteboard/{uuid}/panel/guide", w.guidePanel)
	mux.HandleFunc("GET /whiteboard/{uuid}/panel/checks", w.checksPanel)
	mux.HandleFunc("GET /components", w.components)
	mux.HandleFunc("GET /components/new", w.componentForm)
	mux.HandleFunc("GET /components/{id}/edit", w.componentForm)
	mux.HandleFunc("GET /components/pin-row", w.pinRow)
	mux.HandleFunc("GET /components/prop-row", w.propRow)
	mux.HandleFunc("POST /components/preview", w.preview)
	mux.HandleFunc("POST /components/save", w.saveComponent)
	mux.HandleFunc("POST /components/import", w.importComponent)
	mux.HandleFunc("DELETE /components/{id}", w.deleteComponent)
}

// assetVersion busts browser caches across releases.
// assetVersion is a hash of the embedded static files, so browsers fetch new
// assets after every rebuild that changes them (they are cached for an hour).
var assetVersion = sync.OnceValue(func() string {
	h := sha256.New()
	_ = fs.WalkDir(staticFS, "static", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := staticFS.ReadFile(path)
		if err != nil {
			return err
		}
		io.WriteString(h, path)
		h.Write(b)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:12]
})

type page struct {
	Title        string
	AssetVersion string
	BaseURL      string
	MCPURL       string
}

func (w *Web) page(r *http.Request, title string) page {
	base := w.app.BaseURL(r)
	return page{Title: title, AssetVersion: assetVersion(), BaseURL: base, MCPURL: base + "/mcp"}
}

func (w *Web) render(rw http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := w.tpl.ExecuteTemplate(&buf, name, data); err != nil {
		w.log.Error("template", "name", name, "err", err)
		http.Error(rw, "template error", http.StatusInternalServerError)
		return
	}
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.WriteHeader(status)
	rw.Write(buf.Bytes())
}

// notifyError makes htmx skip the swap and shows a toast (see common.js).
func notifyError(rw http.ResponseWriter, msg string) {
	b, _ := json.Marshal(map[string]string{"cw:error": msg})
	rw.Header().Set("HX-Reswap", "none")
	rw.Header().Set("HX-Trigger", string(b))
	rw.WriteHeader(http.StatusOK)
}

func errMessage(err error) string {
	var we *workspace.Error
	if errors.As(err, &we) {
		return we.Message
	}
	var iu *library.InUseError
	if errors.As(err, &iu) {
		return iu.Message + ": " + strings.Join(iu.Items, "; ")
	}
	var ve *library.ValidationError
	if errors.As(err, &ve) {
		return ve.Error()
	}
	if errors.Is(err, library.ErrReadOnly) || errors.Is(err, library.ErrExists) || errors.Is(err, library.ErrNotFound) {
		return err.Error()
	}
	return "Something went wrong: " + err.Error()
}

// ---------- home ----------

type homeData struct {
	page
	Workspaces []workspace.Summary
}

func (w *Web) homeData(r *http.Request) (homeData, error) {
	list, err := w.app.WS.List(r.Context())
	return homeData{page: w.page(r, "Workspaces"), Workspaces: list}, err
}

func (w *Web) home(rw http.ResponseWriter, r *http.Request) {
	d, err := w.homeData(r)
	if err != nil {
		http.Error(rw, err.Error(), 500)
		return
	}
	w.render(rw, 200, "home", d)
}

func (w *Web) workspaceList(rw http.ResponseWriter, r *http.Request) {
	d, err := w.homeData(r)
	if err != nil {
		http.Error(rw, err.Error(), 500)
		return
	}
	w.render(rw, 200, "workspace-list", d)
}

func (w *Web) createWorkspace(rw http.ResponseWriter, r *http.Request) {
	ws, err := w.app.WS.Create(r.Context(), r.FormValue("name"), r.FormValue("description"))
	if err != nil {
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(rw, template.HTMLEscapeString(errMessage(err)))
		return
	}
	loc := "/whiteboard/" + ws.ID
	if r.Header.Get("HX-Request") != "" {
		rw.Header().Set("HX-Redirect", loc)
		return
	}
	http.Redirect(rw, r, loc, http.StatusSeeOther)
}

func (w *Web) deleteWorkspace(rw http.ResponseWriter, r *http.Request) {
	if err := w.app.WS.Delete(r.Context(), r.PathValue("id")); err != nil {
		notifyError(rw, errMessage(err))
		return
	}
	rw.WriteHeader(http.StatusOK) // empty body replaces the row
}

// ---------- editor ----------

type editorData struct {
	page
	WS         *model.Snapshot
	ShareLink  string
	Groups     []group
	Breadboard bool // which view opens first
}

type group struct {
	Category string
	Types    []*library.ComponentType
}

func groups(types []*library.ComponentType) []group {
	order := map[string]int{"microcontroller": 0, "passive": 1, "input": 2, "output": 3, "sensor": 4, "display": 5, "actuator": 6, "power": 7}
	byCat := map[string][]*library.ComponentType{}
	for _, t := range types {
		byCat[t.Category] = append(byCat[t.Category], t)
	}
	var out []group
	for c, ts := range byCat {
		out = append(out, group{c, ts})
	}
	sort.Slice(out, func(i, j int) bool {
		oi, ok1 := order[out[i].Category]
		oj, ok2 := order[out[j].Category]
		if !ok1 {
			oi = 100
		}
		if !ok2 {
			oj = 100
		}
		if oi != oj {
			return oi < oj
		}
		return out[i].Category < out[j].Category
	})
	return out
}

func (w *Web) snapshot(rw http.ResponseWriter, r *http.Request) (*model.Snapshot, bool) {
	snap, err := w.app.WS.Get(r.Context(), r.PathValue("uuid"))
	if err != nil {
		if workspace.IsNotFound(err) {
			http.Error(rw, "workspace not found", http.StatusNotFound)
		} else {
			http.Error(rw, err.Error(), http.StatusInternalServerError)
		}
		return nil, false
	}
	return snap, true
}

func (w *Web) editor(rw http.ResponseWriter, r *http.Request) {
	snap, err := w.app.WS.Get(r.Context(), r.PathValue("uuid"))
	if err != nil {
		if workspace.IsNotFound(err) {
			w.render(rw, http.StatusNotFound, "notfound", struct {
				page
				Path string
			}{w.page(r, "Not found"), r.URL.Path})
			return
		}
		http.Error(rw, err.Error(), 500)
		return
	}
	p := w.page(r, snap.Name)
	w.render(rw, 200, "editor", editorData{page: p, WS: snap, ShareLink: p.BaseURL + "/whiteboard/" + snap.ID,
		Groups: groups(w.app.Lib.List()), Breadboard: r.URL.Query().Get("view") == "breadboard"})
}

func (w *Web) palette(rw http.ResponseWriter, r *http.Request) {
	w.render(rw, 200, "palette", editorData{Groups: groups(w.app.Lib.Search(r.URL.Query().Get("q")))})
}

type pinInfo struct {
	library.Pin
	Net string
}

type propsData struct {
	WS       *model.Snapshot
	Inst     *model.Instance
	Type     *library.ComponentType
	Pins     []pinInfo
	Wire     *model.Wire
	From, To string
	Net      string
	Colors   []string
	Error    string
}

var wireColors = []string{"", "#ef4444", "#111827", "#f97316", "#facc15", "#22c55e", "#3b82f6", "#a855f7", "#f8fafc"}

func (w *Web) renderProps(rw http.ResponseWriter, snap *model.Snapshot, sel, errMsg string) {
	kind, id, _ := strings.Cut(sel, ":")
	nl := circuit.Build(snap, w.app.Lib)
	switch kind {
	case "c":
		in, _ := snap.Instance(id)
		if in == nil {
			break
		}
		t, ok := w.app.Lib.Get(in.TypeID)
		if !ok {
			t = &library.ComponentType{ID: in.TypeID, Name: in.TypeID + " (missing type)"}
		}
		d := propsData{WS: snap, Inst: in, Type: t, Error: errMsg}
		for _, p := range t.Pins {
			d.Pins = append(d.Pins, pinInfo{p, nl.NetOf(in.ID, p.ID)})
		}
		w.render(rw, 200, "props-component", d)
		return
	case "w":
		wr, _ := snap.Wire(id)
		if wr == nil {
			break
		}
		end := func(e model.Endpoint) string {
			in, _ := snap.Instance(e.Instance)
			if in == nil {
				return e.String()
			}
			label := e.Pin
			if t, ok := w.app.Lib.Get(in.TypeID); ok {
				if p, ok := t.Pin(e.Pin); ok {
					label = p.Label
				}
			}
			return in.Designator + "." + label
		}
		w.render(rw, 200, "props-wire", propsData{WS: snap, Wire: wr, From: end(wr.A), To: end(wr.B),
			Net: nl.NetOf(wr.A.Instance, wr.A.Pin), Colors: wireColors, Error: errMsg})
		return
	}
	w.render(rw, 200, "props-empty", propsData{WS: snap, Error: errMsg})
}

func (w *Web) props(rw http.ResponseWriter, r *http.Request) {
	snap, ok := w.snapshot(rw, r)
	if !ok {
		return
	}
	w.renderProps(rw, snap, r.URL.Query().Get("sel"), "")
}

func (w *Web) saveProps(rw http.ResponseWriter, r *http.Request) {
	snap, ok := w.snapshot(rw, r)
	if !ok {
		return
	}
	sel := r.URL.Query().Get("sel")
	kind, id, _ := strings.Cut(sel, ":")
	if err := r.ParseForm(); err != nil {
		w.renderProps(rw, snap, sel, "invalid form")
		return
	}
	var op workspace.Op
	switch kind {
	case "c":
		in, _ := snap.Instance(id)
		if in == nil {
			w.renderProps(rw, snap, "", "That part was removed by someone else.")
			return
		}
		// Send only changed fields so concurrent edits to other fields survive.
		op = workspace.Op{Op: workspace.OpUpdateComponent, ID: id}
		if d := strings.TrimSpace(r.FormValue("designator")); d != "" && d != in.Designator {
			op.Designator = &d
		}
		for k, vs := range r.PostForm {
			if key, ok := strings.CutPrefix(k, "prop."); ok && len(vs) > 0 && vs[0] != in.Props[key] {
				if op.Props == nil {
					op.Props = map[string]string{}
				}
				op.Props[key] = vs[0]
			}
		}
		if op.Designator == nil && op.Props == nil {
			w.renderProps(rw, snap, sel, "")
			return
		}
	case "w":
		wr, _ := snap.Wire(id)
		if wr == nil {
			w.renderProps(rw, snap, "", "That wire was removed by someone else.")
			return
		}
		op = workspace.Op{Op: workspace.OpUpdateWire, ID: id}
		if c := r.FormValue("color"); c != wr.Color {
			op.Color = &c
		}
		if l := strings.TrimSpace(r.FormValue("label")); l != wr.Label {
			op.Label = &l
		}
		if op.Color == nil && op.Label == nil {
			w.renderProps(rw, snap, sel, "")
			return
		}
	default:
		w.renderProps(rw, snap, "", "")
		return
	}
	if _, err := w.app.WS.Apply(r.Context(), snap.ID, api.ActorFromRequest(r), nil, []workspace.Op{op}); err != nil {
		cur, _ := w.app.WS.Get(r.Context(), snap.ID)
		if cur == nil {
			cur = snap
		}
		w.renderProps(rw, cur, sel, errMessage(err))
		return
	}
	cur, _ := w.app.WS.Get(r.Context(), snap.ID)
	w.renderProps(rw, cur, sel, "")
}

func (w *Web) rename(rw http.ResponseWriter, r *http.Request) {
	snap, ok := w.snapshot(rw, r)
	if !ok {
		return
	}
	op := workspace.Op{Op: workspace.OpRenameWorkspace}
	if n := strings.TrimSpace(r.FormValue("name")); n != snap.Name {
		op.Name = &n
	}
	if d, ok := r.Form["description"]; ok && strings.TrimSpace(d[0]) != snap.Description {
		v := strings.TrimSpace(d[0])
		op.Description = &v
	}
	msg := ""
	if op.Name != nil || op.Description != nil {
		if _, err := w.app.WS.Apply(r.Context(), snap.ID, api.ActorFromRequest(r), nil, []workspace.Op{op}); err != nil {
			msg = errMessage(err)
		}
	}
	cur, _ := w.app.WS.Get(r.Context(), snap.ID)
	if cur == nil {
		cur = snap
	}
	w.renderProps(rw, cur, "", msg)
}

func (w *Web) netlistPanel(rw http.ResponseWriter, r *http.Request) {
	snap, ok := w.snapshot(rw, r)
	if !ok {
		return
	}
	w.render(rw, 200, "netlist", map[string]any{"WS": snap, "Netlist": circuit.Build(snap, w.app.Lib)})
}

func (w *Web) guidePanel(rw http.ResponseWriter, r *http.Request) {
	snap, ok := w.snapshot(rw, r)
	if !ok {
		return
	}
	w.render(rw, 200, "guide", map[string]any{"WS": snap, "Steps": circuit.Guide(snap, w.app.Lib)})
}

func (w *Web) checksPanel(rw http.ResponseWriter, r *http.Request) {
	snap, ok := w.snapshot(rw, r)
	if !ok {
		return
	}
	w.render(rw, 200, "checks", map[string]any{"WS": snap, "Warnings": circuit.Check(snap, w.app.Lib)})
}

// ---------- component library ----------

func (w *Web) components(rw http.ResponseWriter, r *http.Request) {
	var custom, builtin []*library.ComponentType
	for _, t := range w.app.Lib.List() {
		if t.Builtin {
			builtin = append(builtin, t)
		} else {
			custom = append(custom, t)
		}
	}
	w.render(rw, 200, "components", map[string]any{"Title": "Component library", "AssetVersion": assetVersion(),
		"Custom": custom, "Builtin": builtin})
}

type formData struct {
	page
	Def        library.ComponentType
	Editing    bool
	Return     string
	Roles      []string
	Caps       []string
	Categories []string
	Preview    template.HTML
}

func safeReturn(s string) string {
	if strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "//") {
		return s
	}
	return ""
}

func (w *Web) categories() []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range w.app.Lib.List() {
		if !seen[t.Category] {
			seen[t.Category] = true
			out = append(out, t.Category)
		}
	}
	sort.Strings(out)
	return out
}

func (w *Web) componentForm(rw http.ResponseWriter, r *http.Request) {
	d := formData{page: w.page(r, "Component"), Return: safeReturn(r.URL.Query().Get("return")),
		Roles: library.KnownRoles(), Caps: library.KnownCaps(), Categories: w.categories()}
	if id := r.PathValue("id"); id != "" {
		t, ok := w.app.Lib.Get(id)
		if !ok || t.Builtin {
			http.Error(rw, "custom component not found", http.StatusNotFound)
			return
		}
		d.Def, d.Editing = *t, true
	} else if from := r.URL.Query().Get("from"); from != "" {
		if t, ok := w.app.Lib.Get(from); ok {
			d.Def = *t
			d.Def.ID = t.ID + "-custom"
			d.Def.Name = t.Name + " (custom)"
			d.Def.Builtin = false
		}
	} else {
		d.Def = library.ComponentType{Category: "sensor", Prefix: "U", Pins: []library.Pin{
			{ID: "VCC", Label: "VCC", Side: "l", Role: library.RolePowerIn},
			{ID: "GND", Label: "GND", Side: "l", Role: library.RoleGround},
		}}
	}
	def := d.Def
	autoLayout(&def)
	d.Preview = SymbolSVG(&def)
	w.render(rw, 200, "component-form", d)
}

func (w *Web) pinRow(rw http.ResponseWriter, r *http.Request) {
	w.render(rw, 200, "pin-row", map[string]any{"Pin": library.Pin{Side: "l", Role: library.RoleDigitalIO}, "Roles": library.KnownRoles()})
}

func (w *Web) propRow(rw http.ResponseWriter, r *http.Request) {
	w.render(rw, 200, "prop-row", library.Property{Type: library.PropString})
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func at(vs []string, i int) string {
	if i < len(vs) {
		return strings.TrimSpace(vs[i])
	}
	return ""
}

// parseForm builds a definition from the editor form. Empty offsets and
// sizes are filled by autoLayout.
func parseForm(r *http.Request) library.ComponentType {
	r.ParseForm()
	f := r.PostForm
	t := library.ComponentType{
		ID: strings.TrimSpace(f.Get("id")), Name: strings.TrimSpace(f.Get("name")),
		Category: strings.ToLower(strings.TrimSpace(f.Get("category"))), Prefix: strings.ToUpper(strings.TrimSpace(f.Get("prefix"))),
		Description: strings.TrimSpace(f.Get("description")), Tags: splitList(f.Get("tags")), Color: f.Get("color"),
	}
	t.Width, _ = strconv.Atoi(f.Get("width"))
	t.Height, _ = strconv.Atoi(f.Get("height"))
	ids := f["pin_id"]
	for i := range ids {
		p := library.Pin{ID: at(ids, i), Label: at(f["pin_label"], i), Side: at(f["pin_side"], i), Role: at(f["pin_role"], i),
			Caps: splitList(at(f["pin_caps"], i)), Required: at(f["pin_required"], i) == "1", InternalNet: at(f["pin_net"], i)}
		if p.ID == "" {
			continue
		}
		if p.Label == "" {
			p.Label = p.ID
		}
		p.Offset, _ = strconv.Atoi(at(f["pin_offset"], i))
		p.Voltage, _ = strconv.ParseFloat(at(f["pin_voltage"], i), 64)
		t.Pins = append(t.Pins, p)
	}
	keys := f["prop_key"]
	for i := range keys {
		pr := library.Property{Key: at(keys, i), Label: at(f["prop_label"], i), Type: at(f["prop_type"], i),
			Default: at(f["prop_default"], i), Unit: at(f["prop_unit"], i), Options: splitList(at(f["prop_options"], i))}
		if pr.Key == "" {
			continue
		}
		if pr.Label == "" {
			pr.Label = pr.Key
		}
		t.Props = append(t.Props, pr)
	}
	// The form does not edit the footprint; a hidden field carries it through.
	if raw := f.Get("footprint"); raw != "" {
		var fp library.Footprint
		if json.Unmarshal([]byte(raw), &fp) == nil {
			t.Footprint = &fp
		}
	}
	return t
}

// footprintJSON encodes a footprint for the component form's hidden field.
func footprintJSON(fp *library.Footprint) string {
	if fp == nil {
		return ""
	}
	b, _ := json.Marshal(fp)
	return string(b)
}

// autoLayout fills missing pin offsets (20-unit spacing per side) and sizes.
func autoLayout(t *library.ComponentType) {
	next := map[string]int{}
	for _, p := range t.Pins {
		if p.Offset > next[p.Side] {
			next[p.Side] = p.Offset
		}
	}
	for i := range t.Pins {
		p := &t.Pins[i]
		if p.Side == "" {
			p.Side = library.SideLeft
		}
		if p.Offset <= 0 {
			next[p.Side] += 20
			p.Offset = next[p.Side]
		}
	}
	maxV, maxH := 0, 0
	for _, p := range t.Pins {
		switch p.Side {
		case library.SideLeft, library.SideRight:
			maxV = max(maxV, p.Offset)
		default:
			maxH = max(maxH, p.Offset)
		}
	}
	if t.Width <= 0 {
		t.Width = max(80, maxH+20)
	}
	if t.Height <= 0 {
		t.Height = max(40, maxV+20)
	}
}

func (w *Web) preview(rw http.ResponseWriter, r *http.Request) {
	t := parseForm(r)
	if t.Name == "" {
		t.Name = "New component"
	}
	autoLayout(&t)
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(rw, string(SymbolSVG(&t)))
}

func (w *Web) saveComponent(rw http.ResponseWriter, r *http.Request) {
	t := parseForm(r)
	autoLayout(&t)
	var err error
	if editing := r.PostForm.Get("editing"); editing != "" {
		_, err = w.app.Lib.Update(r.Context(), editing, t)
	} else {
		_, err = w.app.Lib.Create(r.Context(), t)
	}
	if err != nil {
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(rw, `<p class="error-text">%s</p>`, template.HTMLEscapeString(errMessage(err)))
		return
	}
	dest := safeReturn(r.PostForm.Get("return"))
	if dest == "" {
		dest = "/components"
	}
	rw.Header().Set("HX-Redirect", dest)
}

func (w *Web) importComponent(rw http.ResponseWriter, r *http.Request) {
	var data []byte
	if err := r.ParseMultipartForm(1 << 20); err == nil {
		if f, _, err := r.FormFile("file"); err == nil {
			data, _ = io.ReadAll(io.LimitReader(f, 1<<20))
			f.Close()
		}
	}
	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte(r.FormValue("json"))
	}
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	if len(bytes.TrimSpace(data)) == 0 {
		fmt.Fprint(rw, `<p class="error-text">Choose a JSON file or paste a definition.</p>`)
		return
	}
	overwrite, _ := strconv.ParseBool(r.FormValue("overwrite"))
	t, err := w.app.Lib.Import(r.Context(), data, overwrite)
	if err != nil {
		fmt.Fprintf(rw, `<p class="error-text">%s</p>`, template.HTMLEscapeString(errMessage(err)))
		return
	}
	rw.Header().Set("HX-Redirect", "/components/"+url.PathEscape(t.ID)+"/edit")
}

func (w *Web) deleteComponent(rw http.ResponseWriter, r *http.Request) {
	if err := w.app.Lib.Delete(r.Context(), r.PathValue("id")); err != nil {
		notifyError(rw, errMessage(err))
		return
	}
	rw.WriteHeader(http.StatusOK)
}
