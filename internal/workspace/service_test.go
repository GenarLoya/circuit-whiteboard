package workspace

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"circuitwb/internal/db"
	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

type recorder struct{ ops []*model.Operation }

func (r *recorder) PublishOperation(op *model.Operation) { r.ops = append(r.ops, op) }
func (r *recorder) WorkspaceDeleted(string)              {}

var human = model.Actor{Name: "ana", Kind: model.ActorHuman}
var agent = model.Actor{Name: "claude", Kind: model.ActorAgent}

func setup(t *testing.T) (*Service, *recorder, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	svc, rec := open(t, path)
	ws, err := svc.Create(context.Background(), "Plant watering", "")
	if err != nil {
		t.Fatal(err)
	}
	return svc, rec, ws.ID
}

func open(t *testing.T, path string) (*Service, *recorder) {
	t.Helper()
	d, err := db.OpenFile(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	lib, err := library.NewStore(context.Background(), d.DB)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	return NewService(d.DB, lib, rec), rec
}

func f(v float64) *float64 { return &v }

func mustApply(t *testing.T, s *Service, id string, a model.Actor, ops ...Op) *Result {
	t.Helper()
	r, err := s.Apply(context.Background(), id, a, nil, ops)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestCreateGetNotFound(t *testing.T) {
	s, _, id := setup(t)
	ctx := context.Background()
	if !ValidID(id) {
		t.Fatalf("id %q is not a UUID v4", id)
	}
	snap, err := s.Get(ctx, id)
	if err != nil || snap.Revision != 0 || len(snap.Instances) != 0 || len(snap.Wires) != 0 || snap.Name != "Plant watering" {
		t.Fatalf("snap %+v err %v", snap, err)
	}
	for _, bad := range []string{"not-a-uuid", NewUUID()} {
		if _, err := s.Get(ctx, bad); !IsNotFound(err) {
			t.Errorf("Get(%s) = %v, want not found", bad, err)
		}
	}
	list, _ := s.List(ctx)
	if len(list) != 1 || list[0].ID != id {
		t.Fatalf("list %+v", list)
	}
	if err := s.Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, id); !IsNotFound(err) {
		t.Fatal("deleted workspace still found")
	}
	if list, _ := s.List(ctx); len(list) != 0 {
		t.Fatal("deleted workspace still listed")
	}
}

func TestApplyBasics(t *testing.T) {
	s, rec, id := setup(t)
	r := mustApply(t, s, id, human, Op{Op: OpAddComponent, Type: "resistor", X: f(200), Y: f(120), Props: map[string]string{"resistance": "220Ω"}})
	if r.Revision != 1 || rec.ops[0].Actor != human || rec.ops[0].Revision != 1 {
		t.Fatalf("rev %d, published %+v", r.Revision, rec.ops)
	}
	c := r.Operation.Changes[0]
	if c.Kind != model.ChangeAdd || c.Component.Designator != "R1" || c.Component.X != 200 || c.Component.Props["resistance"] != "220Ω" || c.Component.Rotation != 0 {
		t.Fatalf("change %+v", c)
	}
	r = mustApply(t, s, id, agent, Op{Op: OpAddComponent, Type: "resistor"})
	if r.Operation.Changes[0].Component.Designator != "R2" {
		t.Fatal("designator should auto-increment")
	}
	// unknown type with suggestions
	_, err := s.Apply(context.Background(), id, agent, nil, []Op{{Op: OpAddComponent, Type: "esp32"}})
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeUnknownType || len(e.Suggestions) == 0 || e.Suggestions[0] != "esp32-devkit-v1" {
		t.Fatalf("unknown type: %+v", err)
	}
	// designator conflict
	_, err = s.Apply(context.Background(), id, human, nil, []Op{{Op: OpUpdateComponent, ID: "R2", Designator: Ptr("R1")}})
	if CodeOf(err) != CodeDesignatorConflict {
		t.Fatalf("designator conflict: %v", err)
	}
	snap, _ := s.Get(context.Background(), id)
	if snap.Revision != 2 {
		t.Fatalf("failed ops must not change revision, got %d", snap.Revision)
	}
}

func TestWires(t *testing.T) {
	s, _, id := setup(t)
	mustApply(t, s, id, agent,
		Op{Op: OpAddComponent, Type: "esp32-devkit-v1", Ref: "mcu", X: f(400), Y: f(100)},
		Op{Op: OpAddComponent, Type: "resistor", Ref: "r", X: f(200), Y: f(100)},
		Connect("mcu.GPIO4", "r.1"),
	)
	// by designator and label; ambiguous-but-same-net label resolves
	mustApply(t, s, id, agent, Connect("U1.3V3", "R1.2"), Connect("U1.gnd", "R1.1"))
	snap, _ := s.Get(context.Background(), id)
	if len(snap.Wires) != 3 || snap.Wires[2].A.Pin != "GND1" {
		t.Fatalf("wires %+v", snap.Wires)
	}
	ctx := context.Background()
	_, err := s.Apply(ctx, id, agent, nil, []Op{Connect("U1.GPIO99", "R1.1")})
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeInvalidEndpoint || !strings.Contains(e.Message, "GPIO99") || len(e.ValidPins) != 30 {
		t.Fatalf("invalid endpoint: %+v", err)
	}
	if _, err := s.Apply(ctx, id, agent, nil, []Op{Connect("R1.1", "R1.1")}); CodeOf(err) != CodeValidation {
		t.Fatalf("self loop: %v", err)
	}
	// cascade delete
	r := mustApply(t, s, id, human, Op{Op: OpRemoveComponent, ID: "R1"})
	wires, comps := 0, 0
	for _, c := range r.Operation.Changes {
		if c.Kind != model.ChangeDelete {
			t.Fatalf("unexpected change %+v", c)
		}
		if c.Entity == model.EntityWire {
			wires++
		} else {
			comps++
		}
	}
	if wires != 3 || comps != 1 || r.Revision != 3 {
		t.Fatalf("cascade: %d wires, %d comps, rev %d", wires, comps, r.Revision)
	}
}

func TestAtomicBatch(t *testing.T) {
	s, rec, id := setup(t)
	_, err := s.Apply(context.Background(), id, agent, nil, []Op{
		{Op: OpAddComponent, Type: "led", Ref: "d"},
		{Op: OpAddComponent, Type: "resistor", Ref: "r"},
		Connect("d.A", "r.7"),
	})
	var e *Error
	if !errors.As(err, &e) || e.OpIndex == nil || *e.OpIndex != 2 {
		t.Fatalf("want failure at op 2, got %+v", err)
	}
	snap, _ := s.Get(context.Background(), id)
	if snap.Revision != 0 || len(snap.Instances) != 0 || len(rec.ops) != 0 {
		t.Fatal("failed batch must not apply anything")
	}
	r := mustApply(t, s, id, agent,
		Op{Op: OpAddComponent, Type: "led", Ref: "d"},
		Op{Op: OpAddComponent, Type: "resistor", Ref: "r"},
		Connect("d.A", "r.2"))
	if r.Revision != 1 || len(r.Operation.Changes) != 3 {
		t.Fatalf("batch: rev %d, %d changes", r.Revision, len(r.Operation.Changes))
	}
}

func TestFieldLevelMergeAndStaleWrite(t *testing.T) {
	s, _, id := setup(t)
	ctx := context.Background()
	mustApply(t, s, id, human, Op{Op: OpAddComponent, Type: "resistor", X: f(100), Y: f(100)}) // rev 1
	base := int64(1)
	// human moves, agent changes resistance: both without base revision → both apply
	mustApply(t, s, id, human, Op{Op: OpUpdateComponent, ID: "R1", X: f(300), Y: f(140)})
	mustApply(t, s, id, agent, Op{Op: OpUpdateComponent, ID: "R1", Props: map[string]string{"resistance": "1kΩ"}})
	snap, _ := s.Get(ctx, id)
	r := snap.Instances[0]
	if r.X != 300 || r.Props["resistance"] != "1kΩ" {
		t.Fatalf("merge lost a field: %+v", r)
	}
	// stale write with base revision 1
	_, err := s.Apply(ctx, id, agent, &base, []Op{{Op: OpUpdateComponent, ID: "R1", Rotation: Ptr(90)}})
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeRevisionConflict || e.Revision != 3 || e.Current == nil {
		t.Fatalf("stale write: %+v", err)
	}
	cur := int64(3)
	if _, err := s.Apply(ctx, id, agent, &cur, []Op{{Op: OpUpdateComponent, ID: "R1", Rotation: Ptr(90)}}); err != nil {
		t.Fatal(err)
	}
	// edit after delete
	mustApply(t, s, id, agent, Op{Op: OpRemoveComponent, ID: "R1"})
	if _, err := s.Apply(ctx, id, human, nil, []Op{{Op: OpUpdateComponent, ID: r.ID, X: f(1), Y: f(1)}}); CodeOf(err) != CodeNotFound {
		t.Fatalf("edit after delete: %v", err)
	}
}

func TestOperationsSinceAndPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	s, _ := open(t, path)
	ctx := context.Background()
	ws, _ := s.Create(ctx, "Persist", "")
	for i := 0; i < 8; i++ {
		mustApply(t, s, ws.ID, human, Op{Op: OpAddComponent, Type: "led"})
	}
	mustApply(t, s, ws.ID, human, Connect("D1.A", "D2.K"), Op{Op: OpRenameWorkspace, Name: Ptr("Renamed")})
	ops, err := s.OperationsSince(ctx, ws.ID, 5, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 4 || ops[0].Revision != 6 || ops[3].Revision != 9 || ops[3].Actor != human {
		t.Fatalf("ops since 5: %d %+v", len(ops), ops)
	}
	if !strings.Contains(ops[3].Summary(), "workspace name") || ops[0].Changes[0].Component == nil {
		t.Fatalf("summary/changes lost: %s", ops[3].Summary())
	}
	before, _ := s.Get(ctx, ws.ID)

	// reopen from disk
	s2, _ := open(t, path)
	after, err := s2.Get(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != 9 || after.Name != "Renamed" || len(after.Instances) != 8 || len(after.Wires) != 1 {
		t.Fatalf("after restart: %+v", after)
	}
	for i := range before.Instances {
		b, a := before.Instances[i], after.Instances[i]
		if b.ID != a.ID || b.Designator != a.Designator || b.X != a.X || b.Y != a.Y || b.LastRev != a.LastRev {
			t.Fatalf("instance %d differs: %+v vs %+v", i, b, a)
		}
	}
	if before.Wires[0].ID != after.Wires[0].ID || before.Wires[0].A != after.Wires[0].A || before.Wires[0].LastRev != after.Wires[0].LastRev {
		t.Fatal("wire differs")
	}
}

func TestUsage(t *testing.T) {
	s, _, id := setup(t)
	mustApply(t, s, id, human, Op{Op: OpAddComponent, Type: "led", X: f(0), Y: f(0)}, Op{Op: OpAddComponent, Type: "resistor", X: f(200), Y: f(0)}, Connect("D1.K", "R1.1"))
	ws, err := s.WorkspacesUsingType(context.Background(), "led")
	if err != nil || len(ws) != 1 || !strings.Contains(ws[0], id) {
		t.Fatalf("usage %v %v", ws, err)
	}
	wires, err := s.WiresOnPins(context.Background(), "led", []string{"K"})
	if err != nil || len(wires) != 1 || !strings.Contains(wires[0], "D1.K") {
		t.Fatalf("wires on pins %v %v", wires, err)
	}
}

func TestAutoPlacementInApply(t *testing.T) {
	s, _, id := setup(t)
	mustApply(t, s, id, human, Op{Op: OpAddComponent, Type: "esp32-devkit-v1", X: f(600), Y: f(120)})
	r := mustApply(t, s, id, agent,
		Op{Op: OpAddComponent, Type: "dht22", Ref: "dht"},
		Connect("U1.GPIO15", "dht.DATA"))
	d := r.Operation.Changes[0].Component
	if d.X <= 600+160 {
		t.Fatalf("DHT22 should be placed right of the ESP32 (GPIO15 is on the right), got %+v", d)
	}
	r = mustApply(t, s, id, agent, Op{Op: OpAddComponent, Type: "led"})
	led := r.Operation.Changes[0].Component
	snap, _ := s.Get(context.Background(), id)
	if led.X == 0 && led.Y == 0 || len(snap.Instances) != 3 {
		t.Fatalf("unconnected part not placed: %+v", led)
	}
}
