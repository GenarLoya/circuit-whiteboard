# Tasks

## 1. Setup

- [x] 1.1 `git init`, create `go.mod` (module `circuitwb`), `.gitignore` (`/.data/`, binaries) and the package layout from design D10; verify `go build ./...` succeeds and `git check-ignore .data/circuitwb.db` reports the path as ignored
- [x] 1.2 Add dependencies `modernc.org/sqlite` and `github.com/modelcontextprotocol/go-sdk`; vendor htmx 2.x into `internal/web/static/vendor/` (htmx-ext-sse dropped, see design D2); verify `go mod tidy` and `go build ./...` succeed
- [x] 1.3 Implement `internal/config` (env vars `CIRCUITWB_ADDR`, `CIRCUITWB_DATA_DIR`, `CIRCUITWB_PUBLIC_URL`, `CIRCUITWB_LOG_LEVEL`, `CIRCUITWB_TRUST_PROXY`, flags override env, validation errors name the variable); verify table-driven tests for defaults (data dir `./.data` outside Docker), overrides and an invalid `CIRCUITWB_PUBLIC_URL`, and that `go run ./cmd/circuitwb serve` creates `./.data/circuitwb.db` while `git status` stays clean
- [x] 1.4 Add `.env` loading to `internal/config` (built-in parser, `--env-file` override, precedence flags > env > `.env` > defaults, line-numbered parse errors), commit `.env.example` with every variable, add `.env` to `.gitignore`; verify tests for value from `.env`, env overriding `.env`, missing file and malformed line, and `git check-ignore .env` reports it ignored
- [x] 1.5 Implement `cmd/circuitwb` with `serve`, `mcp-stdio --server` (stub) and `healthcheck` subcommands, slog JSON logging and request-log middleware, `/healthz` and `/readyz`, data-dir lock file, and graceful shutdown on SIGTERM (10 s); verify `circuitwb serve` answers `/healthz` with 200, `circuitwb healthcheck` exits 0, a second instance on the same data dir exits with an error, and SIGTERM exits 0

## 2. Component library

- [x] 2.1 Define `ComponentType`/pin/property types, the role and capability enums, and `Validate()` (unique type/pin ids, pins on symbol edge, known roles/caps); verify table-driven tests cover each rejection in `specs/component-library`
- [x] 2.2 Author built-in JSON definitions for every part listed in the Prebuilt catalog requirement (ESP32 DevKit V1 with full GPIO caps and 3.3 V levels, Uno, Nano, Pico, passives, sensors, modules, power) and embed them; verify a test loads all, validates them, and asserts key pins (e.g. ESP32 GPIO34–39 input-only, Uno 5 V levels)
- [x] 2.3 Implement the library store: in-memory built-ins + SQLite custom types, list/search (name, id, category, tags), get, create, update, delete with in-use and removed-wired-pin checks, JSON import/export with overwrite rules; verify tests for search "temp", read-only built-ins, delete-in-use and import collision

## 3. Workspace model and operations

- [x] 3.1 Create the SQLite schema (workspaces, instances, wires, component_types, operations, schema_version) with migrations on startup; verify a test opens a fresh DB twice without error
- [x] 3.2 Implement workspace create/get/list/rename/delete with random UUID v4 ids and share links; verify tests for create, unknown id not-found and delete
- [x] 3.3 Implement operation types and `Service.Apply` (per-workspace lock, validation, single transaction, revision +1, actor + timestamp, `last_rev` per entity, optional base-revision guard); verify tests for revision increment, atomic batch rollback with failing-op index, designator auto-assign/conflict, cascade wire delete, field-level LWW and stale-write conflict
- [x] 3.4 Implement `OperationsSince(ws, rev)`; verify test returns ordered ops after revision 5
- [x] 3.5 Verify persistence: integration test applies ops, closes and reopens the DB, and gets identical content and revision

## 4. Circuit analysis

- [x] 4.1 Implement netlist (union-find, internal nets, naming GND/3V3/5V/labels/N###) and MCU pin map; verify tests for transitive net, ground naming and ESP32→R→LED pin map
- [x] 4.2 Implement electrical checks (unconnected required, power-ground short, 5 V onto 3.3 V-only, two supplies on one net); verify one test per rule plus a clean-circuit test
- [x] 4.3 Implement wiring guide (ground, power, then signal ordering; designator + name + pin label text); verify test matches the expected text from the spec scenario
- [x] 4.4 Implement auto layout (MCU center column, peripherals on side of connected pins, no overlaps, free-slot fallback) and hook it into `Apply` for instances without coordinates; verify test that 1 ESP32 + 4 peripherals produce non-overlapping boxes on the expected sides

## 5. Real-time hub

- [x] 5.1 Implement the in-process hub (per-workspace subscribers, buffered channels, drop slow subscribers) and publish from `Service.Apply` after commit; verify a unit test that two subscribers receive ops in revision order
- [x] 5.2 Implement `GET /whiteboard/{uuid}/events` SSE: event id = revision, `op` and `revision` events, `Last-Event-ID` replay without gaps (subscribe, replay, dedupe), `resync` event, heartbeats; verify an httptest test that reconnects from rev 20 and gets 21–24 then live events
- [x] 5.3 Implement presence (human via SSE connect/disconnect + `POST /whiteboard/{uuid}/presence` cursors throttled; agent via MCP activity with 5-min sliding expiry) broadcast as `presence` events; verify tests for join, leave on disconnect and agent expiry

## 6. REST API

- [x] 6.1 Implement `/api/v1` handlers for workspaces, instances, wires, batches, operations-since, library CRUD/import/export, netlist, wiring guide and checks; verify httptest tests for each endpoint's success response including new revision and server-assigned ids
- [x] 6.2 Implement actor headers (`X-Actor-Name`, `X-Actor-Kind`, default anonymous human) and JSON errors with codes and 400/404/409/422 mapping; verify tests for `invalid_endpoint` 422 and `revision_conflict` 409
- [x] 6.3 Document the API in `docs/api.md` with curl examples; verify each documented curl command runs against the local binary

## 7. Web UI (htmx + canvas)

- [x] 7.1 Implement base layout, CSS (blueprint grid theme) and the home page (list, create, delete via htmx); verify in the browser that creating a workspace navigates to `/whiteboard/{uuid}`
- [x] 7.2 Implement the workspace page shell: palette fragment with htmx search, property panel fragment, netlist/wiring/warnings panels refreshed on `sse:revision`, presence list, connection indicator; verify panels update after a REST edit made with curl
- [x] 7.3 Implement `canvas.js` rendering: SVG symbols from type definitions, pins with tooltips (label, role, caps, net), wires with waypoints and colors, pan/zoom; verify a workspace created via REST renders correctly
- [x] 7.4 Implement canvas editing: drag from palette to place, select, move with grid snap (one op on release), rotate, duplicate, delete key, wire drawing pin-to-pin with waypoints, wire select/recolor/label/delete, net highlight; verify each scenario in `specs/whiteboard-editor` manually in the browser
- [x] 7.5 Apply incoming `op` events to the canvas with "by <actor>" highlight, handle rejection by re-syncing the entity, reconnect with resume; verify two browser windows stay in sync and a curl edit with agent headers shows the highlight
- [x] 7.6 Implement the "Share with agent" button copying the link, MCP URL and instruction text; verify clipboard content
- [x] 7.7 Implement the custom component editor (form, pin table, live SVG preview, JSON import/export); verify a 4-pin sensor created in the UI appears in the palette and places correctly

## 8. MCP server

- [x] 8.1 Mount the go-sdk Streamable HTTP handler at `/mcp`; implement workspace resolution from id or share link, actor from `clientInfo.name`, agent presence marking; verify with MCP Inspector that initialize lists tools and resources
- [x] 8.2 Implement read tools (`list_workspaces`, `open_workspace`, `get_changes`, `search_components`, `get_component`, `get_netlist`, `get_wiring_guide`, `check_circuit`) returning text summary + structured content; verify Go tests calling tools through an in-memory MCP client
- [x] 8.3 Implement edit tools (`create_workspace`, `add_component`, `update_component`, `remove_component`, `connect`, `disconnect`, `apply_operations`, `create_component_type`) with `"U1.GPIO4"` label resolution and closest-match suggestions; verify tests for label resolution, ambiguous pin errors and unknown-type suggestions
- [x] 8.4 Implement resources `circuit://workspace/{id}` and `circuit://library` (read only, no notifications); verify reading both via the in-memory client
- [x] 8.5 Implement `circuitwb mcp-stdio --server URL` proxying tools to the REST API; verify the same tool calls over stdio return the same results as over HTTP
- [x] 8.6 Document agent setup in `docs/mcp.md` (Claude Code `claude mcp add --transport http circuitwb http://localhost:8080/mcp`, stdio alternative, example prompts for both workflows); verify the documented command connects

## 10. End-to-end verification

- [x] 10.1 Workflow 1: draw an ESP32 + DHT22 + LED circuit in the browser, connect Claude Code via MCP with the share link, and verify the agent's `get_netlist` output lets it name the correct GPIOs for firmware
- [x] 10.2 Workflow 2: ask the agent to model a circuit; verify it appears live in an open browser with agent attribution, readable auto layout and a correct wiring guide
- [x] 10.3 Write `README.md` (quick start with `go run ./cmd/circuitwb serve`, both workflows, adding custom components); verify a fresh clone runs following it

## Workflow follow-up

- Archive the change after review with the OpenSpec archive workflow.
