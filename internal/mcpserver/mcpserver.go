// Package mcpserver exposes the whiteboard to AI agents over the Model
// Context Protocol. Every edit goes through the same workspace service as the
// web UI, so it is validated, revisioned and broadcast live to browsers.
// Agents never receive push notifications; they read when they need to.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"circuitwb/internal/breadboard"
	"circuitwb/internal/circuit"
	"circuitwb/internal/library"
	"circuitwb/internal/model"
	"circuitwb/internal/server"
	"circuitwb/internal/workspace"
)

// Name is the MCP server implementation name.
const Name = "circuitwb"

const instructions = `Circuit whiteboard: a shared wiring diagram that a human edits in a browser at the same time as you.
Workspaces are addressed by id or by their share link (http://<host>/whiteboard/<uuid>); every workspace tool accepts either.
Typical flows:
- Firmware from a human's circuit: open_workspace, then get_netlist (pin map: which MCU GPIO connects to which part), then write code.
- Model a circuit for the human: search_components, then apply_operations with add_component (use "ref" names) and add_wire ops in one batch; omit x/y for automatic layout; then get_wiring_guide and check_circuit.
- Lay a circuit out on breadboards with solid-core cables cut to length: apply_operations with add_board, place_part and auto_wire, then get_breadboard for holes and checks and get_cut_list for the cable lengths.
Pins are written COMPONENT.PIN, e.g. "U1.GPIO4" or "D1.anode"; pin labels work too.
You get no live notifications: call get_changes(since_revision) or open_workspace to see what the human changed.`

// Mount adds /mcp to the server.
func Mount(app *server.App, mux *http.ServeMux) {
	srv := New(app)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Logger: app.Log})
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Tool handlers see request headers; pass the public base URL for share links.
		r.Header.Set(baseHeader, app.BaseURL(r))
		h.ServeHTTP(w, r)
	})
	mux.Handle("/mcp", wrapped)
	mux.Handle("/mcp/", wrapped)
}

const baseHeader = "X-Circuitwb-Base-Url"

// Backend is what the tools need.
type Backend struct {
	WS       *workspace.Service
	Lib      *library.Store
	Touch    func(workspaceID, agentName string)
	Fallback func() string
}

// New builds the MCP server for an app.
func New(app *server.App) *mcp.Server {
	return NewWithBackend(&Backend{WS: app.WS, Lib: app.Lib, Touch: app.Presence.TouchAgent, Fallback: app.FallbackBaseURL})
}

// NewWithBackend builds the MCP server (tests use it directly).
func NewWithBackend(b *Backend) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: Name, Title: "Circuit whiteboard", Version: server.Version},
		&mcp.ServerOptions{Instructions: instructions})
	t := &tools{b: b}
	t.register(s)
	return s
}

type tools struct{ b *Backend }

func (t *tools) baseURL(req *mcp.CallToolRequest) string {
	if req != nil && req.Extra != nil && req.Extra.Header != nil {
		if v := req.Extra.Header.Get(baseHeader); v != "" {
			return v
		}
	}
	return t.b.Fallback()
}

func actorOf(req *mcp.CallToolRequest) model.Actor {
	name := "agent"
	if req != nil && req.Session != nil {
		if p := req.Session.InitializeParams(); p != nil && p.ClientInfo != nil && p.ClientInfo.Name != "" {
			name = p.ClientInfo.Name
		}
	}
	return model.Actor{Name: name, Kind: model.ActorAgent}.Normalize()
}

// ResolveWorkspace accepts a UUID, a share link (…/whiteboard/<uuid>) or an
// API URL (…/api/v1/workspaces/<uuid>).
func ResolveWorkspace(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", errors.New(`"workspace" is required: pass the workspace id or its share link`)
	}
	if workspace.ValidID(strings.ToLower(ref)) {
		return strings.ToLower(ref), nil
	}
	path := ref
	if u, err := url.Parse(ref); err == nil && u.Path != "" {
		path = u.Path
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range parts {
		if (p == "whiteboard" || p == "workspaces") && i+1 < len(parts) && workspace.ValidID(strings.ToLower(parts[i+1])) {
			return strings.ToLower(parts[i+1]), nil
		}
	}
	return "", fmt.Errorf("%q is not a workspace id or share link (expected …/whiteboard/<uuid>)", ref)
}

func (t *tools) open(ctx context.Context, req *mcp.CallToolRequest, ref string) (*model.Snapshot, error) {
	id, err := ResolveWorkspace(ref)
	if err != nil {
		return nil, err
	}
	snap, err := t.b.WS.Get(ctx, id)
	if err != nil {
		return nil, toolErr(err)
	}
	if t.b.Touch != nil {
		t.b.Touch(id, actorOf(req).Name)
	}
	return snap, nil
}

// toolErr turns a domain error into an agent-readable error.
func toolErr(err error) error {
	var we *workspace.Error
	if errors.As(err, &we) {
		var b strings.Builder
		fmt.Fprintf(&b, "%s: %s", we.Code, we.Message)
		if we.OpIndex != nil {
			fmt.Fprintf(&b, " (operation index %d; nothing was applied)", *we.OpIndex)
		}
		if len(we.ValidPins) > 0 {
			fmt.Fprintf(&b, "\nvalid pins: %s", strings.Join(we.ValidPins, ", "))
		}
		if we.Code == workspace.CodeRevisionConflict {
			fmt.Fprintf(&b, "\ncurrent revision: %d — re-read the workspace and retry", we.Revision)
		}
		return errors.New(b.String())
	}
	var ve *library.ValidationError
	if errors.As(err, &ve) {
		return fmt.Errorf("validation_failed: %s", ve.Error())
	}
	return err
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// ---------- inputs ----------

type wsIn struct {
	Workspace string `json:"workspace" jsonschema:"workspace id or share link (http://host/whiteboard/<uuid>)"`
}

type createWSIn struct {
	Name        string `json:"name" jsonschema:"workspace name"`
	Description string `json:"description,omitempty" jsonschema:"optional description"`
}

type changesIn struct {
	Workspace     string `json:"workspace" jsonschema:"workspace id or share link"`
	SinceRevision int64  `json:"since_revision" jsonschema:"return operations after this revision (use the revision you last saw)"`
}

type searchIn struct {
	Query string `json:"query,omitempty" jsonschema:"words matched against name, id, category and tags; empty lists everything"`
}

type typeIn struct {
	Type string `json:"type" jsonschema:"component type id, e.g. esp32-devkit-v1"`
}

type createTypeIn struct {
	// A free-form object: the library validates it and returns precise errors.
	Definition map[string]any `json:"definition" jsonschema:"component type definition, same format as get_component output: id, name, category, prefix, width, height, pins[{id,label,side(l|r|t|b),offset,role,caps,voltage,required,internalNet}], props[{key,label,type,default,unit,options}]"`
}

type addComponentIn struct {
	Workspace    string            `json:"workspace" jsonschema:"workspace id or share link"`
	Type         string            `json:"type" jsonschema:"component type id from search_components"`
	Designator   string            `json:"designator,omitempty" jsonschema:"optional reference designator, e.g. R1; assigned automatically if omitted"`
	X            *float64          `json:"x,omitempty" jsonschema:"optional canvas x; omit x and y for automatic layout"`
	Y            *float64          `json:"y,omitempty" jsonschema:"optional canvas y"`
	Rotation     *int              `json:"rotation,omitempty" jsonschema:"0, 90, 180 or 270"`
	Props        map[string]string `json:"props,omitempty" jsonschema:"property values, e.g. {\"resistance\": \"220Ω\"}"`
	BaseRevision *int64            `json:"base_revision,omitempty" jsonschema:"optional: reject if the touched entities changed after this revision"`
}

type updateComponentIn struct {
	Workspace    string            `json:"workspace" jsonschema:"workspace id or share link"`
	Component    string            `json:"component" jsonschema:"designator (e.g. U1) or component id"`
	Designator   string            `json:"designator,omitempty" jsonschema:"new designator"`
	X            *float64          `json:"x,omitempty"`
	Y            *float64          `json:"y,omitempty"`
	Rotation     *int              `json:"rotation,omitempty" jsonschema:"0, 90, 180 or 270"`
	Props        map[string]string `json:"props,omitempty" jsonschema:"property values to set"`
	BaseRevision *int64            `json:"base_revision,omitempty"`
}

type removeComponentIn struct {
	Workspace string `json:"workspace" jsonschema:"workspace id or share link"`
	Component string `json:"component" jsonschema:"designator (e.g. R1) or component id; its wires are removed too"`
}

type connectIn struct {
	Workspace string `json:"workspace" jsonschema:"workspace id or share link"`
	From      string `json:"from" jsonschema:"COMPONENT.PIN, e.g. U1.GPIO4 (pin id or label)"`
	To        string `json:"to" jsonschema:"COMPONENT.PIN, e.g. R1.1 or D1.anode"`
	Color     string `json:"color,omitempty" jsonschema:"optional wire color (CSS name or #hex), e.g. red for power, black for ground"`
	Label     string `json:"label,omitempty" jsonschema:"optional wire/net label"`
}

type disconnectIn struct {
	Workspace string `json:"workspace" jsonschema:"workspace id or share link"`
	Wire      string `json:"wire,omitempty" jsonschema:"wire id; or give from and to"`
	From      string `json:"from,omitempty" jsonschema:"COMPONENT.PIN"`
	To        string `json:"to,omitempty" jsonschema:"COMPONENT.PIN"`
}

// opIn is the MCP form of a batch operation (endpoints as strings).
type opIn struct {
	Op          string            `json:"op" jsonschema:"add_component | update_component | remove_component | add_wire | update_wire | remove_wire | rename_workspace; breadboard layout: add_board | update_board | remove_board | place_part | unplace_part | add_cable | update_cable | remove_cable | auto_wire | update_cut_settings"`
	Ref         string            `json:"ref,omitempty" jsonschema:"add_component: a name to refer to this part later in the same batch (e.g. led), usable as led.anode; add_board: a name for the board"`
	ID          string            `json:"id,omitempty" jsonschema:"target of update/remove: designator, component id, batch ref, wire id, board id (BB1) or cable id; place_part and unplace_part: the component"`
	Type        string            `json:"type,omitempty" jsonschema:"add_component: component type id"`
	Designator  string            `json:"designator,omitempty"`
	X           *float64          `json:"x,omitempty" jsonschema:"canvas position; for boards and place_part a whole number of hole pitches"`
	Y           *float64          `json:"y,omitempty"`
	Rotation    *int              `json:"rotation,omitempty"`
	Props       map[string]string `json:"props,omitempty"`
	A           string            `json:"a,omitempty" jsonschema:"add_wire: COMPONENT.PIN (designator or ref, pin id or label); add_cable, update_cable: BOARD.HOLE such as BB1.a12 or BB1.top+12, or COMPONENT.PIN of an off-board part"`
	B           string            `json:"b,omitempty" jsonschema:"the other end, same format as a"`
	Color       string            `json:"color,omitempty"`
	Label       string            `json:"label,omitempty"`
	Name        string            `json:"name,omitempty" jsonschema:"rename_workspace: new name"`
	Description string            `json:"description,omitempty"`

	Kind       string         `json:"kind,omitempty" jsonschema:"add_board: 830, 400 or 170 points (170 has no rails)"`
	SplitRails *bool          `json:"split_rails,omitempty" jsonschema:"add_board, update_board: the power rails are interrupted in the middle"`
	Mode       string         `json:"mode,omitempty" jsonschema:"place_part: seated (default), off-board (beside the boards, position optional) or rail (breadboard-power-rail parts)"`
	At         string         `json:"at,omitempty" jsonschema:"place_part: hole of the part's first pin, e.g. BB1.b5; for rail mode BB1.top or BB1.bottom"`
	At2        string         `json:"at2,omitempty" jsonschema:"place_part: hole of the second lead of a resistor, LED or similar"`
	Bends      *[]model.Point `json:"bends,omitempty" jsonschema:"add_cable, update_cable: fixed bend points in hole pitches; omit for automatic routing"`
	Auto       *bool          `json:"auto,omitempty" jsonschema:"update_cable: true returns the cable to automatic routing"`
	Measured   *[]float64     `json:"measured,omitempty" jsonschema:"update_cable: measured mm per segment, 0 keeps the calculated length"`
	Cut        *bool          `json:"cut,omitempty" jsonschema:"update_cable: the cable has been cut; freezes its route and length"`
	TipMM      *float64       `json:"tip_mm,omitempty" jsonschema:"update_cut_settings: stripped length at each end, 0-50"`
	SlackMM    *float64       `json:"slack_mm,omitempty" jsonschema:"update_cut_settings: extra length per cable, 0-50"`
}

type applyIn struct {
	Workspace    string `json:"workspace" jsonschema:"workspace id or share link"`
	Operations   []opIn `json:"operations" jsonschema:"applied atomically as one revision; if any fails none is applied"`
	BaseRevision *int64 `json:"base_revision,omitempty"`
}

func (o opIn) toOp() (workspace.Op, error) {
	op := workspace.Op{Op: o.Op, Ref: o.Ref, ID: o.ID, Type: o.Type, X: o.X, Y: o.Y, Rotation: o.Rotation, Props: o.Props,
		Kind: o.Kind, SplitRails: o.SplitRails, Mode: o.Mode, At: o.At, At2: o.At2, Bends: o.Bends, Auto: o.Auto,
		Measured: o.Measured, Cut: o.Cut, TipMM: o.TipMM, SlackMM: o.SlackMM}
	if o.Designator != "" {
		op.Designator = &o.Designator
	}
	if o.Color != "" {
		op.Color = &o.Color
	}
	if o.Label != "" {
		op.Label = &o.Label
	}
	if o.Name != "" {
		op.Name = &o.Name
	}
	if o.Description != "" {
		op.Description = &o.Description
	}
	for _, e := range []struct {
		s   string
		dst **workspace.EndpointRef
	}{{o.A, &op.A}, {o.B, &op.B}} {
		// update_cable may move one end only
		if e.s == "" && (o.Op == workspace.OpUpdateCable || o.A == o.B) {
			continue
		}
		p, err := workspace.ParseEndpoint(e.s)
		if err != nil {
			return op, err
		}
		*e.dst = &p
	}
	return op, nil
}

// ---------- tools ----------

func (t *tools) register(s *mcp.Server) {
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true}
	add := func(name, desc string, ann *mcp.ToolAnnotations) *mcp.Tool {
		return &mcp.Tool{Name: name, Description: desc, Annotations: ann}
	}
	mcp.AddTool(s, add("list_workspaces", "List all workspaces with their share links and revisions.", ro), t.listWorkspaces)
	mcp.AddTool(s, add("create_workspace", "Create a new empty workspace and return its share link (give it to the human so they can watch).", nil), t.createWorkspace)
	mcp.AddTool(s, add("open_workspace", "Read a workspace by id or share link: components (designator, type, position, properties), wires and current revision. Marks you as present in the human's whiteboard.", ro), t.openWorkspace)
	mcp.AddTool(s, add("get_changes", "List operations after a revision (who changed what), to learn what the human edited since you last looked.", ro), t.getChanges)
	mcp.AddTool(s, add("search_components", "Search the component library (prebuilt and custom parts). Returns type ids to use with add_component.", ro), t.searchComponents)
	mcp.AddTool(s, add("get_component", "Get a component type definition: every pin with id, label, role, capabilities (pwm, adc, i2c-sda, …) and voltage level, plus configurable properties.", ro), t.getComponent)
	mcp.AddTool(s, add("create_component_type", "Add a custom component type to the library (for parts not in the catalog).", nil), t.createComponentType)
	mcp.AddTool(s, add("add_component", "Place one component. Omit x/y to let the server lay it out. Prefer apply_operations to build a whole circuit at once.", nil), t.addComponent)
	mcp.AddTool(s, add("update_component", "Move, rotate, rename or change properties of a component.", nil), t.updateComponent)
	mcp.AddTool(s, add("remove_component", "Remove a component and its wires.", &mcp.ToolAnnotations{DestructiveHint: ptr(true)}), t.removeComponent)
	mcp.AddTool(s, add("connect", "Draw a wire between two pins, e.g. from U1.GPIO4 to R1.1.", nil), t.connect)
	mcp.AddTool(s, add("disconnect", "Remove a wire by id, or by its two endpoints.", &mcp.ToolAnnotations{DestructiveHint: ptr(true)}), t.disconnect)
	mcp.AddTool(s, add("apply_operations", "Apply a batch of operations atomically as one revision; the human sees the whole change appear at once. Use refs to wire parts added in the same batch.", nil), t.applyOperations)
	mcp.AddTool(s, add("get_netlist", "Derived connectivity: nets and, for each microcontroller, every connected pin with its capabilities and what it connects to (also through series resistors). Use this to write firmware with the right pin numbers.", ro), t.getNetlist)
	mcp.AddTool(s, add("get_wiring_guide", "Step-by-step wiring instructions for building the circuit on a breadboard (ground, then power, then signals).", ro), t.getWiringGuide)
	mcp.AddTool(s, add("check_circuit", "Run advisory electrical checks: unconnected required pins, shorts, 5V into 3.3V pins, multiple supplies on one net.", ro), t.checkCircuit)
	mcp.AddTool(s, add("get_breadboard", "Physical breadboard layout: boards, the hole of every placed pin, parts not placed yet, cables with ends and cut lengths, crossings, and checks against the schematic (missing connections, shorts, pins no cable can reach).", ro), t.getBreadboard)
	mcp.AddTool(s, add("get_cut_list", "Cut list for the solid-core cables of the breadboard layout: number, color, ends and length to cut in millimeters (stripped tips and slack included), with totals per color.", ro), t.getCutList)

	s.AddResource(&mcp.Resource{URI: "circuit://library", Name: "library", Title: "Component library", MIMEType: "application/json",
		Description: "All component types (built-in and custom)"}, t.readLibrary)
	s.AddResourceTemplate(&mcp.ResourceTemplate{URITemplate: "circuit://workspace/{id}", Name: "workspace", Title: "Workspace",
		MIMEType: "application/json", Description: "Current content of a workspace"}, t.readWorkspace)
}

func ptr[T any](v T) *T { return &v }

type wsSummary struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Revision   int64  `json:"revision"`
	UpdatedAt  string `json:"updatedAt"`
	ShareLink  string `json:"shareLink"`
	Components int    `json:"componentCount"`
	Wires      int    `json:"wireCount"`
}

func (t *tools) listWorkspaces(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	list, err := t.b.WS.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	out := []wsSummary{}
	var b strings.Builder
	base := t.baseURL(req)
	for _, w := range list {
		s := wsSummary{w.ID, w.Name, w.Revision, w.UpdatedAt.Format("2006-01-02 15:04:05Z"), base + "/whiteboard/" + w.ID, w.Components, w.Wires}
		out = append(out, s)
		fmt.Fprintf(&b, "- %s (rev %d, %d components, %d wires): %s\n", s.Name, s.Revision, s.Components, s.Wires, s.ShareLink)
	}
	if len(out) == 0 {
		b.WriteString("No workspaces yet. Use create_workspace.\n")
	}
	return textResult(b.String()), map[string]any{"workspaces": out}, nil
}

func (t *tools) createWorkspace(ctx context.Context, req *mcp.CallToolRequest, in createWSIn) (*mcp.CallToolResult, any, error) {
	ws, err := t.b.WS.Create(ctx, in.Name, in.Description)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	if t.b.Touch != nil {
		t.b.Touch(ws.ID, actorOf(req).Name)
	}
	link := t.baseURL(req) + "/whiteboard/" + ws.ID
	return textResult(fmt.Sprintf("Created workspace %q (revision 0).\nShare link: %s\nAsk the human to open it to watch you build the circuit.", ws.Name, link)),
		map[string]any{"id": ws.ID, "name": ws.Name, "revision": 0, "shareLink": link}, nil
}

func describeSnapshot(s *model.Snapshot, lib *library.Store, link string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Workspace %q — revision %d\nShare link: %s\n", s.Name, s.Revision, link)
	if s.Description != "" {
		fmt.Fprintf(&b, "Description: %s\n", s.Description)
	}
	fmt.Fprintf(&b, "\nComponents (%d):\n", len(s.Instances))
	des := map[string]string{}
	for _, in := range s.Instances {
		des[in.ID] = in.Designator
		name := in.TypeID
		if t, ok := lib.Get(in.TypeID); ok {
			name = t.Name + " [" + in.TypeID + "]"
		}
		fmt.Fprintf(&b, "  %s: %s at (%g, %g)", in.Designator, name, in.X, in.Y)
		if in.Rotation != 0 {
			fmt.Fprintf(&b, " rot %d", in.Rotation)
		}
		if len(in.Props) > 0 {
			pj, _ := json.Marshal(in.Props)
			fmt.Fprintf(&b, " %s", pj)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\nWires (%d):\n", len(s.Wires))
	for _, w := range s.Wires {
		fmt.Fprintf(&b, "  %s: %s.%s — %s.%s", w.ID, des[w.A.Instance], w.A.Pin, des[w.B.Instance], w.B.Pin)
		if w.Color != "" {
			fmt.Fprintf(&b, " (%s)", w.Color)
		}
		if w.Label != "" {
			fmt.Fprintf(&b, " label %q", w.Label)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (t *tools) openWorkspace(ctx context.Context, req *mcp.CallToolRequest, in wsIn) (*mcp.CallToolResult, any, error) {
	snap, err := t.open(ctx, req, in.Workspace)
	if err != nil {
		return nil, nil, err
	}
	link := t.baseURL(req) + "/whiteboard/" + snap.ID
	return textResult(describeSnapshot(snap, t.b.Lib, link) + "\nNext: get_netlist for the pin map, or apply_operations to edit."),
		map[string]any{"workspace": snap, "shareLink": link}, nil
}

func (t *tools) getChanges(ctx context.Context, req *mcp.CallToolRequest, in changesIn) (*mcp.CallToolResult, any, error) {
	snap, err := t.open(ctx, req, in.Workspace)
	if err != nil {
		return nil, nil, err
	}
	ops, err := t.b.WS.OperationsSince(ctx, snap.ID, in.SinceRevision, 200)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	type change struct {
		Revision int64          `json:"revision"`
		Actor    model.Actor    `json:"actor"`
		At       string         `json:"at"`
		Summary  string         `json:"summary"`
		Changes  []model.Change `json:"changes"`
	}
	out := []change{}
	var b strings.Builder
	fmt.Fprintf(&b, "Current revision %d. %d operation(s) after revision %d:\n", snap.Revision, len(ops), in.SinceRevision)
	for _, op := range ops {
		out = append(out, change{op.Revision, op.Actor, op.At.Format("2006-01-02T15:04:05Z"), op.Summary(), op.Changes})
		fmt.Fprintf(&b, "- %s\n", op.Summary())
	}
	return textResult(b.String()), map[string]any{"revision": snap.Revision, "operations": out}, nil
}

func (t *tools) searchComponents(ctx context.Context, req *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
	type item struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Category    string `json:"category"`
		Description string `json:"description,omitempty"`
		Pins        int    `json:"pinCount"`
		Builtin     bool   `json:"builtin"`
	}
	out := []item{}
	var b strings.Builder
	for _, ct := range t.b.Lib.Search(in.Query) {
		out = append(out, item{ct.ID, ct.Name, ct.Category, ct.Description, len(ct.Pins), ct.Builtin})
		fmt.Fprintf(&b, "- %s — %s (%s, %d pins)\n", ct.ID, ct.Name, ct.Category, len(ct.Pins))
	}
	if len(out) == 0 {
		fmt.Fprintf(&b, "No components match %q. Try a broader query or create_component_type.\n", in.Query)
	}
	return textResult(b.String()), map[string]any{"components": out}, nil
}

func (t *tools) getComponent(ctx context.Context, req *mcp.CallToolRequest, in typeIn) (*mcp.CallToolResult, any, error) {
	ct, ok := t.b.Lib.Get(in.Type)
	if !ok {
		return nil, nil, fmt.Errorf("unknown component type %q; closest matches: %s", in.Type, strings.Join(t.b.Lib.Suggest(in.Type, 5), ", "))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s [%s] — %s, designator prefix %s\n", ct.Name, ct.ID, ct.Category, ct.Prefix)
	if ct.Description != "" {
		fmt.Fprintf(&b, "%s\n", ct.Description)
	}
	for _, p := range ct.Props {
		fmt.Fprintf(&b, "property %s (%s) default %q", p.Key, p.Type, p.Default)
		if len(p.Options) > 0 {
			fmt.Fprintf(&b, " options %s", strings.Join(p.Options, "|"))
		}
		b.WriteString("\n")
	}
	b.WriteString("pins:\n")
	for _, p := range ct.Pins {
		fmt.Fprintf(&b, "  %s", p.ID)
		if p.Label != p.ID {
			fmt.Fprintf(&b, " %q", p.Label)
		}
		fmt.Fprintf(&b, " %s", p.Role)
		if len(p.Caps) > 0 {
			fmt.Fprintf(&b, " [%s]", strings.Join(p.Caps, ","))
		}
		if p.Voltage > 0 {
			fmt.Fprintf(&b, " %gV", p.Voltage)
		}
		if p.Required {
			b.WriteString(" required")
		}
		b.WriteString("\n")
	}
	return textResult(b.String()), ct, nil
}

func (t *tools) createComponentType(ctx context.Context, req *mcp.CallToolRequest, in createTypeIn) (*mcp.CallToolResult, any, error) {
	raw, err := json.Marshal(in.Definition)
	if err != nil {
		return nil, nil, err
	}
	var def library.ComponentType
	if err := json.Unmarshal(raw, &def); err != nil {
		return nil, nil, fmt.Errorf("validation_failed: definition does not match the component format: %v", err)
	}
	ct, err := t.b.Lib.Create(ctx, def)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	return textResult(fmt.Sprintf("Created custom component type %s (%s) with %d pins.", ct.ID, ct.Name, len(ct.Pins))), ct, nil
}

func (t *tools) apply(ctx context.Context, req *mcp.CallToolRequest, ref string, base *int64, ops []workspace.Op) (*mcp.CallToolResult, any, error) {
	id, err := ResolveWorkspace(ref)
	if err != nil {
		return nil, nil, err
	}
	actor := actorOf(req)
	res, err := t.b.WS.Apply(ctx, id, actor, base, ops)
	if err != nil {
		return nil, nil, toolErr(err)
	}
	if t.b.Touch != nil {
		t.b.Touch(id, actor.Name)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Applied as revision %d (visible live in the whiteboard):\n", res.Revision)
	for _, c := range res.Operation.Changes {
		fmt.Fprintf(&b, "- %s\n", c.Describe())
	}
	if len(res.Refs) > 0 {
		snap, _ := t.b.WS.Get(ctx, id)
		var refs []string
		for k, v := range res.Refs {
			if strings.HasPrefix(k, "#") || snap == nil {
				continue
			}
			if in, _ := snap.Instance(v); in != nil {
				refs = append(refs, k+" = "+in.Designator)
			} else if bd, _ := snap.Board(v); bd != nil {
				refs = append(refs, k+" = "+bd.ID)
			}
		}
		if len(refs) > 0 {
			fmt.Fprintf(&b, "refs: %s\n", strings.Join(refs, ", "))
		}
	}
	for _, n := range res.Notices {
		fmt.Fprintf(&b, "Note: %s\n", n)
	}
	return textResult(b.String()), map[string]any{"revision": res.Revision, "changes": res.Operation.Changes, "refs": res.Refs, "notices": res.Notices}, nil
}

func (t *tools) addComponent(ctx context.Context, req *mcp.CallToolRequest, in addComponentIn) (*mcp.CallToolResult, any, error) {
	op := workspace.Op{Op: workspace.OpAddComponent, Type: in.Type, X: in.X, Y: in.Y, Rotation: in.Rotation, Props: in.Props}
	if in.Designator != "" {
		op.Designator = &in.Designator
	}
	return t.apply(ctx, req, in.Workspace, in.BaseRevision, []workspace.Op{op})
}

func (t *tools) updateComponent(ctx context.Context, req *mcp.CallToolRequest, in updateComponentIn) (*mcp.CallToolResult, any, error) {
	op := workspace.Op{Op: workspace.OpUpdateComponent, ID: in.Component, X: in.X, Y: in.Y, Rotation: in.Rotation, Props: in.Props}
	if in.Designator != "" {
		op.Designator = &in.Designator
	}
	return t.apply(ctx, req, in.Workspace, in.BaseRevision, []workspace.Op{op})
}

func (t *tools) removeComponent(ctx context.Context, req *mcp.CallToolRequest, in removeComponentIn) (*mcp.CallToolResult, any, error) {
	return t.apply(ctx, req, in.Workspace, nil, []workspace.Op{{Op: workspace.OpRemoveComponent, ID: in.Component}})
}

func (t *tools) connect(ctx context.Context, req *mcp.CallToolRequest, in connectIn) (*mcp.CallToolResult, any, error) {
	op, err := opIn{Op: workspace.OpAddWire, A: in.From, B: in.To, Color: in.Color, Label: in.Label}.toOp()
	if err != nil {
		return nil, nil, err
	}
	return t.apply(ctx, req, in.Workspace, nil, []workspace.Op{op})
}

func (t *tools) disconnect(ctx context.Context, req *mcp.CallToolRequest, in disconnectIn) (*mcp.CallToolResult, any, error) {
	wireID := in.Wire
	if wireID == "" {
		snap, err := t.open(ctx, req, in.Workspace)
		if err != nil {
			return nil, nil, err
		}
		a, err := workspace.ParseEndpoint(in.From)
		if err != nil {
			return nil, nil, err
		}
		b, err := workspace.ParseEndpoint(in.To)
		if err != nil {
			return nil, nil, err
		}
		match := func(e model.Endpoint, r workspace.EndpointRef) bool {
			in, _ := snap.Instance(e.Instance)
			if in == nil || !(strings.EqualFold(in.Designator, r.Instance) || in.ID == r.Instance) {
				return false
			}
			if strings.EqualFold(e.Pin, r.Pin) {
				return true
			}
			if ct, ok := t.b.Lib.Get(in.TypeID); ok {
				if p, ok := ct.Pin(e.Pin); ok {
					l := strings.ToLower(p.Label)
					rp := strings.ToLower(r.Pin)
					return l == rp || strings.HasPrefix(l, rp+" (")
				}
			}
			return false
		}
		for _, w := range snap.Wires {
			if (match(w.A, a) && match(w.B, b)) || (match(w.A, b) && match(w.B, a)) {
				wireID = w.ID
				break
			}
		}
		if wireID == "" {
			return nil, nil, fmt.Errorf("no wire between %s and %s", in.From, in.To)
		}
	}
	return t.apply(ctx, req, in.Workspace, nil, []workspace.Op{{Op: workspace.OpRemoveWire, ID: wireID}})
}

func (t *tools) applyOperations(ctx context.Context, req *mcp.CallToolRequest, in applyIn) (*mcp.CallToolResult, any, error) {
	ops := make([]workspace.Op, 0, len(in.Operations))
	for i, o := range in.Operations {
		op, err := o.toOp()
		if err != nil {
			return nil, nil, fmt.Errorf("operation %d: %v (nothing was applied)", i, err)
		}
		ops = append(ops, op)
	}
	return t.apply(ctx, req, in.Workspace, in.BaseRevision, ops)
}

func (t *tools) getNetlist(ctx context.Context, req *mcp.CallToolRequest, in wsIn) (*mcp.CallToolResult, any, error) {
	snap, err := t.open(ctx, req, in.Workspace)
	if err != nil {
		return nil, nil, err
	}
	nl := circuit.Build(snap, t.b.Lib)
	return textResult(nl.Text()), nl, nil
}

func (t *tools) getWiringGuide(ctx context.Context, req *mcp.CallToolRequest, in wsIn) (*mcp.CallToolResult, any, error) {
	snap, err := t.open(ctx, req, in.Workspace)
	if err != nil {
		return nil, nil, err
	}
	steps := circuit.Guide(snap, t.b.Lib)
	return textResult(circuit.GuideText(steps)), map[string]any{"revision": snap.Revision, "steps": steps}, nil
}

func (t *tools) checkCircuit(ctx context.Context, req *mcp.CallToolRequest, in wsIn) (*mcp.CallToolResult, any, error) {
	snap, err := t.open(ctx, req, in.Workspace)
	if err != nil {
		return nil, nil, err
	}
	ws := circuit.Check(snap, t.b.Lib)
	var b strings.Builder
	if len(ws) == 0 {
		b.WriteString("No warnings.\n")
	}
	for _, w := range ws {
		fmt.Fprintf(&b, "- [%s] %s\n", w.Rule, w.Message)
	}
	return textResult(b.String()), map[string]any{"revision": snap.Revision, "warnings": ws}, nil
}

func (t *tools) breadboard(ctx context.Context, req *mcp.CallToolRequest, ref string) (*breadboard.View, error) {
	snap, err := t.open(ctx, req, ref)
	if err != nil {
		return nil, err
	}
	v, err := t.b.WS.Breadboard(ctx, snap.ID)
	return v, toolErr(err)
}

func (t *tools) getBreadboard(ctx context.Context, req *mcp.CallToolRequest, in wsIn) (*mcp.CallToolResult, any, error) {
	v, err := t.breadboard(ctx, req, in.Workspace)
	if err != nil {
		return nil, nil, err
	}
	return textResult(v.Text()), v, nil
}

func (t *tools) getCutList(ctx context.Context, req *mcp.CallToolRequest, in wsIn) (*mcp.CallToolResult, any, error) {
	v, err := t.breadboard(ctx, req, in.Workspace)
	if err != nil {
		return nil, nil, err
	}
	cl := v.CutList()
	return textResult(cl.Text()), cl, nil
}

func (t *tools) readLibrary(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	b, err := json.Marshal(t.b.Lib.List())
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, MIMEType: "application/json", Text: string(b)}}}, nil
}

func (t *tools) readWorkspace(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	id := strings.TrimPrefix(req.Params.URI, "circuit://workspace/")
	snap, err := t.b.WS.Get(ctx, id)
	if err != nil {
		if workspace.IsNotFound(err) {
			return nil, mcp.ResourceNotFoundError(req.Params.URI)
		}
		return nil, err
	}
	b, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: req.Params.URI, MIMEType: "application/json", Text: string(b)}}}, nil
}
