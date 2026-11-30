-- +goose Up
CREATE TABLE workspaces (
	id          TEXT PRIMARY KEY,
	name        TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	revision    INTEGER NOT NULL DEFAULT 0,
	created_at  TEXT NOT NULL,
	updated_at  TEXT NOT NULL
);
CREATE TABLE instances (
	workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
	id           TEXT NOT NULL,
	type_id      TEXT NOT NULL,
	designator   TEXT NOT NULL,
	x            REAL NOT NULL,
	y            REAL NOT NULL,
	rotation     INTEGER NOT NULL DEFAULT 0,
	props        TEXT NOT NULL DEFAULT '{}',
	last_rev     INTEGER NOT NULL,
	PRIMARY KEY (workspace_id, id)
);
CREATE INDEX instances_type ON instances(type_id);
CREATE TABLE wires (
	workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
	id           TEXT NOT NULL,
	a_instance   TEXT NOT NULL,
	a_pin        TEXT NOT NULL,
	b_instance   TEXT NOT NULL,
	b_pin        TEXT NOT NULL,
	color        TEXT NOT NULL DEFAULT '',
	label        TEXT NOT NULL DEFAULT '',
	waypoints    TEXT NOT NULL DEFAULT '[]',
	last_rev     INTEGER NOT NULL,
	PRIMARY KEY (workspace_id, id)
);
CREATE TABLE component_types (
	id          TEXT PRIMARY KEY,
	definition  TEXT NOT NULL,
	created_at  TEXT NOT NULL,
	updated_at  TEXT NOT NULL
);
CREATE TABLE operations (
	workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
	revision     INTEGER NOT NULL,
	actor_name   TEXT NOT NULL,
	actor_kind   TEXT NOT NULL,
	at           TEXT NOT NULL,
	changes      TEXT NOT NULL,
	PRIMARY KEY (workspace_id, revision)
);

-- +goose Down
DROP TABLE operations;
DROP TABLE wires;
DROP TABLE instances;
DROP TABLE component_types;
DROP TABLE workspaces;
