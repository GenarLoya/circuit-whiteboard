# Connecting an AI agent (MCP)

The server exposes a Model Context Protocol server over **Streamable HTTP** at `http://<host>:8080/mcp`, on the same port as the whiteboard. Agents edit through the same service as the web UI. Their changes are validated, revisioned and appear live in the browser, labeled with the agent's name (its MCP `clientInfo.name`).

Agents get no push notifications. To see what the human changed, they call `get_changes` with the last revision they saw, or call `open_workspace` again.

## Claude Code

```sh
claude mcp add --transport http circuitwb http://localhost:8080/mcp
claude mcp list        # circuitwb should show as connected
```

### Agents that only speak stdio

The same binary runs a stdio MCP server. It forwards every call to a running server, so results are identical and edits are attributed to the calling agent.

```sh
# local binary
claude mcp add circuitwb -- circuitwb mcp-stdio --server http://localhost:8080
# server running in Docker (container name "circuitwb")
claude mcp add circuitwb -- docker exec -i circuitwb /circuitwb mcp-stdio --server http://127.0.0.1:8080
```

Generic MCP client configuration (JSON):

```json
{ "mcpServers": { "circuitwb": { "type": "http", "url": "http://localhost:8080/mcp" } } }
```

## Tools

| Tool | What it does |
|---|---|
| `list_workspaces`, `create_workspace`, `open_workspace` | Find, create or read a workspace. Every workspace tool accepts an id **or the share link** `http://host/whiteboard/<uuid>`. |
| `get_changes` | Operations after a revision (who changed what). |
| `search_components`, `get_component` | Browse the library; a definition lists every pin with role, capabilities (`pwm`, `adc`, `i2c-sda`, …) and voltage. |
| `create_component_type` | Add a part that isn't in the catalog. |
| `add_component`, `update_component`, `remove_component` | Edit parts. Omit `x`/`y` to have the server lay them out. |
| `connect`, `disconnect` | Wire or unwire `U1.GPIO4` ↔ `R1.1`. Pin labels work too (`D1.anode`). |
| `apply_operations` | An atomic batch: one revision, all or nothing, with `ref` names to wire parts added in the same batch. |
| `get_netlist` | Nets, plus for each microcontroller every connected pin and what it reaches, including through series resistors. |
| `get_wiring_guide` | Breadboard steps: ground, then power, then signals. |
| `check_circuit` | Unconnected required pins, shorts, 5 V driving 3.3 V pins, two supplies on one net. |
| `get_breadboard` | The physical layout: boards, the hole of every placed pin, unplaced parts, cables, crossings, and checks against the schematic. |
| `get_cut_list` | Every solid-core cable with its number, color, ends and length to cut in millimeters, plus totals. |

`apply_operations` also takes the breadboard operations: `add_board`, `update_board`, `remove_board`, `place_part`, `unplace_part`, `add_cable`, `update_cable`, `remove_cable`, `auto_wire` and `update_cut_settings`. Their fields are listed in the [REST docs](api.md#breadboard-layout); in MCP they are written `split_rails`, `tip_mm` and `slack_mm`.

Resources: `circuit://workspace/{id}` (JSON content) and `circuit://library`.

## Example prompts

**Workflow 1: you draw, the agent writes firmware.** Draw the circuit in the browser, click **Share with agent**, and paste the result into your agent:

> Open the circuit whiteboard http://localhost:8080/whiteboard/3f2b…, read the netlist and write an ESP32 Arduino sketch that reads the DHT22 every 2 s and blinks the LED when humidity is above 60 %.

**Workflow 2: the agent models, you wire.**

> Create a circuit whiteboard called "Soil monitor" with an ESP32, a potentiometer as the soil-moisture stand-in on an ADC pin, an SSD1306 OLED on I2C and a status LED with a resistor. Then give me the share link, the wiring guide and the check results.

**Workflow 3: from schematic to cut cables.**

> Lay out the circuit http://localhost:8080/whiteboard/3f2b… on one 830-point breadboard, wire it automatically and give me the cut list.

Open the share link while the agent works and you'll see the parts appear.
