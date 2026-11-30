# Deploying with Docker

## Quick start

```sh
cp .env.example .env        # optional; edit values
docker compose up -d --build
docker compose ps           # STATUS shows "healthy" once /readyz answers
open http://localhost:8080  # or xdg-open
```

Without Compose:

```sh
docker build -t circuitwb .
docker run -d --name circuitwb -p 127.0.0.1:8080:8080 -v circuitwb-data:/data circuitwb
```

The image is a single static binary on `distroless/static:nonroot`. It runs as uid 65532 and has no shell. Its `HEALTHCHECK` runs `/circuitwb healthcheck`, which requests `/readyz`.

## Configuration

Settings come from command-line flags first, then the process environment, then `.env`, then defaults. `.env.example` lists every variable. `.env` is git-ignored and never copied into the image. Compose loads it with `env_file` (optional).

| Variable | Image default | Local default | Meaning |
|---|---|---|---|
| `CIRCUITWB_ADDR` | `:8080` | `127.0.0.1:8080` | Listen address |
| `CIRCUITWB_DATA_DIR` | `/data` | `./.data` | SQLite database directory |
| `CIRCUITWB_PUBLIC_URL` | — | — | Base URL used in share links and the MCP URL, e.g. `https://circuits.example.com` |
| `CIRCUITWB_LOG_LEVEL` | `info` | `info` | `debug`, `info`, `warn` or `error` |
| `CIRCUITWB_TRUST_PROXY` | `true` | `false` | Use `X-Forwarded-Host`/`-Proto` to build share links when no public URL is set |
| `CIRCUITWB_HOST_PORT` | — | — | Compose only: host port to publish (default 8080) |

An invalid value stops the container at startup with a message that names the variable, for example `CIRCUITWB_PUBLIC_URL: invalid URL "not a url"`.

Logs are JSON lines on stdout (`docker compose logs -f`).

## Data, backups, upgrades

- **Data:** everything lives in the `/data` volume: workspaces, full change history and custom components. It survives restarts and container re-creation.
- **Host directory instead of a named volume:** if you bind-mount a host directory, make it writable by uid 65532 (`sudo chown 65532 ./data`) or run with `--user $(id -u)`.
- **Backup** while the server is running. `--volumes-from circuitwb` uses whichever volume the `circuitwb` container has mounted. With Compose that is `circuit-whitheboard_circuitwb-data` (Compose prefixes the project name), not `circuitwb-data`:
  ```sh
  docker run --rm --volumes-from circuitwb -v "$PWD":/backup alpine \
    sh -c 'apk add -q sqlite && sqlite3 /data/circuitwb.db ".backup /backup/circuitwb-$(date +%F).db"'
  ```
- **Upgrade:** take a backup (above), then `git pull && docker compose up -d --build`. Schema migrations run at startup, before `/readyz` reports ready. If a migration fails, the container exits and logs the failing version, and the database stays at the last version that succeeded.
- **Rollback:** start the previous image tag on the same volume. An image older than the database it finds refuses to start ("database schema version N is newer than this binary supports"). In that case, restore the backup taken before the upgrade, with the container stopped but not removed:
  ```sh
  docker stop circuitwb
  docker run --rm --volumes-from circuitwb -v "$PWD":/backup alpine \
    sh -c 'rm -f /data/circuitwb.db-wal /data/circuitwb.db-shm && cp /backup/circuitwb-YYYY-MM-DD.db /data/circuitwb.db && chown 65532:65532 /data/circuitwb.db'
  ```
  Then start the previous image tag on the same volume.
- **Upgrading from a release before goose migrations:** the first start converts the database's version tracking to goose's `goose_db_version` table and logs `adopted legacy database schema`. Releases before that change can't use the converted database: they exit at startup ("table workspaces already exists") without losing data, and a later release starts normally on it again. To go back to one of them, restore the backup taken before the upgrade.
- **One replica only:** live updates and SQLite are per process. A second container on the same volume refuses to start ("data directory is in use").

## Shutdown

`docker stop` sends SIGTERM. The server stops accepting connections, closes live streams, finishes in-flight writes, closes the database and exits with status 0 within 10 seconds. Open browsers reconnect when it comes back and replay any revisions they missed.

## Behind a reverse proxy

There is no login in this version, so keep the port on localhost, use a trusted LAN, or put a proxy with authentication in front. Set `CIRCUITWB_PUBLIC_URL` so share links use the public address. The event stream sends a heartbeat every 20 s and disables proxy buffering (`X-Accel-Buffering: no`). For nginx, also set `proxy_buffering off; proxy_read_timeout 1h;`. A commented Caddy example is in `docker-compose.yml`.

## Connecting agents to the container

- **HTTP (preferred):** `claude mcp add --transport http circuitwb http://localhost:8080/mcp`
- **stdio:** `claude mcp add circuitwb -- docker exec -i circuitwb /circuitwb mcp-stdio --server http://127.0.0.1:8080`
