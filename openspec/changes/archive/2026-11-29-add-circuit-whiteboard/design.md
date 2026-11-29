# Design

## Context

Greenfield repository: only OpenSpec scaffolding exists; Go 1.27 is installed on the dev machine, Docker is only needed once the deployment tasks start. Motivation and scope are in `proposal.md`; behavior is in `specs/`. The stack is fixed by the request: Go, htmx, REST, MCP, and SSE or WebSockets. One server process must serve humans (browser) and agents (MCP) against the same state, and agent edits must appear live in the browser. Agents never need live push (see `specs/agent-mcp-server` – Resources).

## Goals / Non-Goals

**Goals:**
- Single self-contained binary (`circuitwb`) with all assets embedded, shipped as a Docker image; subcommands `serve`, `mcp-stdio` and `healthcheck`.
- One write path: UI, REST and MCP all call the same domain service, so validation, revisioning and broadcast cannot diverge.
- Snappy canvas for drag and wiring without a JS build step.

**Non-Goals:**
- Multi-node deployment or horizontal scaling: run exactly one container per data volume (in-memory hub and SQLite are per process).
- CRDT/offline editing; the server is the single authority.
- Pixel-accurate breadboard art; symbols are schematic-style boxes with labeled pins.

## Decisions

### D1. SSE for server→browser, plain HTTP for browser→server
Browser edits are `POST`/`PATCH` requests; the server pushes accepted operations over `GET /whiteboard/{uuid}/events` (SSE).
- *Why:* traffic is asymmetric (few writes, fan-out reads); SSE has built-in reconnection with `Last-Event-ID`, which maps directly to "resume from revision" (event id = revision); works with htmx's SSE extension and through proxies; no extra dependency.
- *Alternative:* WebSockets — bidirectional, but needs a library (`coder/websocket`), custom reconnect/resume logic, and gives no benefit since writes are already HTTP. Cursor/presence updates go over a small `POST /whiteboard/{uuid}/presence` throttled to ~10/s.

### D2. htmx for chrome, a small vanilla JS module for the canvas
htmx renders and swaps the home page, palette (search with `hx-trigger="keyup changed delay:200ms"`), property panel, netlist/wiring/warnings panels, and custom-component form. The SVG canvas is driven by `static/canvas.js` (~1–1.5k lines, no framework): pan/zoom, drag, wire drawing, applying SSE operation events to the DOM.
- *Why:* drag-and-drop and rubber-band wiring need per-mousemove updates that htmx round-trips cannot deliver; everything else benefits from server rendering.
- *Alternative:* full SPA (React/Svelte + JSON) — rejected, contradicts htmx choice and adds a Node build. Server-rendering the whole SVG on every change via htmx — rejected for the canvas because it loses in-progress drags and selection.
- The canvas receives JSON operation events (`event: op`); panels refresh through htmx triggers. *Implementation note:* `canvas.js` owns the single `EventSource` and re-dispatches a debounced `cw:revision` DOM event, and panels use `hx-trigger="cw:revision from:body"`. The htmx SSE extension was not used because its reconnect creates a new `EventSource`, which drops `Last-Event-ID` and breaks gap-free resume; one connection per tab also avoids doubling streams.

### D3. Domain model and storage
```
ComponentType {id, name, category, tags[], prefix, builtin, width, height,
               props[{key,label,type,default,unit}],
               pins[{id,label,side(l|r|t|b),offset,role,caps[],voltage,required,internalNet}]}
Workspace     {id, name, description, revision, createdAt, updatedAt}
Instance      {id, workspaceId, typeId, designator, x, y, rotation, props{}}
Wire          {id, workspaceId, a{instanceId,pinId}, b{instanceId,pinId}, color, label, waypoints[]}
Operation     {workspaceId, revision, actor{name,kind}, at, ops[{kind,entity,id,before,after}]}
```
SQLite via `modernc.org/sqlite` (pure Go, no CGO, keeps the single-binary goal). Tables: `workspaces`, `instances`, `wires`, `component_types` (custom only, definition as JSON), `operations` (JSON payload). Each batch is one SQL transaction: apply changes, bump revision, insert operation row. Built-in types are embedded JSON (`library/builtin/*.json` via `go:embed`) loaded into memory at start; they are never written to the DB, which makes them read-only by construction.
- *Alternative:* store each workspace as one JSON blob — simpler but makes per-entity conflict checks and "type in use" queries awkward.
- IDs: workspace ids are random UUID v4 (122 random bits, from `crypto/rand`), rendered in canonical lowercase form; instance/wire ids are short random ids unique within the workspace.

### D4. Concurrency: per-workspace serialized apply
`workspace.Service` keeps a mutex per workspace id; `Apply(ctx, wsID, actor, baseRev?, ops)` locks, validates against current state, writes in one transaction, unlocks, then publishes to the hub. This gives the total order required by `realtime-collaboration`. Field-level last-writer-wins falls out of `update` ops carrying only changed fields (a patch). The optional base revision guard checks whether any touched entity has `lastRev > baseRev` (each instance/wire row stores `last_rev`).

### D5. Broadcast hub and resume
In-process `hub` with per-workspace subscriber sets; each subscriber has a buffered channel (64). A slow subscriber whose buffer fills is dropped and will reconnect and resume. On connect with `Last-Event-ID: n`, the handler replays `operations` rows with revision > n from SQLite, then switches to live; to avoid a gap, it subscribes first, then replays, and drops live events with revision ≤ last replayed. History retention: all operations are kept (small rows); `resync` is sent only if the requested revision is greater than current (e.g. DB reset).

### D6. MCP with the official Go SDK over Streamable HTTP
`github.com/modelcontextprotocol/go-sdk` mounted at `/mcp` with the streamable HTTP handler, stateless enough that no server→client notifications are used. `circuitwb mcp-stdio --server http://localhost:8080` runs an MCP stdio server that forwards every tool call and resource read to the server's `/mcp` endpoint. It discovers the tools at startup and opens the upstream session lazily under the agent's own client name, so results are byte-identical to HTTP, edits are attributed to the agent, and the running server stays the single writer. (Forwarding to `/mcp` replaced the first idea of calling the REST API, which would have duplicated every tool.)
Tools (all JSON-schema'd, return text summary + `structuredContent`):
`list_workspaces, create_workspace, open_workspace, get_changes, search_components, get_component, create_component_type, add_component, update_component, remove_component, connect, disconnect, apply_operations, get_netlist, get_wiring_guide, check_circuit`.
Actor identity comes from the MCP client's `clientInfo.name` (e.g. "claude-code"), kind = agent. Presence: an MCP tool call touching a workspace marks the agent present for 5 minutes (sliding), published to the hub as presence events.
- *Alternative:* hand-rolled JSON-RPC — rejected; SDK tracks protocol revisions.

### D7. Pin addressing for agents
Endpoints accept `"U1.GPIO4"` strings or `{instance, pin}` objects; instance may be id or designator, pin may be id or label (case-insensitive). Ambiguity or misses return an error listing valid pins. Unknown type ids return closest matches by Levenshtein over id/name/tags.

### D8. Netlist, checks and wiring guide as pure functions
`circuit` package: `Netlist(ws, types)` via union-find over wire endpoints plus `internalNet` groups; naming by role (`GND`, `3V3`, `5V`, `VIN`) then wire label then `N001…`. MCU pin map = instances whose category is `microcontroller`. `Check()` implements the four rules in the spec using pin roles/voltages. `WiringGuide()` sorts wires: ground, power, then signal by MCU pin order. Pure functions → table-driven tests with no DB.

### D9. Auto layout
Simple deterministic placer, not a graph-layout engine: MCUs placed in a center column; each peripheral is assigned to the MCU side (left/right/top/bottom) where most of its connected pins sit, stacked outward with fixed gaps; fallback is first free grid slot scanning right-then-down. Applied only to instances created without coordinates within a batch, after wires in the same batch are known.

### D10. Package layout
```
cmd/circuitwb/          main: serve | mcp-stdio | healthcheck
internal/config/        env + flag + .env parsing and validation
internal/model/         shared plain data types (breaks the workspace ↔ circuit import cycle)
internal/db/            SQLite open, data-dir lock, migrations
internal/server/        wiring, health, base URL, logging, graceful shutdown
internal/library/       types, validation, builtin/*.json (embed), custom store
internal/workspace/     model, ops, service (Apply), sqlite repo
internal/circuit/       netlist, checks, wiring guide, layout
internal/realtime/      hub, presence, SSE handler
internal/api/           REST handlers (/api/v1)
internal/web/           htmx pages & fragments (html/template), static/ (htmx, sse ext, canvas.js, css)
internal/mcpserver/     MCP tools/resources over workspace.Service; stdio proxy client
```
HTTP routing with the stdlib `net/http` `ServeMux` (Go 1.22+ patterns); no web framework.

### D11. Docker packaging and runtime
- **Multi-stage Dockerfile:** `golang:1.27-alpine` build stage with `CGO_ENABLED=0` (possible because `modernc.org/sqlite` is pure Go), `-trimpath -ldflags="-s -w"`, version injected via `-X`; runtime stage `gcr.io/distroless/static-debian12:nonroot` (uid 65532). Expected image size ≈ 20–30 MB.
  - *Alternative:* `alpine` runtime — gives a shell for debugging but adds attack surface; `scratch` — lacks CA certs/tzdata/nonroot user. Distroless static is the middle ground.
- **No shell in image → healthcheck subcommand:** `HEALTHCHECK CMD ["/circuitwb","healthcheck"]` performs `GET http://127.0.0.1:$PORT/readyz` and exits 0/1.
- **Config:** `CIRCUITWB_ADDR` (image default `:8080`; binary default outside Docker `127.0.0.1:8080`), `CIRCUITWB_DATA_DIR` (image default `/data`; binary default outside Docker `./.data`, relative to the working directory), `CIRCUITWB_PUBLIC_URL` (optional), `CIRCUITWB_LOG_LEVEL` (`info`), `CIRCUITWB_TRUST_PROXY` (default `true` in the image: honor `X-Forwarded-*`). Parsed once in `internal/config`, validated at start.
- **.env file:** `internal/config` reads `./.env` (path overridable with `--env-file`) before reading the environment, setting only keys not already present, so precedence is flags > process env > `.env` > defaults. A small built-in parser (`KEY=VALUE`, `#` comments, optional single/double quotes, optional `export ` prefix; no variable interpolation) avoids a dependency; *alternative* `github.com/joho/godotenv` — fine but unnecessary for this subset. `.env.example` is committed with every variable and its default; `.env` is in `.gitignore` and `.dockerignore`, so it is never baked into the image. In Docker, `docker-compose.yml` uses `env_file: .env` (marked `required: false`), so the same file drives local runs and compose; the binary in the container finds no `.env` in `/` and relies on the injected environment.
- **Data:** `VOLUME /data`; SQLite in WAL mode at `/data/circuitwb.db`; the directory is created with ownership for uid 65532 in the build stage and copied so a fresh named volume is writable.
- **Local development data:** running `go run ./cmd/circuitwb serve` from the repo root stores the database at `./.data/circuitwb.db` (created on first start). `.data/` is listed in `.gitignore` and `.dockerignore`, so the dev database is never committed or copied into an image build context.
- **Shutdown:** `signal.NotifyContext` for SIGTERM/SIGINT → `http.Server.Shutdown(ctx 10s)`; the hub closes all SSE subscriber channels first (SSE connections are long-lived and would otherwise block `Shutdown`), then the per-workspace locks are drained and the DB closed. Browsers reconnect with `Last-Event-ID` after restart, so no events are lost.
- **SSE behind proxies:** response headers `Cache-Control: no-cache`, `X-Accel-Buffering: no`; heartbeat comment every 20 s; `http.Server` has no `WriteTimeout` for the events route (per-route via `http.ResponseController`).
- **Logging:** `log/slog` JSON handler to stdout; request logging middleware.
- **Compose:** `docker-compose.yml` with one `circuitwb` service, `ports: 8080:8080`, named volume `circuitwb-data:/data`, `restart: unless-stopped`, optional commented Caddy/Traefik example.
- **MCP from a container:** agents connect over HTTP to `http://localhost:8080/mcp` (the primary path). For stdio-only agents, `docker run -i --rm --network host <image> mcp-stdio --server http://localhost:8080` or `docker exec -i circuitwb /circuitwb mcp-stdio --server http://127.0.0.1:8080`.

## Risks / Trade-offs

- [canvas.js grows into a de-facto SPA] → keep it limited to geometry + applying ops; all forms and panels stay htmx fragments.
- [No auth; anyone with the link can edit, and the MCP endpoint can list all workspaces] → the binary binds to `127.0.0.1` by default; the image binds `:8080` but compose publishes it as `127.0.0.1:8080:8080` by default, with LAN/proxy exposure as an explicit opt-in; document clearly. Token auth can be added later without spec changes to the model.
- [Agent-supplied layouts may still be messy] → auto layout plus "tidy" is good-enough; humans can drag.
- [Built-in pin data errors (wrong GPIO capabilities) mislead firmware generation] → built-in definitions get a test asserting pin count and key pins against datasheet tables; data marked with source board revision.
- [Single-process hub and SQLite: two containers on one volume would corrupt state or split live updates] → document "one replica only"; take an exclusive lock file in the data dir at startup and exit with a clear error if it is held.
- [Named volume permissions with non-root uid] → pre-create `/data` owned by 65532 in the image; document `--user` when bind-mounting a host directory.
- [SSE connections per tab count against browser's 6-per-host limit on HTTP/1.1] → one stream per workspace tab only; fine for typical use.

## Migration Plan

New system; nothing to migrate. Schema created on startup with a `schema_version` table so later changes can migrate forward. Deploy with `docker compose up -d`. Upgrade = pull the new image and recreate the container on the same volume; migrations run at startup. Rollback = start the previous image tag on the same volume (migrations must stay backward-compatible within a minor version); back up by copying `/data/circuitwb.db` using SQLite's online backup (`circuitwb backup` is a possible later addition).

## Open Questions

- Exact visual style of symbols (colors, fonts) — can be tuned during implementation.
- Whether to ship more boards (STM32 Blue Pill, ESP8266) in the first catalog — additive, no design impact.
