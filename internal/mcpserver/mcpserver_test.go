package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"circuitwb/internal/config"
	"circuitwb/internal/model"
	"circuitwb/internal/server"
)

type harness struct {
	app *server.App
	cs  *mcp.ClientSession
	srv *httptest.Server
	ops []*model.Operation
}

func newApp(t *testing.T) *server.App {
	t.Helper()
	cfg := config.Config{Addr: "127.0.0.1:0", DataDir: t.TempDir(), PublicURL: "http://circuits.test"}
	app, err := server.New(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), Mount)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Hub.Close(); app.DB.Close() })
	return app
}

// connect returns an in-memory client session named clientName.
func connect(t *testing.T, s *mcp.Server, clientName string) *mcp.ClientSession {
	t.Helper()
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: clientName, Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func setup(t *testing.T) *harness {
	app := newApp(t)
	return &harness{app: app, cs: connect(t, New(app), "claude-code")}
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args any) (string, map[string]any, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	var structured map[string]any
	if res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		json.Unmarshal(b, &structured)
	}
	return text.String(), structured, res.IsError
}

func mustCall(t *testing.T, cs *mcp.ClientSession, name string, args any) (string, map[string]any) {
	t.Helper()
	txt, st, isErr := call(t, cs, name, args)
	if isErr {
		t.Fatalf("%s returned error: %s", name, txt)
	}
	return txt, st
}

func TestToolsAndResourcesListed(t *testing.T) {
	h := setup(t)
	ctx := context.Background()
	tools, err := h.cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"list_workspaces", "create_workspace", "open_workspace", "get_changes", "search_components", "get_component",
		"create_component_type", "add_component", "update_component", "remove_component", "connect", "disconnect",
		"apply_operations", "get_netlist", "get_wiring_guide", "check_circuit", "get_breadboard", "get_cut_list"}
	have := map[string]bool{}
	for _, tl := range tools.Tools {
		have[tl.Name] = true
	}
	for _, w := range want {
		if !have[w] {
			t.Errorf("missing tool %s", w)
		}
	}
	tpl, err := h.cs.ListResourceTemplates(ctx, nil)
	if err != nil || len(tpl.ResourceTemplates) != 1 || tpl.ResourceTemplates[0].URITemplate != "circuit://workspace/{id}" {
		t.Fatalf("templates %+v %v", tpl, err)
	}
	if init := h.cs.InitializeResult(); init.ServerInfo.Name != Name || !strings.Contains(init.Instructions, "share link") {
		t.Fatalf("init %+v", init)
	}
}

func TestWorkflowModelCircuit(t *testing.T) {
	h := setup(t)
	txt, st := mustCall(t, h.cs, "create_workspace", map[string]any{"name": "Weather station"})
	link := st["shareLink"].(string)
	id := st["id"].(string)
	if link != "http://circuits.test/whiteboard/"+id || !strings.Contains(txt, link) {
		t.Fatalf("create: %s %v", txt, st)
	}
	browser := h.app.Hub.Subscribe(id) // a human watching the whiteboard

	_, st = mustCall(t, h.cs, "apply_operations", map[string]any{"workspace": link, "operations": []map[string]any{
		{"op": "add_component", "type": "esp32-devkit-v1", "ref": "mcu"},
		{"op": "add_component", "type": "resistor", "ref": "r", "props": map[string]string{"resistance": "220Ω"}},
		{"op": "add_component", "type": "led", "ref": "led"},
		{"op": "add_component", "type": "dht22", "ref": "dht"},
		{"op": "add_wire", "a": "mcu.GPIO2", "b": "r.1"},
		{"op": "add_wire", "a": "r.2", "b": "led.anode"},
		{"op": "add_wire", "a": "led.cathode", "b": "mcu.GND"},
		{"op": "add_wire", "a": "dht.DATA", "b": "mcu.GPIO15"},
		{"op": "add_wire", "a": "dht.VCC", "b": "mcu.3V3"},
		{"op": "add_wire", "a": "dht.GND", "b": "mcu.GND"},
	}})
	if st["revision"].(float64) != 1 {
		t.Fatalf("batch should be one revision: %v", st)
	}
	ev := <-browser.C
	if ev.Op == nil || ev.Op.Revision != 1 || ev.Op.Actor.Name != "claude-code" || ev.Op.Actor.Kind != "agent" || len(ev.Op.Changes) != 10 {
		t.Fatalf("browser event %+v", ev)
	}
	// agent is present
	found := false
	for _, p := range h.app.Presence.List(id) {
		found = found || (p.Kind == "agent" && p.Name == "claude-code")
	}
	if !found {
		t.Fatal("agent not present")
	}
	// readable layout: nothing at 0,0 and nothing overlapping is covered by circuit tests; check placed
	snap, _ := h.app.WS.Get(context.Background(), id)
	for _, in := range snap.Instances {
		if in.X == 0 && in.Y == 0 {
			t.Fatalf("%s not placed", in.Designator)
		}
	}

	txt, _ = mustCall(t, h.cs, "get_netlist", map[string]any{"workspace": id})
	for _, want := range []string{"GPIO15", "U2.DATA", "through R1 (Resistor 220Ω) to D1.A anode (+)"} {
		if !strings.Contains(txt, want) {
			t.Fatalf("netlist missing %q:\n%s", want, txt)
		}
	}
	txt, _ = mustCall(t, h.cs, "get_wiring_guide", map[string]any{"workspace": id})
	if !strings.HasPrefix(txt, "Ground:") || !strings.Contains(txt, "Signals:") {
		t.Fatalf("guide:\n%s", txt)
	}
	txt, _ = mustCall(t, h.cs, "check_circuit", map[string]any{"workspace": id})
	if !strings.Contains(txt, "No warnings") {
		t.Fatalf("checks:\n%s", txt)
	}

	// a later edit is visible through get_changes
	_, _ = mustCall(t, h.cs, "update_component", map[string]any{"workspace": id, "component": "R1", "props": map[string]string{"resistance": "330Ω"}})
	txt, st = mustCall(t, h.cs, "get_changes", map[string]any{"workspace": id, "since_revision": 1})
	if len(st["operations"].([]any)) != 1 || !strings.Contains(txt, "r2 by claude-code") {
		t.Fatalf("changes: %s", txt)
	}

	// disconnect by endpoints, remove component
	mustCall(t, h.cs, "disconnect", map[string]any{"workspace": id, "from": "D1.cathode", "to": "U1.GND"})
	mustCall(t, h.cs, "remove_component", map[string]any{"workspace": id, "component": "U2"})
	snap, _ = h.app.WS.Get(context.Background(), id)
	if len(snap.Wires) != 2 || len(snap.Instances) != 3 {
		t.Fatalf("after removals: %d wires %d comps", len(snap.Wires), len(snap.Instances))
	}

	// resources
	res, err := h.cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "circuit://workspace/" + id})
	if err != nil || !strings.Contains(res.Contents[0].Text, `"designator":"R1"`) {
		t.Fatalf("resource: %v %v", res, err)
	}
	res, err = h.cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "circuit://library"})
	if err != nil || !strings.Contains(res.Contents[0].Text, "esp32-devkit-v1") {
		t.Fatalf("library resource: %v", err)
	}
}

func TestAgentErrors(t *testing.T) {
	h := setup(t)
	_, st := mustCall(t, h.cs, "create_workspace", map[string]any{"name": "Errors"})
	id := st["id"].(string)
	mustCall(t, h.cs, "add_component", map[string]any{"workspace": id, "type": "esp32-devkit-v1", "x": 400, "y": 100})
	mustCall(t, h.cs, "add_component", map[string]any{"workspace": id, "type": "led"})

	txt, _, isErr := call(t, h.cs, "add_component", map[string]any{"workspace": id, "type": "esp32"})
	if !isErr || !strings.Contains(txt, "esp32-devkit-v1") {
		t.Fatalf("unknown type should suggest: %s", txt)
	}
	// label resolution: "anode" -> A, "GPIO4" id, "gnd" -> GND1 (same internal net)
	mustCall(t, h.cs, "connect", map[string]any{"workspace": id, "from": "U1.GPIO4", "to": "D1.anode"})
	mustCall(t, h.cs, "connect", map[string]any{"workspace": id, "from": "D1.cathode", "to": "U1.gnd"})
	txt, _, isErr = call(t, h.cs, "connect", map[string]any{"workspace": id, "from": "U1.GPIO99", "to": "D1.A"})
	if !isErr || !strings.Contains(txt, "invalid_endpoint") || !strings.Contains(txt, "valid pins:") || !strings.Contains(txt, "GPIO23") {
		t.Fatalf("invalid pin: %s", txt)
	}
	// ambiguous: Uno has "RESET" only once but Nano has RESET1/RESET2 on the same internal net (resolves), so
	// build an ambiguous custom part
	mustCall(t, h.cs, "create_component_type", map[string]any{"definition": map[string]any{
		"id": "dual-out", "name": "Dual out", "category": "test", "prefix": "X", "width": 80, "height": 60,
		"pins": []map[string]any{
			{"id": "OUT1", "label": "OUT", "side": "l", "offset": 20, "role": "digital-out"},
			{"id": "OUT2", "label": "OUT", "side": "l", "offset": 40, "role": "digital-out"},
		}}})
	mustCall(t, h.cs, "add_component", map[string]any{"workspace": id, "type": "dual-out"})
	txt, _, isErr = call(t, h.cs, "connect", map[string]any{"workspace": id, "from": "X1.OUT", "to": "U1.GPIO5"})
	if !isErr || !strings.Contains(txt, "ambiguous") || !strings.Contains(txt, "OUT1, OUT2") {
		t.Fatalf("ambiguous: %s", txt)
	}
	txt, _, isErr = call(t, h.cs, "open_workspace", map[string]any{"workspace": "http://x/whiteboard/nope"})
	if !isErr || !strings.Contains(txt, "share link") {
		t.Fatalf("bad link: %s", txt)
	}
	// atomic batch error names the index
	txt, _, isErr = call(t, h.cs, "apply_operations", map[string]any{"workspace": id, "operations": []map[string]any{
		{"op": "add_component", "type": "resistor"}, {"op": "add_wire", "a": "R1.1", "b": "U1.NOPE"}}})
	if !isErr || !strings.Contains(txt, "operation index 1; nothing was applied") {
		t.Fatalf("batch error: %s", txt)
	}
}

func TestResolveWorkspace(t *testing.T) {
	id := "3f2b9c1e-8d4a-4c7e-9b1a-6e5d2f0a7c44"
	for _, in := range []string{id, strings.ToUpper(id), "http://localhost:8080/whiteboard/" + id, "https://c.example.com/whiteboard/" + id + "?x=1#y",
		"http://localhost:8080/api/v1/workspaces/" + id, "/whiteboard/" + id} {
		got, err := ResolveWorkspace(in)
		if err != nil || got != id {
			t.Errorf("%q -> %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "nope", "http://x/whiteboard/123"} {
		if _, err := ResolveWorkspace(in); err == nil {
			t.Errorf("%q should fail", in)
		}
	}
}

// TestStdioProxyParity checks that the stdio proxy, talking to the real HTTP
// endpoint, returns the same results as calling the HTTP endpoint directly.
func TestStdioProxyParity(t *testing.T) {
	app := newApp(t)
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()
	ctx := context.Background()

	direct, err := mcp.NewClient(&mcp.Implementation{Name: "direct-agent"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer direct.Close()
	p, err := NewProxy(ctx, srv.URL+"/mcp")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	viaProxy := connect(t, p.Server, "stdio-agent")

	_, st := mustCall(t, direct, "create_workspace", map[string]any{"name": "Parity"})
	id := st["id"].(string)
	mustCall(t, viaProxy, "apply_operations", map[string]any{"workspace": id, "operations": []map[string]any{
		{"op": "add_component", "type": "arduino-uno", "x": 400, "y": 100},
		{"op": "add_component", "type": "led", "x": 200, "y": 100},
		{"op": "add_wire", "a": "U1.D13", "b": "D1.A"},
	}})
	for _, tool := range []string{"get_netlist", "get_wiring_guide", "check_circuit", "open_workspace"} {
		a, _ := mustCall(t, direct, tool, map[string]any{"workspace": id})
		b, _ := mustCall(t, viaProxy, tool, map[string]any{"workspace": id})
		if a != b {
			t.Fatalf("%s differs:\nHTTP:\n%s\nstdio:\n%s", tool, a, b)
		}
	}
	ops, _ := app.WS.OperationsSince(ctx, id, 0, 0)
	if ops[0].Actor.Name != "stdio-agent" || ops[0].Actor.Kind != model.ActorAgent {
		t.Fatalf("proxy edits should be attributed to the stdio agent: %+v", ops[0].Actor)
	}
	tl, _ := viaProxy.ListTools(ctx, nil)
	if len(tl.Tools) != 18 {
		t.Fatalf("proxy exposes %d tools", len(tl.Tools))
	}
	if _, err := viaProxy.ReadResource(ctx, &mcp.ReadResourceParams{URI: "circuit://workspace/" + id}); err != nil {
		t.Fatalf("proxy resource: %v", err)
	}
}

func TestBreadboardTools(t *testing.T) {
	h := setup(t)
	_, ws := mustCall(t, h.cs, "create_workspace", map[string]any{"name": "Layout"})
	id := ws["id"].(string)
	op := func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	txt, st := mustCall(t, h.cs, "apply_operations", map[string]any{"workspace": id, "operations": []any{
		op("op", "add_component", "type", "arduino-nano", "ref", "nano"),
		op("op", "add_component", "type", "resistor", "ref", "r"),
		op("op", "add_component", "type", "led", "ref", "led"),
		op("op", "add_wire", "a", "nano.D13", "b", "r.1"),
		op("op", "add_wire", "a", "r.2", "b", "led.anode"),
		op("op", "add_wire", "a", "led.cathode", "b", "nano.GND"),
		op("op", "add_board", "kind", "830", "ref", "main"),
		op("op", "place_part", "id", "nano", "at", "main.c10"),
		op("op", "place_part", "id", "r", "at", "main.a35", "at2", "main.a40"),
		op("op", "place_part", "id", "led", "at", "main.b40"),
		op("op", "auto_wire"),
	}})
	if st["revision"].(float64) != 1 || !strings.Contains(txt, "main = BB1") {
		t.Fatalf("apply: %s", txt)
	}
	if txt, st = mustCall(t, h.cs, "get_breadboard", map[string]any{"workspace": id}); !strings.Contains(txt, "all fine") || len(st["cables"].([]any)) != 2 {
		t.Fatalf("breadboard: %s", txt)
	}
	cable := st["cables"].([]any)[0].(map[string]any)
	txt, st = mustCall(t, h.cs, "get_cut_list", map[string]any{"workspace": id})
	row := st["rows"].([]any)[0].(map[string]any)
	if row["number"].(float64) != 1 || row["color"] == "" || row["from"] == "" || row["to"] == "" || row["lengthMm"].(float64) <= 0 || st["totalMm"].(float64) <= 0 {
		t.Fatalf("cut list: %v", st)
	}
	if !strings.Contains(txt, "mm") || !strings.Contains(txt, "Total") {
		t.Fatalf("cut list text: %s", txt)
	}
	// one end only
	mustCall(t, h.cs, "apply_operations", map[string]any{"workspace": id, "operations": []any{
		op("op", "update_cable", "id", cable["id"], "b", "BB1.j60"), op("op", "update_cut_settings", "tip_mm", 8)}})
	ops, err := h.app.WS.OperationsSince(context.Background(), id, 0, 0)
	if err != nil || len(ops) != 2 || ops[0].Actor.Name != "claude-code" {
		t.Fatalf("history: %+v %v", ops, err)
	}
}
