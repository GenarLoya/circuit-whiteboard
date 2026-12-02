package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"circuitwb/internal/db"
	"circuitwb/internal/library"
	"circuitwb/internal/model"
	"circuitwb/internal/workspace"
)

type rec struct{ ops []*model.Operation }

func (r *rec) PublishOperation(op *model.Operation) { r.ops = append(r.ops, op) }
func (r *rec) WorkspaceDeleted(string)              {}

type tenv struct {
	srv *httptest.Server
	pub *rec
	t   *testing.T
}

func setup(t *testing.T) *tenv {
	t.Helper()
	ctx := context.Background()
	d, err := db.OpenFile(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	lib, _ := library.NewStore(ctx, d.DB)
	pub := &rec{}
	svc := workspace.NewService(d.DB, lib, pub)
	lib.SetUsage(svc)
	a := &API{WS: svc, Lib: lib, BaseURL: func(*http.Request) string { return "http://circuits.test" }}
	mux := http.NewServeMux()
	a.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &tenv{srv, pub, t}
}

func (e *tenv) do(method, path string, body any, hdr map[string]string) (int, map[string]any) {
	e.t.Helper()
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func (e *tenv) must(status int, method, path string, body any, hdr map[string]string) map[string]any {
	e.t.Helper()
	got, out := e.do(method, path, body, hdr)
	if got != status {
		e.t.Fatalf("%s %s: status %d, want %d: %v", method, path, got, status, out)
	}
	return out
}

func TestEndToEnd(t *testing.T) {
	e := setup(t)
	ws := e.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Blinky"}, nil)
	id := ws["id"].(string)
	if ws["shareLink"] != "http://circuits.test/whiteboard/"+id || ws["revision"].(float64) != 0 {
		t.Fatalf("create: %v", ws)
	}
	p := "/api/v1/workspaces/" + id

	agent := map[string]string{"X-Actor-Name": "firmware-bot", "X-Actor-Kind": "agent"}
	c := e.must(201, "POST", p+"/components", map[string]any{"type": "esp32-devkit-v1", "x": 400, "y": 100}, agent)
	comp := c["component"].(map[string]any)
	if c["revision"].(float64) != 1 || comp["designator"] != "U1" || comp["id"] == "" {
		t.Fatalf("add component: %v", c)
	}
	if a := e.pub.ops[0].Actor; a.Name != "firmware-bot" || a.Kind != model.ActorAgent {
		t.Fatalf("actor %+v", a)
	}
	e.must(201, "POST", p+"/components", map[string]any{"type": "led", "props": map[string]string{"color": "green"}}, nil)
	if a := e.pub.ops[1].Actor; a.Kind != model.ActorHuman || a.Name != "anonymous" {
		t.Fatalf("default actor %+v", a)
	}
	wr := e.must(201, "POST", p+"/wires", map[string]any{"a": "U1.GPIO2", "b": map[string]string{"instance": "D1", "pin": "anode"}, "color": "red"}, nil)
	wire := wr["wire"].(map[string]any)
	if wire["id"] == "" || wr["revision"].(float64) != 3 {
		t.Fatalf("wire: %v", wr)
	}
	e.must(200, "PATCH", p+"/components/"+comp["id"].(string), map[string]any{"x": 420}, nil)
	e.must(200, "PATCH", p+"/wires/"+wire["id"].(string), map[string]any{"label": "LED"}, nil)

	b := e.must(200, "POST", p+"/operations", map[string]any{"operations": []map[string]any{
		{"op": "add_component", "type": "resistor", "ref": "r"},
		{"op": "add_wire", "a": "r.1", "b": "U1.GND"},
	}}, nil)
	if b["revision"].(float64) != 6 || b["refs"].(map[string]any)["r"] == nil {
		t.Fatalf("batch: %v", b)
	}

	got := e.must(200, "GET", p, nil, nil)
	if len(got["components"].([]any)) != 3 || len(got["wires"].([]any)) != 2 {
		t.Fatalf("get: %v", got)
	}
	hist := e.must(200, "GET", p+"/operations?since=4", nil, nil)
	if ops := hist["operations"].([]any); len(ops) != 2 || ops[0].(map[string]any)["summary"] == "" {
		t.Fatalf("history: %v", hist)
	}
	nl := e.must(200, "GET", p+"/netlist", nil, nil)
	if len(nl["nets"].([]any)) != 2 || len(nl["microcontrollers"].([]any)) != 1 {
		t.Fatalf("netlist: %v", nl)
	}
	g := e.must(200, "GET", p+"/wiring-guide", nil, nil)
	if len(g["steps"].([]any)) != 2 {
		t.Fatalf("guide: %v", g)
	}
	ch := e.must(200, "GET", p+"/checks", nil, nil)
	if _, ok := ch["warnings"].([]any); !ok {
		t.Fatalf("checks: %v", ch)
	}
	resp, _ := http.Get(e.srv.URL + p + "/netlist?format=text")
	txt, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(txt), "Pin map for U1") {
		t.Fatalf("text netlist: %s", txt)
	}

	e.must(200, "PATCH", p, map[string]any{"name": "Blinky 2"}, nil)
	list := e.must(200, "GET", "/api/v1/workspaces", nil, nil)
	first := list["workspaces"].([]any)[0].(map[string]any)
	if first["name"] != "Blinky 2" || first["componentCount"].(float64) != 3 {
		t.Fatalf("list: %v", list)
	}
	e.must(200, "DELETE", p+"/components/D1", nil, nil)
	e.must(204, "DELETE", p, nil, nil)
	e.must(404, "GET", p, nil, nil)
}

func TestErrors(t *testing.T) {
	e := setup(t)
	ws := e.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Err"}, nil)
	p := "/api/v1/workspaces/" + ws["id"].(string)
	e.must(201, "POST", p+"/components", map[string]any{"type": "led"}, nil)

	_, out := e.do("POST", p+"/wires", map[string]any{"a": "D1.A", "b": "D1.NOPE"}, nil)
	er := out["error"].(map[string]any)
	if er["code"] != "invalid_endpoint" || !strings.Contains(er["message"].(string), "NOPE") {
		t.Fatalf("invalid endpoint: %v", out)
	}
	if st, _ := e.do("POST", p+"/wires", map[string]any{"a": "D1.A", "b": "D1.NOPE"}, nil); st != 422 {
		t.Fatalf("status %d", st)
	}

	e.must(200, "PATCH", p+"/components/D1", map[string]any{"x": 10, "y": 10}, nil) // rev 2
	st, out := e.do("PATCH", p+"/components/D1", map[string]any{"rotation": 90}, map[string]string{"X-Base-Revision": "1"})
	if st != 409 || out["error"].(map[string]any)["code"] != "revision_conflict" || out["error"].(map[string]any)["revision"].(float64) != 2 {
		t.Fatalf("conflict: %d %v", st, out)
	}
	if st, out := e.do("POST", p+"/components", "{not json", nil); st != 400 || out["error"].(map[string]any)["code"] != "bad_request" {
		t.Fatalf("malformed: %d %v", st, out)
	}
	if st, _ := e.do("POST", p+"/components", map[string]any{"type": "led", "bogus": 1}, nil); st != 400 {
		t.Fatalf("unknown field: %d", st)
	}
	if st, _ := e.do("GET", "/api/v1/workspaces/"+workspace.NewUUID(), nil, nil); st != 404 {
		t.Fatalf("unknown ws: %d", st)
	}
	if st, _ := e.do("GET", "/api/v1/nope", nil, nil); st != 404 {
		t.Fatalf("unknown route: %d", st)
	}
}

func TestLibraryEndpoints(t *testing.T) {
	e := setup(t)
	l := e.must(200, "GET", "/api/v1/library?q=temp", nil, nil)
	found := false
	for _, c := range l["components"].([]any) {
		if c.(map[string]any)["id"] == "dht22" {
			found = true
		}
		if c.(map[string]any)["id"] == "led" {
			t.Fatalf("search matched unrelated led: %v", l)
		}
	}
	if !found {
		t.Fatalf("search: %v", l)
	}
	def := map[string]any{"id": "bme280", "name": "BME280", "category": "sensor", "prefix": "U", "width": 80, "height": 100,
		"pins": []map[string]any{
			{"id": "VIN", "label": "VIN", "side": "l", "offset": 20, "role": "power-in"},
			{"id": "GND", "label": "GND", "side": "l", "offset": 40, "role": "ground"},
			{"id": "SCL", "label": "SCL", "side": "l", "offset": 60, "role": "digital-in", "caps": []string{"i2c-scl"}},
			{"id": "SDA", "label": "SDA", "side": "l", "offset": 80, "role": "digital-io", "caps": []string{"i2c-sda"}},
		}}
	e.must(201, "POST", "/api/v1/library", def, nil)
	e.must(409, "POST", "/api/v1/library", def, nil)
	e.must(403, "DELETE", "/api/v1/library/led", nil, nil)
	got := e.must(200, "GET", "/api/v1/library/bme280", nil, nil)
	if got["builtin"] != false || len(got["pins"].([]any)) != 4 {
		t.Fatalf("get: %v", got)
	}
	ws := e.must(201, "POST", "/api/v1/workspaces", map[string]any{"name": "Use"}, nil)
	e.must(201, "POST", "/api/v1/workspaces/"+ws["id"].(string)+"/components", map[string]any{"type": "bme280"}, nil)
	_, out := e.do("DELETE", "/api/v1/library/bme280", nil, nil)
	if out["error"].(map[string]any)["code"] != "in_use" {
		t.Fatalf("in use: %v", out)
	}
	resp, _ := http.Get(e.srv.URL + "/api/v1/library/bme280/export")
	raw, _ := io.ReadAll(resp.Body)
	e.must(409, "POST", "/api/v1/library/import", string(raw), nil)
	e.must(201, "POST", "/api/v1/library/import?overwrite=true", string(raw), nil)
	bad := strings.Replace(string(raw), `"SDA"`, `"SCL"`, 1)
	if st, out := e.do("POST", "/api/v1/library/import?overwrite=true", bad, nil); st != 422 {
		t.Fatalf("duplicate pin import: %d %v", st, out)
	}
}
