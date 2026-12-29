package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"circuitwb/internal/model"
)

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func pts(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

func unmarshal(s string, v any) error { return json.Unmarshal([]byte(s), v) }

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// load returns the cached snapshot, reading it from the database on first
// use. Callers must hold the workspace lock.
func (s *Service) load(ctx context.Context, id string) (*model.Snapshot, error) {
	if !ValidID(id) {
		return nil, errf(CodeNotFound, "workspace %q not found", id)
	}
	s.mu.Lock()
	snap, ok := s.cache[id]
	s.mu.Unlock()
	if ok {
		return snap, nil
	}
	snap = &model.Snapshot{Instances: []model.Instance{}, Wires: []model.Wire{}, Boards: []model.Board{}, Placements: []model.Placement{}, Cables: []model.Cable{}}
	var c, u string
	err := s.db.QueryRowContext(ctx, `SELECT id, name, description, revision, created_at, updated_at, tip_mm, slack_mm, next_cable FROM workspaces WHERE id = ?`, id).
		Scan(&snap.ID, &snap.Name, &snap.Description, &snap.Revision, &c, &u, &snap.Cutting.TipMM, &snap.Cutting.SlackMM, &snap.Cutting.NextCable)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errf(CodeNotFound, "workspace %q not found", id)
	}
	if err != nil {
		return nil, err
	}
	snap.CreatedAt, snap.UpdatedAt = pts(c), pts(u)

	rows, err := s.db.QueryContext(ctx, `SELECT id, type_id, designator, x, y, rotation, props, last_rev FROM instances WHERE workspace_id = ? ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var in model.Instance
		var props string
		if err := rows.Scan(&in.ID, &in.TypeID, &in.Designator, &in.X, &in.Y, &in.Rotation, &props, &in.LastRev); err != nil {
			rows.Close()
			return nil, err
		}
		in.Props = map[string]string{}
		if err := unmarshal(props, &in.Props); err != nil {
			rows.Close()
			return nil, err
		}
		snap.Instances = append(snap.Instances, in)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.db.QueryContext(ctx, `SELECT id, a_instance, a_pin, b_instance, b_pin, color, label, waypoints, last_rev FROM wires WHERE workspace_id = ? ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var w model.Wire
		var wp string
		if err := rows.Scan(&w.ID, &w.A.Instance, &w.A.Pin, &w.B.Instance, &w.B.Pin, &w.Color, &w.Label, &wp, &w.LastRev); err != nil {
			rows.Close()
			return nil, err
		}
		if err := unmarshal(wp, &w.Waypoints); err != nil {
			rows.Close()
			return nil, err
		}
		snap.Wires = append(snap.Wires, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.loadLayout(ctx, snap); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cache[id] = snap
	s.mu.Unlock()
	return snap, nil
}

// persist writes the effects of op (already applied to snap) in one transaction.
func (s *Service) persist(ctx context.Context, snap *model.Snapshot, op *model.Operation) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tx.Rollback()
		}
	}()
	res, err := tx.ExecContext(ctx, `UPDATE workspaces SET name = ?, description = ?, revision = ?, updated_at = ?,
		tip_mm = ?, slack_mm = ?, next_cable = ? WHERE id = ? AND revision = ?`,
		snap.Name, snap.Description, op.Revision, ts(op.At),
		snap.Cutting.TipMM, snap.Cutting.SlackMM, snap.Cutting.NextCable, snap.ID, op.Revision-1)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errf(CodeNotFound, "workspace %q not found", snap.ID)
	}
	for _, c := range op.Changes {
		switch c.Entity {
		case model.EntityInstance:
			if c.Kind == model.ChangeDelete {
				_, err = tx.ExecContext(ctx, `DELETE FROM instances WHERE workspace_id = ? AND id = ?`, snap.ID, c.ID)
			} else {
				in := c.Component
				_, err = tx.ExecContext(ctx, `INSERT INTO instances (workspace_id, id, type_id, designator, x, y, rotation, props, last_rev)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT (workspace_id, id) DO UPDATE SET designator = excluded.designator, x = excluded.x, y = excluded.y,
					rotation = excluded.rotation, props = excluded.props, last_rev = excluded.last_rev`,
					snap.ID, in.ID, in.TypeID, in.Designator, in.X, in.Y, in.Rotation, mustJSON(in.Props), in.LastRev)
			}
		case model.EntityWire:
			if c.Kind == model.ChangeDelete {
				_, err = tx.ExecContext(ctx, `DELETE FROM wires WHERE workspace_id = ? AND id = ?`, snap.ID, c.ID)
			} else {
				w := c.Wire
				wp := w.Waypoints
				if wp == nil {
					wp = []model.Point{}
				}
				_, err = tx.ExecContext(ctx, `INSERT INTO wires (workspace_id, id, a_instance, a_pin, b_instance, b_pin, color, label, waypoints, last_rev)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT (workspace_id, id) DO UPDATE SET color = excluded.color, label = excluded.label,
					waypoints = excluded.waypoints, last_rev = excluded.last_rev`,
					snap.ID, w.ID, w.A.Instance, w.A.Pin, w.B.Instance, w.B.Pin, w.Color, w.Label, mustJSON(wp), w.LastRev)
			}
		default:
			err = persistLayoutChange(ctx, tx, snap.ID, c)
		}
		if err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO operations (workspace_id, revision, actor_name, actor_kind, at, changes) VALUES (?, ?, ?, ?, ?, ?)`,
		snap.ID, op.Revision, op.Actor.Name, op.Actor.Kind, ts(op.At), mustJSON(op.Changes))
	if err != nil {
		return err
	}
	return tx.Commit()
}
