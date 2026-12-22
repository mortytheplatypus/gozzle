# gozzle

Lists the containers on a Docker host and streams their logs over SSE. Gozzle stores nothing: it
reads from the Docker Engine API on `/var/run/docker.sock`.

## How it's built

```
client ── HTTP/SSE ──▶ gozzle ── HTTP over unix socket ──▶ dockerd
```

| Package | Role |
|---|---|
| `cmd/gozzle` | Entry point, graceful shutdown |
| `internal/config` | Settings from the environment and `.env` |
| `internal/server` | Routes; shutdown ends open streams |
| `internal/docker` | Socket client, log stream parser, HTTP handlers |

| Gozzle | Docker Engine API |
|---|---|
| `GET /api/containers` | `GET /containers/json?all=1` |
| `GET /api/containers/{id}/logs/stream` | `GET /containers/{id}/json` (TTY or not), then `GET /containers/{id}/logs?follow=1&stdout=1&stderr=1&timestamps=1&tail=N[&since=T]` |

- Each stream opens one Docker log request and closes it when the client leaves.
- Only `GET` is sent to Docker, and `{id}` is validated before it goes into a socket path.
- Paths carry no API version, so the daemon's own version is used.
- `net/http` only; no Docker SDK.

## Limits

- Logs last only as long as the container's log driver keeps them (`--log-opt max-size`, `max-file`).
  A removed container's logs are gone.
- `GET /api/containers` is not paged: Docker does not page it, and one host bounds its size.

## Run

Needs Go 1.24 and access to the Docker socket (root or the `docker` group).

```bash
cp .env.example .env
go build -o gozzle ./cmd/gozzle
sudo ./gozzle
```

## Test

```bash
gofmt -l . && go vet ./... && go test -race ./...
```

Tests use a fake Docker on a unix socket; no Docker daemon is needed.

## Configuration

Settings come from the environment or `.env` (see `.env.example`).

| Env | Default | What it does |
|---|---|---|
| `GOZZLE_LISTEN` | `127.0.0.1:9090` | Listen address |
| `GOZZLE_GRACEFUL_SHUTDOWN_TIMEOUT_SECONDS` | `15` | How long shutdown waits for requests |
| `GOZZLE_DOCKER_SOCKET` | `/var/run/docker.sock` | Docker Engine socket |
| `GOZZLE_LOG_TAIL_DEFAULT` | `100` | History lines when `tail` is not given |
| `GOZZLE_LOG_TAIL_MAX` | `5000` | Larger `tail` values are lowered to this |

## API

| Method | Path | Who may call it | What it does |
|---|---|---|---|
| `GET` | `/api/health` | Anyone | `{"status":"ok"}` |
| `GET` | `/api/containers` | Anyone | All containers, running or stopped |
| `GET` | `/api/containers/{id}/logs/stream` | Anyone | Last `tail` lines, then new ones, as SSE |

`{id}` is a container ID or name. Stream query: `tail` (lines, default 100), `since` (Unix seconds).

| Status | When |
|---|---|
| `400` | Bad `{id}`, `tail` or `since` |
| `404` | No such container |
| `502` | Docker unreachable or returned an error |

```bash
$ curl -s 127.0.0.1:9090/api/containers
[{"id":"b6897581ea8b...","names":["/web"],"image":"nginx","state":"running","status":"Up 2 minutes","created":1766377920}]

$ curl -N '127.0.0.1:9090/api/containers/web/logs/stream?tail=2'
data: {"stream":"stdout","time":"2026-12-22T04:30:01.123456789Z","message":"GET / 200"}

data: {"stream":"stderr","time":"2026-12-22T04:30:02.456789012Z","message":"upstream timed out"}

event: end
data: {}
```

`stream` is `stdout` or `stderr`; containers started with `-t` merge both into `stdout`. The `end`
event comes when the container stops.
