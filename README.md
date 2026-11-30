# Valence

Valence is ACM-VIT's in-house competitive programming platform. It runs contests and practice with sandboxed judging, a browser-based editor, live leaderboards and optional proctoring. Nearly every feature is configurable at the global, contest, problem and language level.

## Getting started

Install [Docker with Compose v2](https://docs.docker.com/compose/install/) and Make. Then run:

```bash
git clone https://github.com/ACM-VIT/valence.git
cd valence
make dev
```

Compose starts PostgreSQL, applies the Goose migrations, and starts the API, judge worker, and web app. Open [the web app](http://localhost:5173) and select **Check API connection**. The browser calls the Go API through Vite, and the API reads PostgreSQL. A fresh database can return zero visible problems.

| Service | Address |
|---|---|
| Web | `http://localhost:5173` |
| API readiness | `http://localhost:8080/readyz` |
| Worker readiness | `http://localhost:8081/readyz` |
| PostgreSQL | `localhost:5432` |

Use `make logs` to follow the logs, `make seed-dev` to import the example packages, and `make down` to stop the stack. Imported problem packages start private. The stack keeps its database and blobs in named volumes.

If you already run PostgreSQL on port 5432, start Compose with `VALENCE_POSTGRES_PORT=15432 make dev`. Use the same port in your local `DATABASE_URL` when running Go tests or other host tools against that database.

### Run the checks locally

For native Go and web tooling, install [Go](https://go.dev/dl/) 1.26.8 or newer, [Node.js](https://nodejs.org/) 24, and [pnpm](https://pnpm.io/installation) 10.33.0. The [dev container](.devcontainer/devcontainer.json) also provides the tools for Codespaces and VS Code.

With the development stack running, copy `.env.example` to `.env` if you need local configuration. The template points local tools at the development database.

```bash
pnpm install --frozen-lockfile
make tools
make gen
make fmt-check lint test validate
pnpm --filter web typecheck
pnpm --filter web build
```

Put Go's tool bin directory on your PATH for `make tools`, `make gen`, and `make lint`. Set `DATABASE_URL` to include the PostgreSQL integration tests. Use `make migrate` and `make seed` for a database you manage outside Compose.

See [Contributing](CONTRIBUTING.md) for pull requests, [Security](SECURITY.md) for private reports, and [Repository setup](docs/maintainers.md) for branch rules and the contributor batch.

## Planned stack

| Area | Choice |
|---|---|
| Frontend | React + Vite SPA, TanStack Router and Query, Monaco editor |
| Backend | Go services in one monorepo: ConnectRPC, sqlc + pgx, OpenTelemetry |
| Judging | Warm pool of Go judge workers sandboxing each run with isolate (cgroups v2); Judge0 as a switchable fallback |
| Data | PostgreSQL (source of truth), Valkey (cache, leaderboards, rate limits), ClickHouse (telemetry), NATS JetStream (queues, events, live flags), Cloudflare R2 (objects) |
| Edge | Cloudflare CDN, Tunnel, WAF, Turnstile, Access, Workers and Durable Objects |
| Hosting | k3s on Hetzner Cloud, deployed with Helm and GitOps |

## Planned features

- Contests with ICPC, IOI, LeetCode-style and custom scoring, freezes, virtual participation, clarifications and rejudges
- Judging with custom checkers, test groups and a per-contest choice of judge provider
- Editor with three autocomplete levels: off, in-browser, or full server-side language servers
- Code autosave with conflict handling and snapshot history
- Realtime verdicts, announcements and leaderboards
- Contest telemetry (copy, paste, focus, keystroke stats) and a proctor console
- Screen sharing with periodic snapshots and on-demand live view
- Copy traps on problem statements (decoys, LLM canaries, watermarks)
- Layered, versioned configuration with hot reload
