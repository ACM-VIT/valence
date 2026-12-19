---
name: valence-development
description: Implement or review Valence backend changes involving ConnectRPC, PostgreSQL and sqlc, submission lifecycle, judge queues and worker reports, or problem package import. Draft or open GitHub issues for Valence.
---

# Valence development

Work from the Valence checkout and follow [AGENTS.md](../../../AGENTS.md) for local setup, generation, and checks. Start at the entry point that owns the behavior, then follow its contracts and callers. Use the current branch to establish implementation status.

When drafting or opening a GitHub issue, follow the [Valence issue guide](references/github-issues.md).

## API and database changes

- Trace handler registration in `services/api/cmd/api/main.go`, public identity and role checks in `services/api/internal/auth/`, and the feature's service and store. Preserve the existing Connect error semantics and access rules for existing callers.
- Start wire changes in `proto/valence/v1/`. Preserve existing protobuf field numbers and use a new Goose migration for a schema change that must reach existing databases. Keep generated bindings in sync with their inputs.
- Check the relevant handlers and queries against a migrated local database when behavior depends on SQL constraints, transactions, or persistence. A successful run with `DATABASE_URL` unset covers only the tests that run without Postgres.

## Submissions and judging

- Read [docs/judging.md](../../../docs/judging.md) alongside `services/api/internal/submissions/`, `db/queries/submission.sql`, and `pkg/queue/`. A submission captures the user's source and problem revision. An attempt is a single judging run. Keep creation of the submission, its first attempt, and the queue job in the same database transaction.
- Preserve lease ownership and allowed transitions in database writes. Claims use a monotonically increasing lease generation. Progress reports use a sequence scoped to the claim. A repeated final report from the same lease preserves the first result. Use the lifecycle tests to verify the affected transition or retry path.
- Keep worker RPCs on their internal listener with worker authentication. When running the API's internal listener and worker health server on one machine, choose distinct ports as described in the judging guide.

## Problem packages

- Read the [problem format](../../../docs/problem-format.md) and the loader and importer in `services/api/internal/problems/`. When changing a format rule, check the [JSON Schema](../../../docs/problem.schema.json) and any matching database constraints. Preserve existing v0 packages and byte-exact test fixtures.
- Use `problems/examples/aplusb/` to check package layout. Run `make validate` for the examples. For import behavior, use the existing integration tests with a disposable database and local blobs.
