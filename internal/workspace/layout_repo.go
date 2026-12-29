package workspace

import (
	"context"
	"database/sql"

	"circuitwb/internal/model"
)

// loadLayout reads the breadboard layout of a workspace into snap.
func (s *Service) loadLayout(ctx context.Context, snap *model.Snapshot) error {
	each := func(q string, scan func(*sql.Rows) error) error {
		rows, err := s.db.QueryContext(ctx, q, snap.ID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	err := each(`SELECT id, kind, x, y, split_rails, last_rev FROM boards WHERE workspace_id = ? ORDER BY rowid`, func(r *sql.Rows) error {
		var b model.Board
		err := r.Scan(&b.ID, &b.Kind, &b.X, &b.Y, &b.SplitRails, &b.LastRev)
		snap.Boards = append(snap.Boards, b)
		return err
	})
	if err != nil {
		return err
	}
	err = each(`SELECT instance_id, mode, x, y, rotation, x2, y2, board, side, last_rev FROM placements WHERE workspace_id = ? ORDER BY rowid`, func(r *sql.Rows) error {
		var p model.Placement
		err := r.Scan(&p.Instance, &p.Mode, &p.X, &p.Y, &p.Rotation, &p.X2, &p.Y2, &p.Board, &p.Side, &p.LastRev)
		snap.Placements = append(snap.Placements, p)
		return err
	})
	if err != nil {
		return err
	}
	return each(`SELECT id, number, a, b, color, label, origin, fixed, bends, measured, cut, cut_mm, cut_route, last_rev
		FROM cables WHERE workspace_id = ? ORDER BY number`, func(r *sql.Rows) error {
		var c model.Cable
		var a, b, bends, measured, route string
		if err := r.Scan(&c.ID, &c.Number, &a, &b, &c.Color, &c.Label, &c.Origin, &c.Fixed, &bends, &measured, &c.Cut, &c.CutMM, &route, &c.LastRev); err != nil {
			return err
		}
		for raw, dst := range map[*string]any{&a: &c.A, &b: &c.B, &bends: &c.Bends, &measured: &c.Measured, &route: &c.CutRoute} {
			if err := unmarshal(*raw, dst); err != nil {
				return err
			}
		}
		snap.Cables = append(snap.Cables, c)
		return nil
	})
}

func persistLayoutChange(ctx context.Context, tx *sql.Tx, ws string, c model.Change) error {
	var err error
	del := c.Kind == model.ChangeDelete
	switch c.Entity {
	case model.EntityBoard:
		if del {
			_, err = tx.ExecContext(ctx, `DELETE FROM boards WHERE workspace_id = ? AND id = ?`, ws, c.ID)
			break
		}
		b := c.Board
		_, err = tx.ExecContext(ctx, `INSERT INTO boards (workspace_id, id, kind, x, y, split_rails, last_rev) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (workspace_id, id) DO UPDATE SET kind = excluded.kind, x = excluded.x, y = excluded.y,
			split_rails = excluded.split_rails, last_rev = excluded.last_rev`, ws, b.ID, b.Kind, b.X, b.Y, b.SplitRails, b.LastRev)
	case model.EntityPlacement:
		if del {
			_, err = tx.ExecContext(ctx, `DELETE FROM placements WHERE workspace_id = ? AND instance_id = ?`, ws, c.ID)
			break
		}
		p := c.Placement
		_, err = tx.ExecContext(ctx, `INSERT INTO placements (workspace_id, instance_id, mode, x, y, rotation, x2, y2, board, side, last_rev)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (workspace_id, instance_id) DO UPDATE SET mode = excluded.mode, x = excluded.x, y = excluded.y, rotation = excluded.rotation,
			x2 = excluded.x2, y2 = excluded.y2, board = excluded.board, side = excluded.side, last_rev = excluded.last_rev`,
			ws, p.Instance, p.Mode, p.X, p.Y, p.Rotation, p.X2, p.Y2, p.Board, p.Side, p.LastRev)
	case model.EntityCable:
		if del {
			_, err = tx.ExecContext(ctx, `DELETE FROM cables WHERE workspace_id = ? AND id = ?`, ws, c.ID)
			break
		}
		k := c.Cable
		_, err = tx.ExecContext(ctx, `INSERT INTO cables (workspace_id, id, number, a, b, color, label, origin, fixed, bends, measured, cut, cut_mm, cut_route, last_rev)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (workspace_id, id) DO UPDATE SET a = excluded.a, b = excluded.b, color = excluded.color, label = excluded.label,
			origin = excluded.origin, fixed = excluded.fixed, bends = excluded.bends, measured = excluded.measured,
			cut = excluded.cut, cut_mm = excluded.cut_mm, cut_route = excluded.cut_route, last_rev = excluded.last_rev`,
			ws, k.ID, k.Number, mustJSON(k.A), mustJSON(k.B), k.Color, k.Label, k.Origin, k.Fixed,
			mustJSON(k.Bends), mustJSON(k.Measured), k.Cut, k.CutMM, mustJSON(k.CutRoute), k.LastRev)
	}
	return err
}
