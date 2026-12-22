# gozzle

A small Go service for reading container logs. It is moving from push-based ingest (apps POSTing
log lines to gozzle) to reading logs straight from the Docker Engine over `/var/run/docker.sock`,
the way Dozzle does.

Module: `github.com/mortytheplatypus/gozzle`

## Status

The old ingest pipeline (register, append, WAL files, rotation, retention) is removed. The Docker
log source (container list + SSE log stream) is in progress. Only `/api/health` is served for now.

There is no auth. Keep `GOZZLE_LISTEN` on `127.0.0.1` unless something else guards the port.

## Run

```bash
cp .env.example .env
go run ./cmd/gozzle
```

## Config

Every setting is in `.env.example`, with its default.

| Env | Default | Notes |
|-----|---------|--------|
| `GOZZLE_LISTEN` | `127.0.0.1:9090` | Listen address |
| `GOZZLE_GRACEFUL_SHUTDOWN_TIMEOUT_SECONDS` | `15` | Wait for in-flight requests on shutdown |

## API

| Method | Path | Who may call it | What it does |
|--------|------|-----------------|--------------|
| `GET` | `/api/health` | Anyone | Returns `{"status":"ok"}` |

## Layout

```
cmd/gozzle/            # main
internal/config/       # env
internal/server/       # mux + wiring
```
