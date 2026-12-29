# REST API

JSON over HTTP under `/api/v1`. The web UI and the MCP server use the same service, so every write made here is validated the same way, gets a new revision, and appears live in every open whiteboard.

Examples assume `U=http://localhost:8080`.

## Conventions

| | |
|---|---|
| Actor | `X-Actor-Name: firmware-bot` and `X-Actor-Kind: agent` (or `human`). Without them the change is recorded as `anonymous` / `human`. |
| Optimistic guard | `X-Base-Revision: 10` on single writes, or `"baseRevision": 10` in a batch. If any entity the write touches changed after that revision, the write is rejected with `409 revision_conflict`. |
| Components | Referenced by id (`c3f9…`) or designator (`U1`). |
| Pins | `"U1.GPIO4"` or `{"instance": "U1", "pin": "GPIO4"}`. The pin may be its id or its label, case-insensitive (`D1.anode`). |
| Write responses | `{"revision": N, "component"/"wire"/"workspace": {...}, "operation": {...}}` with server-assigned ids and designators. |
| Errors | `{"error": {"code": "...", "message": "...", ...}}`. `400 bad_request`, `404 not_found`, `409 revision_conflict` / `in_use` / `already_exists`, `403 read_only`, `422 validation_failed` / `invalid_endpoint` / `unknown_type` / `designator_conflict`. Validation errors may carry `opIndex`, `validPins` and `suggestions`. |

## Workspaces

```sh
# create (201) — the response includes "shareLink": "$U/whiteboard/<uuid>"
curl -s -X POST $U/api/v1/workspaces -H 'Content-Type: application/json' -d '{"name": "Plant watering"}'
W=$(curl -s $U/api/v1/workspaces | python3 -c 'import json,sys; print(json.load(sys.stdin)["workspaces"][0]["id"])')

curl -s $U/api/v1/workspaces                      # list
curl -s $U/api/v1/workspaces/$W                   # get: components, wires, revision
curl -s -X PATCH $U/api/v1/workspaces/$W -H 'Content-Type: application/json' -d '{"name": "Plant watering v2"}'
```

Delete a workspace with `curl -s -X DELETE $U/api/v1/workspaces/$W`. It returns 204, and the share link stops working.

## Components and wires

```sh
# place a part (omit x/y for automatic layout)
curl -s -X POST $U/api/v1/workspaces/$W/components -H 'Content-Type: application/json' \
  -H 'X-Actor-Name: firmware-bot' -H 'X-Actor-Kind: agent' \
  -d '{"type": "esp32-devkit-v1", "x": 600, "y": 120}'
curl -s -X POST $U/api/v1/workspaces/$W/components -H 'Content-Type: application/json' \
  -d '{"type": "resistor", "props": {"resistance": "220Ω"}}'

# move / rotate / change properties (only the fields you send change)
curl -s -X PATCH $U/api/v1/workspaces/$W/components/R1 -H 'Content-Type: application/json' -d '{"x": 400, "y": 140, "rotation": 90}'

# wire two pins
curl -s -X POST $U/api/v1/workspaces/$W/wires -H 'Content-Type: application/json' -d '{"a": "U1.GPIO2", "b": "R1.1", "color": "#facc15"}'

curl -s -X DELETE $U/api/v1/workspaces/$W/components/R1   # also removes its wires
```

`PATCH`/`DELETE /api/v1/workspaces/{id}/wires/{wireId}` update (`color`, `label`, `waypoints`) or remove a wire.

## Atomic batches

All operations apply as one revision, or none do. A `ref` names a part added earlier in the same batch.

```sh
curl -s -X POST $U/api/v1/workspaces/$W/operations -H 'Content-Type: application/json' -d '{
  "operations": [
    {"op": "add_component", "type": "led", "ref": "led", "props": {"color": "green"}},
    {"op": "add_component", "type": "resistor", "ref": "r"},
    {"op": "add_wire", "a": "U1.GPIO4", "b": "r.1"},
    {"op": "add_wire", "a": "r.2", "b": "led.anode"},
    {"op": "add_wire", "a": "led.cathode", "b": "U1.GND"}
  ]}'
```

The available ops are `add_component`, `update_component`, `remove_component`, `add_wire`, `update_wire`, `remove_wire`, `rename_workspace` and the [breadboard layout](#breadboard-layout) ops.

## History, netlist, wiring guide, checks

```sh
curl -s "$U/api/v1/workspaces/$W/operations?since=3"         # who changed what after revision 3
curl -s $U/api/v1/workspaces/$W/netlist                      # nets + per-microcontroller pin map
curl -s "$U/api/v1/workspaces/$W/netlist?format=text"
curl -s "$U/api/v1/workspaces/$W/wiring-guide?format=text"   # ordered build steps
curl -s $U/api/v1/workspaces/$W/checks                       # advisory electrical warnings
```

## Breadboard layout

The physical side of a circuit: boards, where each part sits, and solid-core cables with the length to cut. It refers to the schematic's parts and never changes the schematic.

```sh
curl -s $U/api/v1/workspaces/$W/breadboard                   # boards, placements, unplaced parts, cables, checks
curl -s "$U/api/v1/workspaces/$W/breadboard?format=text"
curl -s $U/api/v1/workspaces/$W/cut-list                     # rows and totals; also ?format=text
curl -s "$U/api/v1/workspaces/$W/cut-list?format=csv" -o cut-list.csv
curl -s $U/api/v1/breadboards                                # holes and strips of each board kind
# which holes a part would use, without placing it
curl -s "$U/api/v1/workspaces/$W/breadboard/preview?component=U1&at=BB1.i20"
curl -s "$U/api/v1/workspaces/$W/breadboard/preview?type=led&at=BB1.a20"   # for a part not added yet
```

Changes go through the batch endpoint above:

```sh
curl -s -X POST $U/api/v1/workspaces/$W/operations -H 'Content-Type: application/json' -d '{
  "operations": [
    {"op": "add_board", "kind": "830"},
    {"op": "place_part", "id": "R1", "at": "BB1.a5", "at2": "BB1.a10"},
    {"op": "place_part", "id": "D1", "at": "BB1.a20"},
    {"op": "auto_wire"}
  ]}'
```

| Op | Fields |
|---|---|
| `add_board` | `kind` (`830`, `400`, `170`), optional `x`, `y`, `splitRails`, `ref`. Boards are named `BB1`, `BB2`, … |
| `update_board` | `id`, `x` and `y` (everything on the board moves along), `splitRails` |
| `remove_board` | `id`. Its parts become unplaced and the cables ending on it are removed |
| `place_part` | `id` (component), `mode`: `seated` (default), `off-board` or `rail`; `rotation`. Seated: `at` is the hole of the first pin, or `x`, `y` of the footprint origin; `at2` (or `x2`, `y2`) is the second lead of a part with flexible leads. Off-board: optional `x`, `y`. Rail (`breadboard-power-rail` only): `at` is `BB1.top` or `BB1.bottom` |
| `unplace_part` | `id` |
| `add_cable` | `a`, `b`: `"BB1.a12"`, `"BB1.top+12"` or an off-board pin `"M1.+"`; optional `color`, `label`, `bends` |
| `update_cable` | `id`; `a`, `b`, `color`, `label`; `bends` (fixes the route) or `auto: true`; `measured` (mm per segment, `0` = calculated); `cut` |
| `remove_cable` | `id` |
| `auto_wire` | Adds the cables the schematic still needs. Replaces earlier auto-wired cables, keeps edited and cut ones |
| `update_cut_settings` | `tipMm`, `slackMm` (0 to 50) |

Positions are whole hole pitches of 2.54 mm: `x` grows along the column numbers, `y` from row `j` to row `a`. The cut length is the path, plus two tips, plus the slack, rounded up to a whole millimeter. A cable marked as `cut` keeps its route and length until the mark is removed. `notices` in the response tells what an operation could not complete, such as a connection without a free hole.

## Component library

```sh
curl -s "$U/api/v1/library?q=temp"                 # search (name, id, category, tags)
curl -s $U/api/v1/library/dht22                    # one definition
curl -s $U/api/v1/library/dht22/export -o dht22.json
sed 's/"id": "dht22"/"id": "dht22-copy"/' dht22.json > dht22-copy.json
curl -s -X POST $U/api/v1/library/import -H 'Content-Type: application/json' --data-binary @dht22-copy.json
curl -s -X DELETE $U/api/v1/library/dht22-copy     # 204; 409 in_use if a workspace uses it
```

You can also create a custom type with `POST /api/v1/library` or replace one with `PUT /api/v1/library/{id}`, sending the full definition. Built-in types return `403 read_only`. `POST /api/v1/library/import?overwrite=true` replaces an existing custom type.

### Definition format

```json
{
  "id": "bme280-breakout", "name": "BME280 breakout", "category": "sensor", "tags": ["temperature", "i2c"],
  "prefix": "U", "width": 80, "height": 100,
  "props": [{"key": "address", "label": "I2C address", "type": "enum", "default": "0x76", "options": ["0x76", "0x77"]}],
  "pins": [
    {"id": "VIN", "label": "VIN", "side": "l", "offset": 20, "role": "power-in", "required": true},
    {"id": "GND", "label": "GND", "side": "l", "offset": 40, "role": "ground", "required": true},
    {"id": "SCL", "label": "SCL", "side": "l", "offset": 60, "role": "digital-in", "caps": ["i2c-scl"], "voltage": 3.3, "tolerant5v": true},
    {"id": "SDA", "label": "SDA", "side": "l", "offset": 80, "role": "digital-io", "caps": ["i2c-sda"], "voltage": 3.3, "tolerant5v": true}
  ],
  "footprint": {
    "body": {"x": -3, "y": -1.25, "width": 13.6, "height": 2.5},
    "pins": [{"pin": "VIN", "x": 0, "y": 0}, {"pin": "GND", "x": 1, "y": 0}, {"pin": "SCL", "x": 2, "y": 0}, {"pin": "SDA", "x": 3, "y": 0}]
  }
}
```

- **`side`**: `l`, `r`, `t` or `b`.
- **`offset`**: the distance along that side, strictly inside the symbol.
- **Roles**: `power-in`, `power-out`, `ground`, `digital-io`, `digital-in`, `digital-out`, `analog-in`, `analog-out`, `passive`, `control`, `nc`.
- **Capabilities**: `pwm`, `adc`, `dac`, `touch`, `i2c-sda`, `i2c-scl`, `spi-mosi`, `spi-miso`, `spi-sck`, `spi-cs`, `uart-tx`, `uart-rx`, `input-only`, `strapping`, `interrupt`, `anode`, `cathode`, `signal`.
- **`internalNet`**: pins with the same value are connected inside the part, for example several GND pins.
- **`footprint`** (optional): the part's real size, used by the breadboard view. Without it the part can only be placed beside a board, not to scale.
  - **`body`**: the outline in millimeters, relative to the origin hole. Holes under it cannot be used.
  - **`pins`**: every pin's position in whole hole pitches of 2.54 mm. `x` runs along the numbered columns, `y` across them from row `j` towards row `a`.
  - **`leads`**: `{"min": 3, "max": 20}` instead of `pins`, for two-pin parts with flexible leads. It is the allowed distance between leads, in pitches.
  - **`offBoard`**: `true` for parts that do not plug into a breadboard.

  The component form keeps a footprint but does not edit it; change it by importing JSON.

## Live updates (browsers)

`GET /whiteboard/{uuid}/events` is a server-sent event stream. Each `op` event has `id: <revision>`. Reconnecting with `Last-Event-ID` (EventSource does this automatically) or `?since=N` replays everything missed. Other events are `revision`, `presence`, `cursor`, `resync` and `deleted`. Agents don't use this stream; they read through MCP or the REST API.
