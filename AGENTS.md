# Valence repository guidelines

Valence is ACM-VIT's competitive programming platform. Use [README.md](README.md) for local setup. Check the current code, contracts, and commands before treating a roadmap item as implemented.

## Repository layout

- `apps/web/` is the React, TypeScript, and Vite workspace. Run its scripts from the root with `pnpm --filter web`.
- `services/api/` owns the public API and admin CLI. API wiring starts in `services/api/cmd/api/` and feature logic lives in `services/api/internal/`.
- `services/judge-worker/` owns the worker process. Shared contracts and implementations for jobs, blobs, sessions, and judging live in `pkg/`.
- `proto/valence/v1/`, `db/migrations/`, and `db/queries/` are the sources for the Go bindings in `gen/go/`. Use `make gen` after contract or query changes and review the generated diff. The Makefile uses Buf from `tools/go.mod` and `sqlc` from `PATH`.
- `problems/` contains importable problem packages. Their format and validator contract are documented in [docs/problem-format.md](docs/problem-format.md).

## Development and checks

- Format changed Go files with `gofmt`. Use focused `go test` runs while iterating and `go test ./...` plus `go vet ./...` for broader Go checks. Match `.editorconfig` and nearby conventions for web code.
- PostgreSQL-backed tests skip when `DATABASE_URL` is unset. For database, queue, or persistence changes, use a disposable local PostgreSQL database, apply `db/migrations/` with Goose, and run the relevant tests with that URL. Report skipped integration coverage when applicable.
- For web changes, use `pnpm --filter web lint` and `pnpm --filter web build`. For visible behavior, exercise the affected flow using `pnpm --filter web dev` when possible.
- `make validate` checks example problem packages without a database. `make seed` loads `.env` if present and writes to the configured database and blob store. Check those targets before seeding. Keep populated environment files and secrets out of Git.

## Handoff

Use focused, imperative commits. When preparing a PR, describe the behavior change, link the relevant issue if known, note regeneration, migrations, or environment changes, and list the checks that ran. Include screenshots for visible UI changes when available.

Use the [Valence development skill](.agents/skills/valence-development/SKILL.md) for changes to backend contracts, submission and judge lifecycles, or problem import.
