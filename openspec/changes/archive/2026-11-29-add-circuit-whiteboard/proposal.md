# Proposal

## Why

Wiring a microcontroller project (ESP32, Arduino, Raspberry Pi Pico, …) with an AI agent today means describing the circuit in prose, which is error-prone in both directions: the agent guesses pin assignments when writing firmware, and the human has to translate the agent's text back into physical wires. A shared, structured circuit whiteboard that both the human and the agent can read and edit in real time gives them one source of truth: a wiring diagram that is both a picture for the human and a machine-readable netlist for the agent.

## What Changes

- New Go service (single binary) that hosts circuit **workspaces**: a blueprint canvas holding placed component instances and the wires between their pins.
- Browser whiteboard built with server-rendered HTML + htmx, with a small JavaScript canvas module for drag, drop and wiring on an SVG blueprint.
- **Component library** with prebuilt components shipped in the binary (ESP32 DevKit, Arduino Uno/Nano, Raspberry Pi Pico, resistor, LED, button, potentiometer, capacitor, DHT22, HC-SR04, SSD1306 OLED, servo, relay module, breadboard power rails, battery/USB power), plus user-defined custom components created from the UI, REST or MCP.
- **Real-time collaboration**: every change is applied on the server as an operation with a revision number and broadcast to all viewers over Server-Sent Events, so a human and one or more agents see each other's edits live, with attribution ("edited by agent").
- **REST API** (JSON) for workspaces, components, wires and the library.
- **MCP server** (Streamable HTTP at `/mcp`) so an agent can open a workspace from its share link, read the circuit and its netlist, place and wire components, and produce human-readable wiring instructions.
- **Netlist and wiring guide** derivation: connected pins are grouped into nets so an agent can know exactly which MCU GPIO drives which device (workflow 1: human draws → agent writes firmware), and so a human gets step-by-step wiring steps (workflow 2: agent models → human builds).
- Basic electrical checks (warnings only): unconnected required pins, power shorted to ground, 5 V net touching a 3.3 V-only pin.
- Persistence in an embedded SQLite database.
- **Docker deployment**: multi-stage Dockerfile producing a small non-root image, environment-variable configuration (also loadable from a `.env` file, with a committed `.env.example`), a `/data` volume, health checks, graceful shutdown and a `docker-compose.yml` for one-command startup.

Out of scope for this change: circuit simulation, PCB layout, auto-routing of wire paths, firmware compilation or flashing, user accounts and permissions.

## Capabilities

### New Capabilities
- `circuit-workspace`: Workspaces, component instances, wires, pin connections, nets, share links, persistence and the revisioned operation log that all edits go through.
- `component-library`: Definitions of component types (pins, pin roles, symbol geometry, properties), the prebuilt catalog, and creation/editing of custom components.
- `realtime-collaboration`: Live propagation of operations to every connected client over SSE, presence (who is viewing/editing, human or agent), and conflict behavior for concurrent edits.
- `whiteboard-editor`: The browser UI: blueprint canvas, palette, placing/moving/rotating/deleting components, drawing wires, property panel, share link.
- `circuit-api`: The REST/JSON HTTP API over workspaces, components, wires, the library, netlists and wiring guides.
- `service-deployment`: Container packaging and runtime behavior: environment configuration, data volume, public base URL behind proxies, health checks, graceful shutdown and logging.
- `agent-mcp-server`: MCP tools and resources that let an AI agent connect to a workspace by link, read and modify the circuit, and get netlist, electrical-check and wiring-guide output.

### Modified Capabilities
<!-- None: this is the first change in the project. -->

## Impact

- New Go module at the repository root (Go 1.27, matching the installed toolchain).
- New dependencies: `github.com/modelcontextprotocol/go-sdk` (MCP), `modernc.org/sqlite` (CGO-free SQLite), htmx and its SSE extension (vendored static files, no Node build step).
- New deployment files: `Dockerfile`, `.dockerignore`, `docker-compose.yml`.
- Exposes an HTTP server (port `8080` in the container) with `/` (home), `/whiteboard/{uuid}` (whiteboard editor and share link), `/api/...` (REST), `/whiteboard/{uuid}/events` (SSE) and `/mcp` (MCP). No authentication in v1; workspaces are protected only by unguessable IDs, so the container is intended for a single user's machine or a trusted LAN, or behind a reverse proxy that adds authentication.
