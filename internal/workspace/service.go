// Package workspace owns workspaces and is the single write path for every
// change, whichever interface (web UI, REST, MCP) it comes from.
package workspace

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"circuitwb/internal/circuit"
	"circuitwb/internal/library"
	"circuitwb/internal/model"
)

// Types resolves component types.
type Types interface {
	Get(id string) (*library.ComponentType, bool)
	Suggest(q string, n int) []string
}

// Publisher receives accepted operations after they are committed.
type Publisher interface {
	PublishOperation(op *model.Operation)
	WorkspaceDeleted(id string)
}

type nopPublisher struct{}

func (nopPublisher) PublishOperation(*model.Operation) {}
func (nopPublisher) WorkspaceDeleted(string)           {}

// Service is the workspace domain service.
type Service struct {
	db    *sql.DB
	types Types
	pub   Publisher
	now   func() time.Time

	mu    sync.Mutex
	locks map[string]*sync.Mutex
	cache map[string]*model.Snapshot
	views map[string]*viewEntry
}

// NewService creates the service. pub may be nil.
func NewService(db *sql.DB, types Types, pub Publisher) *Service {
	if pub == nil {
		pub = nopPublisher{}
	}
	return &Service{db: db, types: types, pub: pub, now: func() time.Time { return time.Now().UTC() },
		locks: map[string]*sync.Mutex{}, cache: map[string]*model.Snapshot{}, views: map[string]*viewEntry{}}
}

// SetPublisher replaces the publisher (used to break construction cycles).
func (s *Service) SetPublisher(p Publisher) { s.pub = p }

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// ValidID reports whether id is a canonical lowercase UUID v4.
func ValidID(id string) bool { return uuidRe.MatchString(id) }

// NewUUID returns a random UUID v4.
func NewUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func shortID(prefix string) string {
	var b [5]byte
	rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

func (s *Service) lockFor(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.locks[id]
	if !ok {
		l = &sync.Mutex{}
		s.locks[id] = l
	}
	return l
}

// Summary is a workspace list entry.
type Summary struct {
	model.Workspace
	Components int `json:"componentCount"`
	Wires      int `json:"wireCount"`
}

// Create makes a new empty workspace at revision 0.
func (s *Service) Create(ctx context.Context, name, description string) (*model.Workspace, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errf(CodeValidation, "workspace name is required")
	}
	if len(name) > 120 {
		return nil, errf(CodeValidation, "workspace name is longer than 120 characters")
	}
	now := s.now()
	w := model.Workspace{ID: NewUUID(), Name: name, Description: strings.TrimSpace(description), CreatedAt: now, UpdatedAt: now}
	_, err := s.db.ExecContext(ctx, `INSERT INTO workspaces (id, name, description, revision, created_at, updated_at) VALUES (?, ?, ?, 0, ?, ?)`,
		w.ID, w.Name, w.Description, ts(now), ts(now))
	if err != nil {
		return nil, err
	}
	return &w, nil
}

// List returns all workspaces, most recently updated first.
func (s *Service) List(ctx context.Context) ([]Summary, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT w.id, w.name, w.description, w.revision, w.created_at, w.updated_at,
		(SELECT COUNT(*) FROM instances i WHERE i.workspace_id = w.id),
		(SELECT COUNT(*) FROM wires r WHERE r.workspace_id = w.id)
		FROM workspaces w ORDER BY w.updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Summary
	for rows.Next() {
		var sm Summary
		var c, u string
		if err := rows.Scan(&sm.ID, &sm.Name, &sm.Description, &sm.Revision, &c, &u, &sm.Components, &sm.Wires); err != nil {
			return nil, err
		}
		sm.CreatedAt, sm.UpdatedAt = pts(c), pts(u)
		out = append(out, sm)
	}
	return out, rows.Err()
}

// Get returns a copy of the current workspace content.
func (s *Service) Get(ctx context.Context, id string) (*model.Snapshot, error) {
	l := s.lockFor(id)
	l.Lock()
	defer l.Unlock()
	snap, err := s.load(ctx, id)
	if err != nil {
		return nil, err
	}
	return snap.Clone(), nil
}

// Delete removes a workspace and its history.
func (s *Service) Delete(ctx context.Context, id string) error {
	if !ValidID(id) {
		return errf(CodeNotFound, "workspace %q not found", id)
	}
	l := s.lockFor(id)
	l.Lock()
	res, err := s.db.ExecContext(ctx, `DELETE FROM workspaces WHERE id = ?`, id)
	if err == nil {
		s.mu.Lock()
		delete(s.cache, id)
		delete(s.views, id)
		s.mu.Unlock()
	}
	l.Unlock()
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errf(CodeNotFound, "workspace %q not found", id)
	}
	s.pub.WorkspaceDeleted(id)
	return nil
}

// OperationsSince returns operations with revision > since, oldest first.
// limit <= 0 means no limit.
func (s *Service) OperationsSince(ctx context.Context, id string, since int64, limit int) ([]model.Operation, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	q := `SELECT revision, actor_name, actor_kind, at, changes FROM operations WHERE workspace_id = ? AND revision > ? ORDER BY revision`
	args := []any{id, since}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Operation
	for rows.Next() {
		op := model.Operation{WorkspaceID: id}
		var at, changes string
		if err := rows.Scan(&op.Revision, &op.Actor.Name, &op.Actor.Kind, &at, &changes); err != nil {
			return nil, err
		}
		op.At = pts(at)
		if err := unmarshal(changes, &op.Changes); err != nil {
			return nil, err
		}
		out = append(out, op)
	}
	return out, rows.Err()
}

// Result is the outcome of an accepted Apply.
type Result struct {
	Operation *model.Operation `json:"operation"`
	Revision  int64            `json:"revision"`
	// Refs maps batch refs (and "#<index>" for every add) to the created instance ids.
	Refs map[string]string `json:"refs,omitempty"`
	// Notices tell what a layout operation could not keep or complete.
	Notices []string `json:"notices,omitempty"`
}

// Apply validates and applies a batch atomically as one new revision.
// If baseRevision is non-nil, the batch is rejected with revision_conflict
// when any entity it touches changed after that revision.
func (s *Service) Apply(ctx context.Context, wsID string, actor model.Actor, baseRevision *int64, ops []Op) (*Result, error) {
	if len(ops) == 0 {
		return nil, errf(CodeBadRequest, "no operations given")
	}
	if len(ops) > 500 {
		return nil, errf(CodeBadRequest, "at most 500 operations per batch")
	}
	actor = actor.Normalize()
	l := s.lockFor(wsID)
	l.Lock()
	defer l.Unlock()
	cur, err := s.load(ctx, wsID)
	if err != nil {
		return nil, err
	}
	a := &applier{svc: s, orig: cur, work: cur.Clone(), refs: map[string]string{}, changes: map[string]*model.Change{}}
	for i, op := range ops {
		if err := a.apply(op, i); err != nil {
			if e, ok := err.(*Error); ok {
				idx := i
				e.OpIndex = &idx
				e.Revision = cur.Revision
				return nil, e
			}
			return nil, err
		}
	}
	if baseRevision != nil {
		if err := a.checkBase(*baseRevision); err != nil {
			return nil, err
		}
	}
	if len(a.unplaced) > 0 {
		circuit.Layout(a.work, s.types, a.unplaced)
	}
	rev := cur.Revision + 1
	now := s.now()
	op := &model.Operation{WorkspaceID: wsID, Revision: rev, Actor: actor, At: now, Changes: []model.Change{}}
	for _, key := range a.order {
		c, ok := a.changes[key]
		if !ok {
			continue // added then removed within the batch
		}
		switch c.Entity {
		case model.EntityInstance:
			if c.Kind != model.ChangeDelete {
				in, _ := a.work.Instance(c.ID)
				in.LastRev = rev
				cp := *in
				cp.Props = copyProps(in.Props)
				c.Component = &cp
			}
		case model.EntityWire:
			if c.Kind != model.ChangeDelete {
				w, _ := a.work.Wire(c.ID)
				w.LastRev = rev
				cp := *w
				c.Wire = &cp
			}
		case model.EntityWorkspace:
			ws := a.work.Workspace
			ws.Revision, ws.UpdatedAt = rev, now
			c.Workspace = &ws
		default:
			a.finishLayoutChange(c, rev)
		}
		op.Changes = append(op.Changes, *c)
	}
	a.work.Revision = rev
	a.work.UpdatedAt = now
	if err := s.persist(ctx, a.work, op); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cache[wsID] = a.work
	s.mu.Unlock()
	s.pub.PublishOperation(op)
	return &Result{Operation: op, Revision: rev, Refs: a.refs, Notices: a.notices}, nil
}

func copyProps(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// applier accumulates the effects of a batch on a working copy.
type applier struct {
	svc      *Service
	orig     *model.Snapshot
	work     *model.Snapshot
	refs     map[string]string
	changes  map[string]*model.Change // key entity:id
	order    []string
	touched  []string // existing entity keys touched, for the base-revision guard
	unplaced []string
	adds     int
	notices  []string
}

func key(entity, id string) string { return entity + ":" + id }

func (a *applier) record(kind, entity, id string, fields ...string) {
	k := key(entity, id)
	c, ok := a.changes[k]
	if !ok {
		c = &model.Change{Kind: kind, Entity: entity, ID: id}
		a.changes[k] = c
		a.order = append(a.order, k)
		if kind != model.ChangeAdd {
			a.touched = append(a.touched, k)
		}
	} else {
		switch {
		case c.Kind == model.ChangeAdd && kind == model.ChangeDelete:
			delete(a.changes, k)
			return
		case c.Kind == model.ChangeDelete && kind != model.ChangeDelete:
			c.Kind = model.ChangeUpdate // removed and added again in one batch
		case kind == model.ChangeDelete:
			c.Kind = model.ChangeDelete
		}
	}
	for _, f := range fields {
		if !contains(c.Fields, f) {
			c.Fields = append(c.Fields, f)
		}
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func (a *applier) checkBase(base int64) error {
	for _, k := range a.touched {
		entity, id, _ := strings.Cut(k, ":")
		var last int64
		var current any
		switch entity {
		case model.EntityInstance:
			if in, _ := a.orig.Instance(id); in != nil {
				last, current = in.LastRev, in
			}
		case model.EntityWire:
			if w, _ := a.orig.Wire(id); w != nil {
				last, current = w.LastRev, w
			}
		default:
			last, current = a.layoutRev(entity, id)
		}
		if last > base {
			e := errf(CodeRevisionConflict, "%s %s changed at revision %d, after base revision %d", entity, id, last, base)
			e.Revision = a.orig.Revision
			e.Current = current
			return e
		}
	}
	return nil
}

var designatorRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,15}$`)

const maxCoord = 100000

func (a *applier) apply(op Op, idx int) error {
	switch op.Op {
	case OpAddComponent:
		return a.addComponent(op)
	case OpUpdateComponent:
		return a.updateComponent(op)
	case OpRemoveComponent:
		in, err := a.resolveInstance(op.ID)
		if err != nil {
			return err
		}
		a.removeInstance(in.ID)
		return nil
	case OpAddWire:
		return a.addWire(op)
	case OpUpdateWire:
		return a.updateWire(op)
	case OpRemoveWire:
		w, _ := a.work.Wire(op.ID)
		if w == nil {
			return errf(CodeNotFound, "wire %q not found", op.ID)
		}
		a.record(model.ChangeDelete, model.EntityWire, w.ID)
		a.setDeletedState(model.EntityWire, w.ID)
		_, i := a.work.Wire(w.ID)
		a.work.Wires = append(a.work.Wires[:i], a.work.Wires[i+1:]...)
		return nil
	case OpRenameWorkspace:
		var fields []string
		if op.Name != nil {
			n := strings.TrimSpace(*op.Name)
			if n == "" || len(n) > 120 {
				return errf(CodeValidation, "workspace name must be 1-120 characters")
			}
			a.work.Name = n
			fields = append(fields, "name")
		}
		if op.Description != nil {
			a.work.Description = strings.TrimSpace(*op.Description)
			fields = append(fields, "description")
		}
		if len(fields) == 0 {
			return errf(CodeBadRequest, "rename_workspace needs name or description")
		}
		a.record(model.ChangeUpdate, model.EntityWorkspace, a.work.ID, fields...)
		return nil
	case "":
		return errf(CodeBadRequest, "missing \"op\"")
	default:
		if known, err := a.applyLayout(op); known {
			return err
		}
		return errf(CodeBadRequest, "unknown op %q (want add_component, update_component, remove_component, add_wire, update_wire, remove_wire, rename_workspace, "+
			"add_board, update_board, remove_board, place_part, unplace_part, add_cable, update_cable, remove_cable, auto_wire or update_cut_settings)", op.Op)
	}
}

// setDeletedState stores the last state of a deleted entity in its change.
func (a *applier) setDeletedState(entity, id string) {
	c, ok := a.changes[key(entity, id)]
	if !ok {
		return
	}
	switch entity {
	case model.EntityInstance:
		if in, _ := a.work.Instance(id); in != nil {
			cp := *in
			c.Component = &cp
		}
	case model.EntityWire:
		if w, _ := a.work.Wire(id); w != nil {
			cp := *w
			c.Wire = &cp
		}
	}
}

func (a *applier) typeOf(in *model.Instance) *library.ComponentType {
	t, _ := a.svc.types.Get(in.TypeID)
	return t
}

func (a *applier) addComponent(op Op) error {
	if op.Type == "" {
		return errf(CodeValidation, "add_component needs \"type\"")
	}
	t, ok := a.svc.types.Get(op.Type)
	if !ok {
		e := errf(CodeUnknownType, "unknown component type %q", op.Type)
		e.Suggestions = a.svc.types.Suggest(op.Type, 5)
		if len(e.Suggestions) > 0 {
			e.Message += "; closest matches: " + strings.Join(e.Suggestions, ", ")
		}
		return e
	}
	if len(a.work.Instances) >= 1000 {
		return errf(CodeValidation, "a workspace holds at most 1000 components")
	}
	in := model.Instance{ID: shortID("c"), TypeID: t.ID, Props: map[string]string{}}
	for _, p := range t.Props {
		if p.Default != "" {
			in.Props[p.Key] = p.Default
		}
	}
	if err := setProps(t, in.Props, op.Props); err != nil {
		return err
	}
	if op.Designator != nil {
		if err := a.checkDesignator(*op.Designator, ""); err != nil {
			return err
		}
		in.Designator = *op.Designator
	} else {
		in.Designator = a.nextDesignator(t.Prefix)
	}
	switch {
	case op.X != nil && op.Y != nil:
		if err := checkCoord(*op.X, *op.Y); err != nil {
			return err
		}
		in.X, in.Y = *op.X, *op.Y
	case op.X != nil || op.Y != nil:
		return errf(CodeValidation, "give both x and y, or neither for automatic placement")
	default:
		a.unplaced = append(a.unplaced, in.ID)
	}
	if op.Rotation != nil {
		r, err := normRotation(*op.Rotation)
		if err != nil {
			return err
		}
		in.Rotation = r
	}
	if op.Ref != "" {
		if _, dup := a.refs[op.Ref]; dup {
			return errf(CodeValidation, "duplicate ref %q in batch", op.Ref)
		}
		a.refs[op.Ref] = in.ID
	}
	a.refs["#"+strconv.Itoa(a.adds)] = in.ID
	a.adds++
	a.work.Instances = append(a.work.Instances, in)
	a.record(model.ChangeAdd, model.EntityInstance, in.ID)
	return nil
}

func checkCoord(x, y float64) error {
	if math.IsNaN(x) || math.IsNaN(y) || math.Abs(x) > maxCoord || math.Abs(y) > maxCoord {
		return errf(CodeValidation, "coordinates must be within ±%d", maxCoord)
	}
	return nil
}

func normRotation(r int) (int, error) {
	r = ((r % 360) + 360) % 360
	if r%90 != 0 {
		return 0, errf(CodeValidation, "rotation must be 0, 90, 180 or 270")
	}
	return r, nil
}

func setProps(t *library.ComponentType, dst, src map[string]string) error {
	for k, v := range src {
		def, ok := t.Prop(k)
		if !ok {
			var keys []string
			for _, p := range t.Props {
				keys = append(keys, p.Key)
			}
			if len(keys) == 0 {
				return errf(CodeValidation, "%s has no configurable properties (got %q)", t.Name, k)
			}
			return errf(CodeValidation, "%s has no property %q (valid: %s)", t.Name, k, strings.Join(keys, ", "))
		}
		v = strings.TrimSpace(v)
		if len(v) > 64 {
			return errf(CodeValidation, "property %q is longer than 64 characters", k)
		}
		switch def.Type {
		case library.PropEnum:
			if !contains(def.Options, v) {
				return errf(CodeValidation, "property %q must be one of %s", k, strings.Join(def.Options, ", "))
			}
		case library.PropNumber:
			if _, err := strconv.ParseFloat(v, 64); err != nil {
				return errf(CodeValidation, "property %q must be a number", k)
			}
		}
		dst[k] = v
	}
	return nil
}

func (a *applier) checkDesignator(d, selfID string) error {
	if !designatorRe.MatchString(d) {
		return errf(CodeValidation, "designator %q must start with a letter and use letters, digits, - or _ (max 16)", d)
	}
	if other := a.work.InstanceByDesignator(d); other != nil && other.ID != selfID {
		return errf(CodeDesignatorConflict, "designator %s is already used by another component", d)
	}
	return nil
}

func (a *applier) nextDesignator(prefix string) string {
	maxN := 0
	for _, in := range a.work.Instances {
		if strings.HasPrefix(in.Designator, prefix) {
			if n, err := strconv.Atoi(in.Designator[len(prefix):]); err == nil && n > maxN {
				maxN = n
			}
		}
	}
	return prefix + strconv.Itoa(maxN+1)
}

// resolveInstance finds a component by batch ref, id or designator.
func (a *applier) resolveInstance(ref string) (*model.Instance, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, errf(CodeValidation, "component reference is empty")
	}
	if id, ok := a.refs[strings.TrimPrefix(ref, "$")]; ok {
		ref = id
	}
	if in, _ := a.work.Instance(ref); in != nil {
		return in, nil
	}
	if in := a.work.InstanceByDesignator(ref); in != nil {
		return in, nil
	}
	e := errf(CodeNotFound, "component %q not found", ref)
	return nil, e
}

func (a *applier) updateComponent(op Op) error {
	in, err := a.resolveInstance(op.ID)
	if err != nil {
		return err
	}
	t := a.typeOf(in)
	var fields []string
	if op.Designator != nil && *op.Designator != in.Designator {
		if err := a.checkDesignator(*op.Designator, in.ID); err != nil {
			return err
		}
		in.Designator = *op.Designator
		fields = append(fields, "designator")
	}
	if op.X != nil || op.Y != nil {
		x, y := in.X, in.Y
		if op.X != nil {
			x = *op.X
		}
		if op.Y != nil {
			y = *op.Y
		}
		if err := checkCoord(x, y); err != nil {
			return err
		}
		in.X, in.Y = x, y
		fields = append(fields, "position")
	}
	if op.Rotation != nil {
		r, err := normRotation(*op.Rotation)
		if err != nil {
			return err
		}
		in.Rotation = r
		fields = append(fields, "rotation")
	}
	if len(op.Props) > 0 {
		if t == nil {
			return errf(CodeUnknownType, "component type %q is no longer in the library", in.TypeID)
		}
		if err := setProps(t, in.Props, op.Props); err != nil {
			return err
		}
		fields = append(fields, "props")
	}
	if len(fields) == 0 {
		return errf(CodeBadRequest, "update_component for %s changes nothing (give designator, x/y, rotation or props)", in.Designator)
	}
	kind := model.ChangeUpdate
	if c, ok := a.changes[key(model.EntityInstance, in.ID)]; ok && c.Kind == model.ChangeAdd {
		kind = model.ChangeAdd
		// a positioned update of a just-added part removes it from auto layout
		if op.X != nil || op.Y != nil {
			a.unplaced = remove(a.unplaced, in.ID)
		}
	}
	a.record(kind, model.EntityInstance, in.ID, fields...)
	return nil
}

func remove(xs []string, x string) []string {
	out := xs[:0]
	for _, v := range xs {
		if v != x {
			out = append(out, v)
		}
	}
	return out
}

func (a *applier) removeInstance(id string) {
	// cascade: wires attached to the instance
	kept := a.work.Wires[:0]
	var removedWires []model.Wire
	for _, w := range a.work.Wires {
		if w.A.Instance == id || w.B.Instance == id {
			removedWires = append(removedWires, w)
			continue
		}
		kept = append(kept, w)
	}
	for _, w := range removedWires {
		a.record(model.ChangeDelete, model.EntityWire, w.ID)
		if c, ok := a.changes[key(model.EntityWire, w.ID)]; ok {
			cp := w
			c.Wire = &cp
		}
	}
	a.work.Wires = kept
	a.unplace(id)
	a.record(model.ChangeDelete, model.EntityInstance, id)
	a.setDeletedState(model.EntityInstance, id)
	_, i := a.work.Instance(id)
	a.work.Instances = append(a.work.Instances[:i], a.work.Instances[i+1:]...)
	a.unplaced = remove(a.unplaced, id)
}

// resolvePin finds a pin by id, then case-insensitive id, then label.
// Several label matches on the same internal net (e.g. two GND pins) resolve
// to the first one.
func resolvePin(t *library.ComponentType, ref string) (*library.Pin, []string, error) {
	var all []string
	for _, p := range t.Pins {
		all = append(all, p.ID)
	}
	if p, ok := t.Pin(ref); ok {
		return p, all, nil
	}
	norm := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		if i := strings.Index(s, " ("); i > 0 {
			s = s[:i]
		}
		return s
	}
	r := strings.ToLower(strings.TrimSpace(ref))
	var cands []*library.Pin
	for i := range t.Pins {
		if strings.ToLower(t.Pins[i].ID) == r {
			return &t.Pins[i], all, nil
		}
	}
	for i := range t.Pins {
		p := &t.Pins[i]
		if strings.ToLower(p.Label) == r || norm(p.Label) == norm(ref) {
			cands = append(cands, p)
		}
	}
	switch {
	case len(cands) == 1:
		return cands[0], all, nil
	case len(cands) > 1:
		same := cands[0].InternalNet != ""
		for _, c := range cands[1:] {
			same = same && c.InternalNet == cands[0].InternalNet
		}
		if same {
			return cands[0], all, nil
		}
		var ids []string
		for _, c := range cands {
			ids = append(ids, c.ID)
		}
		return nil, all, fmt.Errorf("pin %q is ambiguous on %s (matches %s)", ref, t.Name, strings.Join(ids, ", "))
	}
	return nil, all, fmt.Errorf("%s has no pin %q", t.Name, ref)
}

func (a *applier) resolveEndpoint(e *EndpointRef, which string) (model.Endpoint, error) {
	if e == nil {
		return model.Endpoint{}, errf(CodeInvalidEndpoint, "add_wire needs endpoint %q", which)
	}
	in, err := a.resolveInstance(e.Instance)
	if err != nil {
		ee := err.(*Error)
		ee.Code = CodeInvalidEndpoint
		ee.Message = fmt.Sprintf("endpoint %s: %s", e, ee.Message)
		return model.Endpoint{}, ee
	}
	t := a.typeOf(in)
	if t == nil {
		return model.Endpoint{}, errf(CodeInvalidEndpoint, "endpoint %s: component type %q is no longer in the library", e, in.TypeID)
	}
	p, all, err := resolvePin(t, e.Pin)
	if err != nil {
		ee := errf(CodeInvalidEndpoint, "endpoint %s: %v", e, err)
		ee.ValidPins = all
		return model.Endpoint{}, ee
	}
	return model.Endpoint{Instance: in.ID, Pin: p.ID}, nil
}

func validColor(c string) error {
	if c == "" || regexp.MustCompile(`^(#[0-9a-fA-F]{3,8}|[a-z]{3,20})$`).MatchString(c) {
		return nil
	}
	return errf(CodeValidation, "color %q must be a CSS color name or #hex", c)
}

func checkWaypoints(ps []model.Point) error {
	if len(ps) > 50 {
		return errf(CodeValidation, "at most 50 waypoints per wire")
	}
	for _, p := range ps {
		if err := checkCoord(p.X, p.Y); err != nil {
			return err
		}
	}
	return nil
}

func (a *applier) addWire(op Op) error {
	ea, err := a.resolveEndpoint(op.A, "a")
	if err != nil {
		return err
	}
	eb, err := a.resolveEndpoint(op.B, "b")
	if err != nil {
		return err
	}
	if ea == eb {
		return errf(CodeValidation, "a wire cannot connect pin %s to itself", op.A)
	}
	for _, w := range a.work.Wires {
		if (w.A == ea && w.B == eb) || (w.A == eb && w.B == ea) {
			return errf(CodeValidation, "%s and %s are already connected by wire %s", op.A, op.B, w.ID)
		}
	}
	if len(a.work.Wires) >= 3000 {
		return errf(CodeValidation, "a workspace holds at most 3000 wires")
	}
	w := model.Wire{ID: shortID("w"), A: ea, B: eb}
	if op.Color != nil {
		if err := validColor(*op.Color); err != nil {
			return err
		}
		w.Color = *op.Color
	}
	if op.Label != nil {
		w.Label = strings.TrimSpace(*op.Label)
	}
	if op.Waypoints != nil {
		if err := checkWaypoints(*op.Waypoints); err != nil {
			return err
		}
		w.Waypoints = *op.Waypoints
	}
	a.work.Wires = append(a.work.Wires, w)
	a.record(model.ChangeAdd, model.EntityWire, w.ID)
	return nil
}

func (a *applier) updateWire(op Op) error {
	w, _ := a.work.Wire(op.ID)
	if w == nil {
		return errf(CodeNotFound, "wire %q not found", op.ID)
	}
	var fields []string
	if op.Color != nil {
		if err := validColor(*op.Color); err != nil {
			return err
		}
		w.Color = *op.Color
		fields = append(fields, "color")
	}
	if op.Label != nil {
		w.Label = strings.TrimSpace(*op.Label)
		fields = append(fields, "label")
	}
	if op.Waypoints != nil {
		if err := checkWaypoints(*op.Waypoints); err != nil {
			return err
		}
		w.Waypoints = *op.Waypoints
		fields = append(fields, "waypoints")
	}
	if len(fields) == 0 {
		return errf(CodeBadRequest, "update_wire changes nothing (give color, label or waypoints)")
	}
	kind := model.ChangeUpdate
	if c, ok := a.changes[key(model.EntityWire, w.ID)]; ok && c.Kind == model.ChangeAdd {
		kind = model.ChangeAdd
	}
	a.record(kind, model.EntityWire, w.ID, fields...)
	return nil
}

// WorkspacesUsingType implements library.Usage.
func (s *Service) WorkspacesUsingType(ctx context.Context, typeID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT w.name, w.id FROM instances i JOIN workspaces w ON w.id = i.workspace_id WHERE i.type_id = ? ORDER BY w.name`, typeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n, id string
		if err := rows.Scan(&n, &id); err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("%s (%s)", n, id))
	}
	return out, rows.Err()
}

// WiresOnPins implements library.Usage.
func (s *Service) WiresOnPins(ctx context.Context, typeID string, pins []string) ([]string, error) {
	if len(pins) == 0 {
		return nil, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(pins)), ",")
	args := []any{typeID}
	for range 2 {
		for _, p := range pins {
			args = append(args, p)
		}
	}
	q := `SELECT w.name, i.designator, r.id, r.a_pin, r.b_pin, r.a_instance = i.id
		FROM wires r JOIN instances i ON i.workspace_id = r.workspace_id
		JOIN workspaces w ON w.id = r.workspace_id
		WHERE i.type_id = ? AND ((r.a_instance = i.id AND r.a_pin IN (` + ph + `)) OR (r.b_instance = i.id AND r.b_pin IN (` + ph + `)))`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var ws, des, id, ap, bp string
		var isA bool
		if err := rows.Scan(&ws, &des, &id, &ap, &bp, &isA); err != nil {
			return nil, err
		}
		pin := bp
		if isA {
			pin = ap
		}
		out = append(out, fmt.Sprintf("%s: wire %s on %s.%s", ws, id, des, pin))
	}
	sort.Strings(out)
	return out, rows.Err()
}
