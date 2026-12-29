# Circuit Whiteboard

A shared, real-time whiteboard for microcontroller circuits that **you and your AI agent edit together**, drawn in a hand-sketched style.

- **You draw, the agent codes.** Place an ESP32, sensors and LEDs in the browser, wire them, then hand the whiteboard link to your agent. Over MCP it reads the netlist (exactly which GPIO goes to which part) and writes firmware with the right pins.
- **The agent models, you wire.** Ask your agent to design a circuit. It appears live in your browser, laid out readably, with a step-by-step wiring guide and electrical checks (shorts, 5 V into 3.3 V pins, missing connections).

The project is one Go binary built with Go, htmx, a REST API, Server-Sent Events and the Model Context Protocol, using SQLite for storage. A Docker setup is included for later deployment.

## Quick start

From source (Go 1.27+):

```sh
go run ./cmd/circuitwb serve
```

Then open <http://localhost:8080>. Data goes to `./.data/` (git-ignored).

A Dockerfile and `docker-compose.yml` are included for later deployment but are not tested yet; see [docs/deploy.md](docs/deploy.md).

Configuration can come from flags, environment variables or a `.env` file; see `.env.example`. Run `go run ./cmd/circuitwb help` for the flags.

## Connect your agent

```sh
claude mcp add --transport http circuitwb http://localhost:8080/mcp
```

In a workspace, click **Share with agent** to copy the link, the MCP URL and example prompts. See [docs/mcp.md](docs/mcp.md) for the tools, the stdio mode and more prompts.

## Using the whiteboard

| | |
|---|---|
| Place a part | Drag it from the palette, or click it to drop it in the middle of the view |
| Move | Drag the part; it snaps to a 20-unit grid |
| Wire | Drag from one pin to another. Or click a pin, click empty space to add bends, and click the target pin |
| Edit | Select a part or wire and use the **Properties** tab (designator, values, color, label) |
| Keys | <kbd>R</kbd> rotate · <kbd>Del</kbd> delete · <kbd>Ctrl</kbd>+<kbd>D</kbd> duplicate · <kbd>Esc</kbd> cancel |
| Panels | **Netlist** (microcontroller pin map), **Wiring** (build steps), **Warnings** (electrical checks) |
| Hover a pin | See its role, capabilities (PWM, ADC, I²C…) and net |
| Theme | **System / Light / Dark** in the top bar. It follows your operating system until you pick one, and is remembered in that browser |

Parts and wires are drawn with hand-sketched strokes that stay the same between reloads, while pins and wire ends stay exact. Colors are adjusted on screen so every wire stays visible on light and dark paper (a black wire shows light gray in the dark theme); the stored colors never change. The handwritten font (Patrick Hand, SIL Open Font License) and the sketch library (rough.js, MIT) are bundled, so the app works offline.

Edits from anyone, human or agent, appear for everyone at once. Changes made by others flash on the canvas and show who made them, and the top bar lists who is connected.

## Building on a breadboard with solid-core cables

The **Breadboard** view shows the same circuit to scale on real breadboards, routes flat cables with as few crossings as it can, and tells you how long to cut each one. It is an alternative to Dupont jumpers when you want a tidy build.

**What you need:** solid-core wire of about 22 to 24 AWG (0.5 to 0.65 mm). The strands inside a solid Ethernet installation cable work well. Ethernet *patch* cords are usually stranded and do not plug in reliably.

1. Draw the circuit in the **Schematic** view, then switch to **Breadboard**.
2. Add your boards: 830, 400 or 170 points. If the rails of your board are interrupted in the middle, select the board and say so. Check with a multimeter when in doubt.
3. Drag each part from the list into the holes. You can also drag new parts from the catalog below it: they are added to the schematic too. <kbd>R</kbd> rotates. Green rings are good holes, red ones cannot be used, and orange marks pins that would have no free hole left for a cable because the part covers it. Drag the leads of a resistor or LED one by one.
4. Drag parts that do not plug in, such as motors, beside the board, or click them in the list. Drag a **power rail** part onto the pair of rails it stands for.
5. Press **Auto-wire**, or drag from one free hole to another to add a cable yourself. Auto-wire keeps the cables you edited or cut. **Checks** lists what is still missing or shorted.
6. Select a cable to see its segments. Drag the squares and dots to shape it. If a real distance is different, for example to a sensor in another box, type what you measured: the cut length follows.
7. Open **Cut list**, cut the cables by number and tick them off. A ticked cable keeps its route and length while you change the rest. **Download CSV** saves the list.

| | |
|---|---|
| Cut length | The path (2.54 mm per hole) + two stripped tips + slack, rounded up to a whole millimeter |
| Stripped tip | 7 mm by default. Too short makes a loose contact, too long can touch the next hole |
| Slack | 3 mm by default, for the bends. Raise it if your first cables come out tight |
| *Estimated* | One end is at a part without a footprint, which is not to scale. Measure that segment |

Boards differ between brands, mostly in the distance from the rails to the main rows, and two separate boards are rarely a whole number of holes apart. **Cut one cable that reaches the rails and one that joins two boards, try them, and adjust before cutting the rest.** ESP32 modules differ too: on the 38-pin DevKitC the pin rows are 10 holes apart, on the Keyestudio core board 9. Pick the one that matches yours.

## Components

The built-in parts are ESP32 DevKit V1, ESP32 DevKitC V4, Keyestudio ESP32 Core Board, Arduino Uno and Nano, Raspberry Pi Pico, resistor, capacitor, LED, push button, potentiometer, DHT22, HC-SR04, SSD1306 OLED, SG90 servo, 5 V relay module, breadboard power rail, USB 5 V supply and battery holder. Their pin data (roles, capabilities, voltage levels) is in `internal/library/builtin/*.json`.

You can add your own parts in four ways:

- **In the browser:** go to **Component library → New component type**. The form has a pin table and a live preview, and you can start from a built-in part with "Copy as custom".
- **By import:** import a JSON definition, or export one to share it between servers.
- **Over the REST API:** `POST /api/v1/library` (see [docs/api.md](docs/api.md)).
- **From an agent:** the agent can call `create_component_type`.

## Docs

- [docs/api.md](docs/api.md): REST API with curl examples
- [docs/mcp.md](docs/mcp.md): MCP tools and agent setup
- [docs/deploy.md](docs/deploy.md): Docker (untested), configuration, backups, reverse proxy

## Development

```sh
go test ./...
go run ./cmd/circuitwb serve --log-level debug
```

Layout:

- `cmd/circuitwb`: the entrypoint
- `internal/workspace`: the single write path, with revisions and validation
- `internal/circuit`: netlist, checks, wiring guide and layout
- `internal/realtime`: SSE and presence
- `internal/api`: the REST API
- `internal/breadboard`: breadboard geometry, seating rules, cable routing and cut list
- `internal/web`: htmx pages, `static/canvas.js` (schematic) and `static/breadboard.js`
- `internal/mcpserver`: the MCP server
- `internal/library`: the component catalog
- `internal/db`: SQLite, the data-directory lock and schema migrations

### Adding a migration

Schema changes are [goose](https://github.com/pressly/goose) SQL files in `internal/db/migrations/`, embedded in the binary and applied automatically on startup, each in its own transaction.

1. Create the next numbered file, `internal/db/migrations/00003_add_wire_notes.sql`: five digits, one more than the newest file. (If you have the `goose` CLI installed, `goose -dir internal/db/migrations create -s add_wire_notes sql` does the same.)
2. Write the change under `-- +goose Up` and how to undo it under `-- +goose Down`:
   ```sql
   -- +goose Up
   ALTER TABLE wires ADD COLUMN notes TEXT NOT NULL DEFAULT '';

   -- +goose Down
   ALTER TABLE wires DROP COLUMN notes;
   ```
3. Run `go test ./...` and start the server: the logs show the migration being applied.

Never edit or renumber a migration that has shipped. Databases already deployed have recorded it as applied and won't run it again, so a fix goes in a new file.

The design and specs are in `openspec/`.

There is no authentication. Run the server on localhost, on a trusted LAN, or behind a proxy that adds a login.
