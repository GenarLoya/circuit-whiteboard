-- +goose Up
ALTER TABLE workspaces ADD COLUMN tip_mm REAL NOT NULL DEFAULT 7;
ALTER TABLE workspaces ADD COLUMN slack_mm REAL NOT NULL DEFAULT 3;
ALTER TABLE workspaces ADD COLUMN next_cable INTEGER NOT NULL DEFAULT 1;
CREATE TABLE boards (
	workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
	id           TEXT NOT NULL,
	kind         TEXT NOT NULL,
	x            INTEGER NOT NULL,
	y            INTEGER NOT NULL,
	split_rails  INTEGER NOT NULL DEFAULT 0,
	last_rev     INTEGER NOT NULL,
	PRIMARY KEY (workspace_id, id)
);
CREATE TABLE placements (
	workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
	instance_id  TEXT NOT NULL,
	mode         TEXT NOT NULL,
	x            INTEGER NOT NULL,
	y            INTEGER NOT NULL,
	rotation     INTEGER NOT NULL DEFAULT 0,
	x2           INTEGER NOT NULL DEFAULT 0,
	y2           INTEGER NOT NULL DEFAULT 0,
	board        TEXT NOT NULL DEFAULT '',
	side         TEXT NOT NULL DEFAULT '',
	last_rev     INTEGER NOT NULL,
	PRIMARY KEY (workspace_id, instance_id)
);
CREATE TABLE cables (
	workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
	id           TEXT NOT NULL,
	number       INTEGER NOT NULL,
	a            TEXT NOT NULL,
	b            TEXT NOT NULL,
	color        TEXT NOT NULL DEFAULT '',
	label        TEXT NOT NULL DEFAULT '',
	origin       TEXT NOT NULL,
	fixed        INTEGER NOT NULL DEFAULT 0,
	bends        TEXT NOT NULL DEFAULT '[]',
	measured     TEXT NOT NULL DEFAULT '[]',
	cut          INTEGER NOT NULL DEFAULT 0,
	cut_mm       INTEGER NOT NULL DEFAULT 0,
	cut_route    TEXT NOT NULL DEFAULT '[]',
	last_rev     INTEGER NOT NULL,
	PRIMARY KEY (workspace_id, id)
);

-- +goose Down
DROP TABLE cables;
DROP TABLE placements;
DROP TABLE boards;
ALTER TABLE workspaces DROP COLUMN next_cable;
ALTER TABLE workspaces DROP COLUMN slack_mm;
ALTER TABLE workspaces DROP COLUMN tip_mm;
