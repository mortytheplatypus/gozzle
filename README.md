# gozzle

[![CI](https://github.com/mortytheplatypus/gozzle/actions/workflows/ci.yml/badge.svg)](https://github.com/mortytheplatypus/gozzle/actions/workflows/ci.yml)

Lists the containers on a Docker host and streams their logs over SSE, with a web page to browse them. Gozzle stores nothing: it
reads from the Docker Engine API on `/var/run/docker.sock`.

## How it's built

```
client ── HTTP/SSE ──▶ gozzle ── HTTP over unix socket ──▶ dockerd
```

| Package | Role |
|---|---|
| `cmd/gozzle` | Entry point, graceful shutdown |
| `internal/config` | Settings from the environment and `.env` |
| `internal/server` | Routes, the web page (`index.html`); shutdown ends open streams |
| `internal/docker` | Socket client, log stream parser, HTTP handlers |
| `test` | Playwright tests and the fake Docker they run against |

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

With Docker, from a clone of this repo:

```bash
docker compose up --build --detach
```

`docker-compose.yml` publishes the port on `127.0.0.1` only. Gozzle has no login: anyone who can reach the port can read every
container's logs. Adding `:ro` to the socket mount does not limit what a program can ask Docker to do.

The container runs as root because the group that owns the socket differs per host. On Linux you can use an unprivileged
user in that group instead: add `user: "65534:GID"` to the service, with the number from
`stat -c %g /var/run/docker.sock`.

Without Docker Compose, it needs Go 1.24 and access to the Docker socket (root or the `docker` group):

```bash
cp .env.example .env
go build -o gozzle ./cmd/gozzle
sudo ./gozzle
```

Open <http://127.0.0.1:9090>, pick a container, and set `Tail` / `Since` to filter. Tick the
boxes of several containers (up to 20) to see their logs together, in time order. `Search` filters the
lines already on the page by their message, ignoring case; it does not look further back in Docker's logs. `Download` saves every
loaded line as a text file, including those the search hides. The selection and
filters are kept in the page URL. The container list refreshes every 5 seconds while the page is visible.
A dropped stream reconnects by itself, and logs pick up again when a stopped container restarts.

## Test

Go unit tests sit next to the code (`*_test.go`). UI tests are in `test/`:

```
test/
├── playwright.config.ts   # starts the fake Docker and gozzle on 127.0.0.1:9191
└── e2e/
    ├── ui.spec.ts         # Playwright tests
    └── fakedocker/        # fake Docker Engine API on a unix socket
```

Both use a fake Docker; no Docker daemon is needed. One-time setup for the UI tests, which need Node 20 or later:

```bash
npm install
npx playwright install --only-shell chromium
```

| Command | Runs |
|---|---|
| `npm test` | Everything below, Go first |
| `npm run test:go` | `gofmt` check, `go vet`, `go test -race ./...` |
| `npm run test:e2e` | Playwright tests, headless |
| `go test -race ./internal/docker/` | One Go package |
| `npm run test:e2e -- -g "tail and since"` | Playwright tests whose name matches |
| `npm run test:e2e -- --ui` | Playwright's window: pick tests, watch each step |

## Release

Push a version tag. GitHub Actions runs the tests, pushes the amd64 and arm64 image to `ghcr.io/mortytheplatypus/gozzle`
and creates a GitHub release with generated notes. A tag with a hyphen, such as `v1.2.0-rc.1`, is a pre-release and does
not move the `latest` image.

```bash
git tag v0.1.0
git push origin v0.1.0
```

## Configuration

Settings come from the environment or `.env` (see `.env.example`). An invalid number is logged as a warning and the
default is used.

| Env | Default | What it does |
|---|---|---|
| `GOZZLE_LISTEN` | `127.0.0.1:9090` | Listen address |
| `GOZZLE_ALLOWED_HOSTS` | (none) | Comma-separated names, without ports, that gozzle may be opened by, such as `logs.example.com`. IP addresses and `localhost` always work |
| `GOZZLE_GRACEFUL_SHUTDOWN_TIMEOUT_SECONDS` | `15` | How long shutdown waits for requests |
| `GOZZLE_DOCKER_SOCKET` | `/var/run/docker.sock` | Docker Engine socket |
| `GOZZLE_LOG_TAIL_DEFAULT` | `100` | History lines when `tail` is not given |
| `GOZZLE_LOG_TAIL_MAX` | `5000` | Largest `tail`: the API lowers larger values, the page refuses them and keeps at most this many lines |

## API

| Method | Path | Who may call it | What it does |
|---|---|---|---|
| `GET` | `/` | Anyone | Web page |
| `GET` | `/api/health` | Anyone | `{"status":"ok"}` |
| `GET` | `/api/containers` | Anyone | All containers, running or stopped |
| `GET` | `/api/containers/{id}/logs/stream` | Anyone | Last `tail` lines, then new ones, as SSE |
| `GET` | `/api/logs/stream?container=a&container=b` | Anyone | The same for 1 to 20 containers, merged into one stream |

`{id}` and `container` are a container ID or name. Stream query: `tail` (lines per container, default 100), `since`
(Unix seconds).

| Status | When |
|---|---|
| `400` | Bad `{id}`, `container`, `tail` or `since` |
| `403` | Opened by a name that is not in `GOZZLE_ALLOWED_HOSTS`. This stops other websites from reading logs through your browser (DNS rebinding) |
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

The merged stream sends lines as they arrive, so sort by `time` if order across containers matters. Each line also has a
`container` field, and these events are added:

| Event | Data | When |
|---|---|---|
| `stopped` | `{"container":"web"}` | That container's log ended |
| `warning` | `{"container":"web","message":"Container not found"}` | That container failed; the others go on |
| `end` | `{}` | Every container is finished |

Its status is `200` even if a container is missing or Docker is unreachable: those come as `warning` events. A comment
line is sent every 30 seconds so proxies keep quiet streams open.

## License

[MIT](LICENSE)
